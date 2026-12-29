package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func zurich(t *testing.T, y int, m time.Month, d, hh, mm int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(y, m, d, hh, mm, 0, 0, loc)
}

// runAt is run with the clock set to now.
func runAt(f *fake, now time.Time, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Connect: func() (api.Full, error) { return f, nil }, Now: func() time.Time { return now }}
	return a.Run(args), out.String(), errb.String()
}

func TestPauseCommand(t *testing.T) {
	now := zurich(t, 2026, 12, 28, 16, 30)
	for _, tc := range []struct {
		args  []string
		until time.Time // zero: until resumed
		out   string
	}{
		{nil, time.Time{}, "Paused until you resume.\nResume with: blackup resume\n"},
		{[]string{"--for", "90m"}, now.Add(90 * time.Minute), "Paused until 18:00.\nResume with: blackup resume\n"},
		{[]string{"--until", "18:00"}, zurich(t, 2026, 12, 28, 18, 0), "Paused until 18:00.\nResume with: blackup resume\n"},
		{[]string{"--until", "16:30"}, zurich(t, 2026, 12, 29, 16, 30), "Paused until 2026-12-29 16:30.\nResume with: blackup resume\n"},
		{[]string{"--until", "6:00"}, zurich(t, 2026, 12, 29, 6, 0), "Paused until 2026-12-29 06:00.\nResume with: blackup resume\n"},
	} {
		f := &fake{}
		code, out, errb := runAt(f, now, append([]string{"pause"}, tc.args...)...)
		if code != 0 || out != tc.out {
			t.Errorf("%v: code %d out %q err %q", tc.args, code, out, errb)
		}
		if (f.pauseUntil == nil) != tc.until.IsZero() || (f.pauseUntil != nil && !f.pauseUntil.Equal(tc.until)) {
			t.Errorf("%v: until %v, want %v", tc.args, f.pauseUntil, tc.until)
		}
	}
}

func TestNextClock(t *testing.T) {
	// The clocks go forward on 2027-03-28 (02:00 to 03:00) and back on
	// 2026-10-25 (03:00 to 02:00).
	summer := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC) // the first 02:30, CEST
	winter := time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC) // the second 02:30, CET
	for name, tc := range map[string]struct {
		now    time.Time
		hh, mm int
		want   time.Time
	}{
		"across spring forward": {zurich(t, 2027, 3, 27, 20, 0), 6, 0, time.Date(2027, 3, 28, 4, 0, 0, 0, time.UTC)},
		"across fall back":      {zurich(t, 2026, 10, 24, 20, 0), 6, 0, time.Date(2026, 10, 25, 5, 0, 0, 0, time.UTC)},
		"a skipped time":        {zurich(t, 2027, 3, 28, 1, 0), 2, 30, time.Date(2027, 3, 28, 1, 30, 0, 0, time.UTC)},
		"before both":           {zurich(t, 2026, 10, 25, 1, 0), 2, 30, summer},
		"between the two":       {summer.Add(10 * time.Minute).In(zurich(t, 2026, 1, 1, 0, 0).Location()), 2, 30, winter},
		"after both":            {winter.Add(time.Minute).In(zurich(t, 2026, 1, 1, 0, 0).Location()), 2, 30, time.Date(2026, 10, 26, 1, 30, 0, 0, time.UTC)},
	} {
		if got := nextClock(tc.now, tc.hh, tc.mm); !got.Equal(tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want.In(tc.now.Location()))
		}
	}
}

func TestPauseUsage(t *testing.T) {
	for _, args := range [][]string{
		{"pause", "--for", "1h", "--until", "18:00"}, {"pause", "--for", "0"}, {"pause", "--for", "-1h"}, {"pause", "--for", "soon"},
		{"pause", "--until", "25:00"}, {"pause", "--until", "18"}, {"pause", "--until", ""}, {"pause", "now"}, {"resume", "now"},
	} {
		f := &fake{}
		if code, _, errb := run(t, f, args...); code != 2 || len(f.calls) != 0 {
			t.Errorf("%v: code %d calls %v err %q", args, code, f.calls, errb)
		}
	}
}

func TestPauseOlderDaemon(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.NewServeMux()} // knows neither request
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	for _, cmd := range []string{"pause", "resume"} {
		var out, errb bytes.Buffer
		a := &App{Stdout: &out, Stderr: &errb, Connect: func() (api.Full, error) { return api.NewClient(sock), nil }}
		if code := a.Run([]string{cmd}); code != 1 || out.Len() != 0 || !strings.Contains(errb.String(), "the running daemon is older") {
			t.Errorf("%s: code %d out %q err %q", cmd, code, out.String(), errb.String())
		}
	}
}

// Neither waits for a status, which may take long when Syncthing hangs.
func TestPauseAsksNothingElse(t *testing.T) {
	for cmd, want := range map[string]string{"pause": "Pause", "resume": "Resume"} {
		f := &fake{}
		if code, _, errb := run(t, f, cmd); code != 0 || !slices.Equal(f.calls, []string{want}) {
			t.Errorf("%s: code %d err %q calls %v", cmd, code, errb, f.calls)
		}
	}
}

