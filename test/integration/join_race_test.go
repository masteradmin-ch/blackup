//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// stREST talks to a node's Syncthing directly (GUI socket, API key read from
// the Syncthing process environment). Only for provoking Syncthing states
// that blackup itself reaches only by timing.
type stREST struct {
	t   *testing.T
	key string
	hc  *http.Client
}

func syncthingREST(t *testing.T, n *Node) *stREST {
	t.Helper()
	stHome := filepath.Join(n.Home, "syncthing")
	b, err := os.ReadFile(filepath.Join(stHome, stPIDFileName))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("Syncthing PID file: %v", err)
	}
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		t.Fatal(err)
	}
	var key string
	for kv := range strings.SplitSeq(string(env), "\x00") {
		if v, ok := strings.CutPrefix(kv, "STGUIAPIKEY="); ok {
			key = v
		}
	}
	if key == "" {
		t.Fatal("no STGUIAPIKEY in the Syncthing environment")
	}
	sock := filepath.Join(stHome, "gui.sock")
	return &stREST{t: t, key: key, hc: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}}
}

func (s *stREST) call(method, path string, in, out any) {
	s.t.Helper()
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			s.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://syncthing"+path, body)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("X-API-Key", s.key)
	resp, err := s.hc.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		s.t.Fatalf("%s %s: %s %s", method, path, resp.Status, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			s.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

func (s *stREST) hasDevice(id string) bool {
	var devs []struct {
		DeviceID string `json:"deviceID"`
	}
	s.call(http.MethodGet, "/rest/config/devices", nil, &devs)
	return slices.ContainsFunc(devs, func(d struct {
		DeviceID string `json:"deviceID"`
	}) bool {
		return d.DeviceID == id
	})
}

func (s *stREST) offeredBy(folder, dev string) bool {
	var pending map[string]struct {
		OfferedBy map[string]json.RawMessage `json:"offeredBy"`
	}
	s.call(http.MethodGet, "/rest/cluster/pending/folders", nil, &pending)
	_, ok := pending[folder].OfferedBy[dev]
	return ok
}

// restartFolder changes a setting that makes Syncthing restart the folder
// (rescanIntervalS), with its device list unchanged.
func (s *stREST) restartFolder(folder string) {
	var f map[string]any
	s.call(http.MethodGet, "/rest/config/folders/"+folder, nil, &f)
	f["rescanIntervalS"] = f["rescanIntervalS"].(float64) + 1
	s.call(http.MethodPut, "/rest/config/folders/"+folder, f, nil)
}

// A joiner must not hang when a member restarts the pool's control folder
// between the joiner's join offer and its acceptance, e.g. because it
// accepted another device first (TestConcurrentPoolActions flake,
// 2026-10-10). Syncthing 2.1.3 (lib/model/indexhandler.go,
// RegisterFolderState -> Remove) then forgets the joiner's ClusterConfig
// for that folder, and after the acceptance it never starts sending the
// control folder's index to the joiner, until the joiner sends a fresh
// ClusterConfig (reconnect, or a config change on its side).
//
// The member's daemon is frozen (SIGSTOP) between the candidate step and
// the acceptance, so the restart lands in that window deterministically;
// its Syncthing keeps running. If the member accepts before it can be
// frozen, the attempt is repeated once in a fresh cluster before skipping.
func TestJoinAfterControlFolderRestart(t *testing.T) {
	for attempt := 1; attempt <= 2; attempt++ {
		missed := false
		t.Run(fmt.Sprintf("attempt-%d", attempt), func(t *testing.T) {
			missed = joinAfterControlFolderRestart(t)
		})
		if !missed {
			return
		}
	}
	t.Skip("A accepted B before it could be frozen in both attempts; the window was missed")
}

// joinAfterControlFolderRestart runs one attempt and reports whether the
// window was missed (nothing tested).
func joinAfterControlFolderRestart(t *testing.T) (missed bool) {
	c := NewCluster(t, 2)
	A, B := c.Node(0), c.Node(1)
	c.StartAll()
	_, code := c.CreatePool(A, "proj")
	ctl := "bk-" + A.Pool("proj").ID + "-ctl"
	st := syncthingREST(t, A)

	frozen := false
	cont := func() {
		if frozen {
			A.cmd.Process.Signal(syscall.SIGCONT)
			frozen = false
		}
	}
	t.Cleanup(cont) // registered after NewCluster's cleanup, so it runs first

	c.Join(B, code, "proj")
	// A's guard puts B into Syncthing as a candidate; freeze A's daemon
	// before it can see B's join offer and accept it.
	Eventually(t, 30*time.Second, "A configures candidate B", func() (bool, string) {
		return st.hasDevice(B.ID), "not yet"
	})
	if err := A.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	frozen = true
	if slices.Contains(folderDevices(t, st, ctl), B.ID) {
		t.Log("A accepted B before it could be frozen; the window was missed")
		return true
	}
	Eventually(t, 15*time.Second, "B's join offer reaches A's Syncthing", func() (bool, string) {
		return st.offeredBy(ctl, B.ID), "no offer yet"
	})
	// What accepting another device would do: restart the control folder
	// while it is not (yet) shared with B.
	st.restartFolder(ctl)
	time.Sleep(time.Second)
	cont()

	WaitMembers(t, c.Nodes, "proj", 2, 60*time.Second)
	return false
}

func folderDevices(t *testing.T, st *stREST, folder string) []string {
	t.Helper()
	var f struct {
		Devices []struct {
			DeviceID string `json:"deviceID"`
		} `json:"devices"`
	}
	st.call(http.MethodGet, "/rest/config/folders/"+folder, nil, &f)
	var out []string
	for _, d := range f.Devices {
		out = append(out, d.DeviceID)
	}
	return out
}