func TestStatusPausedReadsWell(t *testing.T) {
	var out bytes.Buffer
	printStatus(&out, model.StatusView{PauseView: model.PauseView{Paused: true}, DeviceName: "desktop",
		Syncthing: model.SyncthingView{Version: "v2.2.0"},
		Pools:     []model.PoolSummary{{Name: "docs", Status: "member", State: "paused", Members: 2, OtherMembers: 1, Path: "/docs"}}})
	s := out.String()
	if !strings.Contains(s, "Syncthing: v2.2.0 stopped while paused\n") || !strings.Contains(s, "paused  2") ||
		strings.Contains(s, "not running") || strings.Contains(s, "error") {
		t.Fatal(s)
	}
}

func TestResumeCommand(t *testing.T) {
	f := &fake{}
	if code, out, _ := run(t, f, "resume"); code != 0 || out != "Resumed.\n" || !slices.Contains(f.calls, "Resume") {
		t.Fatalf("code %d out %q", code, out)
	}
	if code, out, _ := run(t, f, "resume", "--json"); code != 0 || strings.TrimSpace(out) != "{\n  \"paused\": false\n}" {
		t.Fatalf("json: code %d out %q", code, out)
	}
}

func TestStatusSaysPaused(t *testing.T) {
	now := zurich(t, 2026, 12, 28, 16, 30)
	since, today, later := now.Add(-time.Hour), zurich(t, 2026, 12, 28, 18, 0), zurich(t, 2027, 1, 2, 6, 0)
	for want, until := range map[string]*time.Time{
		"Paused until 18:00.":            &today,
		"Paused until 2027-01-02 06:00.": &later,
		"Paused until you resume.":       nil,
	} {
		// the daemon may answer in another zone
		if until != nil {
			u := until.UTC()
			until = &u
		}
		f := &fake{pause: model.PauseView{Paused: true, Since: &since, Until: until}}
		if code, out, _ := runAt(f, now, "status"); code != 0 || !strings.HasPrefix(out, want+"\nResume with: blackup resume\n\nDevice:") {
			t.Errorf("code %d out %q, want %q", code, out, want)
		}
	}
	if _, out, _ := runAt(&fake{}, now, "status"); !strings.HasPrefix(out, "Device:") {
		t.Errorf("not paused: %q", out)
	}
	_, out, _ := runAt(&fake{pause: model.PauseView{Paused: true, Since: &since, Until: &today}}, now, "status", "--json")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || m["paused"] != true || m["paused_since"] == nil || m["paused_until"] == nil {
		t.Fatalf("json: %v %s", err, out)
	}
}

func TestBackupStatusSaysPaused(t *testing.T) {
	var out bytes.Buffer
	printBackupStatus(&out, []model.BackupStatusView{{Pool: "docs", State: model.BackupPending, Reason: "syncing is paused"},
		{Pool: "work", State: model.BackupOK, Reason: "waiting for quiet and complete sync"}}, time.Now())
	if s := out.String(); strings.Count(s, "syncing is paused") != 1 || strings.Contains(s, "quiet") {
		t.Fatalf("%q", s)
	}
}

func TestPauseSaysWhatIsNotDoneYet(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		view model.PauseView
		want string
	}{
		{"pause", model.PauseView{Paused: true, Change: model.PauseStopping},
			"Paused until you resume. Syncthing is still stopping.\nResume with: blackup resume\n"},
		{"resume", model.PauseView{Change: model.PauseStarting}, "Resumed. Syncthing is still starting, see: blackup status\n"},
		{"resume", model.PauseView{Change: model.PauseFailed, Error: "no \x1banswer"},
			"Resumed, but Syncthing did not start: \"no \\x1banswer\"\nblackup keeps trying, see: blackup status\n"},
	} {
		f := &fake{pauseAnswer: &tc.view}
		if code, out, errb := run(t, f, tc.cmd); code != 0 || out != tc.want {
			t.Errorf("code %d out %q err %q, want %q", code, out, errb, tc.want)
		}
	}
	var out bytes.Buffer
	printStatus(&out, model.StatusView{PauseView: model.PauseView{Change: model.PauseStarting}, Syncthing: model.SyncthingView{Version: "v2.2.0"}})
	if !strings.Contains(out.String(), "Syncthing: v2.2.0 starting") {
		t.Error(out.String())
	}
}

// Without Syncthing nobody knows how much is synced: 0% would read like
// missing data.
func TestSyncStateUnknownWithoutSyncthing(t *testing.T) {
	pool := model.PoolSummary{Name: "docs", Status: "member", Members: 2, OtherMembers: 1, Path: "/docs"}
	for state, want := range map[string]string{
		"paused":  "docs member paused 2 0 - - /docs",
		"unknown": "docs member unknown 2 0 - - /docs", // starting or failed
		"idle":    "docs member idle 2 0 0% 0/1 /docs",
	} {
		pool.State = state
		var out bytes.Buffer
		poolTable(&out, []model.PoolSummary{pool})
		if row := strings.Split(out.String(), "\n")[1]; strings.Join(strings.Fields(row), " ") != want {
			t.Errorf("%s: %q", state, row)
		}
		out.Reset()
		printDetail(&out, model.PoolDetail{PoolSummary: pool})
		if got := strings.Contains(out.String(), "synced"); got != (state == "idle") {
			t.Errorf("%s: %s", state, out.String())
		}
	}
}

func TestStatusEscapesTheLastError(t *testing.T) {
	var out bytes.Buffer
	printStatus(&out, model.StatusView{Syncthing: model.SyncthingView{LastError: "exit\x1b[2J"}})
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), "exit") {
		t.Fatalf("%q", out.String())
	}
}
