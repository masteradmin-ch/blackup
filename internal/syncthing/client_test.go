package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type recorded struct {
	method, path, query, key, body string
}

func testServer(t *testing.T, respond func(r *http.Request) (int, string)) (*Client, *[]recorded) {
	t.Helper()
	var calls []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, recorded{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("X-API-Key"), string(b)})
		code, body := respond(r)
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "k3y"), &calls
}

func TestClientSendsKeyAndDecodes(t *testing.T) {
	c, calls := testServer(t, func(r *http.Request) (int, string) {
		return 200, `{"myID":"ABC"}`
	})
	id, err := c.MyID(context.Background())
	if err != nil || id != "ABC" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if (*calls)[0].key != "k3y" || (*calls)[0].path != "/rest/system/status" {
		t.Fatalf("call = %+v", (*calls)[0])
	}
}

func TestClientPutFolderBody(t *testing.T) {
	c, calls := testServer(t, func(*http.Request) (int, string) { return 200, "" })
	f := Folder{ID: "bk-x", Path: "/p", Type: "sendreceive", Devices: []FolderDevice{{DeviceID: "D"}}}
	if err := c.PutFolder(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	got := (*calls)[0]
	if got.method != http.MethodPut || got.path != "/rest/config/folders/bk-x" {
		t.Fatalf("call = %+v", got)
	}
	var back Folder
	if err := json.Unmarshal([]byte(got.body), &back); err != nil {
		t.Fatalf("unmarshal body %q: %v", got.body, err)
	}
	if back.ID != "bk-x" || back.Devices[0].DeviceID != "D" {
		t.Fatalf("body = %s", got.body)
	}
}

func TestClientHTTPError(t *testing.T) {
	c, _ := testServer(t, func(*http.Request) (int, string) { return 500, "boom" })
	err := c.Ping(context.Background())
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 500 || he.Body != "boom" {
		t.Fatalf("err = %v", err)
	}
}

func TestClientQueries(t *testing.T) {
	c, calls := testServer(t, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/rest/db/ignores":
			return 200, `{"ignore":["a","b"],"expanded":["a","b"]}`
		case "/rest/events":
			return 200, `[{"id":5,"type":"PendingDevicesChanged","time":"2026-09-27T10:00:00Z","data":{}}]`
		case "/rest/system/connections":
			return 200, `{"connections":{"D":{"connected":true,"address":"1.2.3.4:22000","inBytesTotal":3381,"outBytesTotal":2598,"startedAt":"2026-12-05T10:00:00Z"}}}`
		case "/rest/db/completion": // Syncthing 2.1.3, captured from a joiner right after the join
			return 200, `{"completion":100,"globalBytes":0,"globalItems":0,"needBytes":0,"needDeletes":0,"needItems":0,"remoteState":"valid","sequence":0}`
		case "/rest/cluster/pending/folders":
			return 200, `{"bk-p-join":{"offeredBy":{"D":{"time":"2026-09-27T10:00:00Z","label":"L"}}}}`
		case "/rest/stats/device":
			return 200, `{"D":{"lastSeen":"2026-09-27T10:00:00Z","lastConnectionDurationS":3}}`
		}
		return 200, "{}"
	})
	ctx := context.Background()
	ign, err := c.Ignores(ctx, "bk-x")
	if err != nil {
		t.Fatal(err)
	}
	evs, err := c.Events(ctx, 4, []string{"PendingDevicesChanged", "DeviceConnected"}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conns, err := c.Connections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := c.PendingFolders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	comp, err := c.Completion(ctx, "bk-x", "D")
	if err != nil {
		t.Fatal(err)
	}
	if comp.Completion != 100 || comp.RemoteState != RemoteStateValid {
		t.Fatalf("completion = %+v", comp)
	}
	if want := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC); !conns["D"].StartedAt.Equal(want) {
		t.Fatalf("connection started at %v, want %v", conns["D"].StartedAt, want)
	}
	stats, err := c.DeviceStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetIgnores(ctx, "bk-x", []string{"z"}); err != nil {
		t.Fatal(err)
	}
	if len(ign) != 2 || evs[0].ID != 5 || !conns["D"].Connected || conns["D"].InBytesTotal != 3381 || conns["D"].OutBytesTotal != 2598 || pf["bk-p-join"].OfferedBy["D"].Label != "L" || stats["D"].LastSeen.Year() != 2026 {
		t.Fatalf("decode: %v %v %v %v %v", ign, evs, conns, pf, stats)
	}
	if q := (*calls)[1].query; q != "events=PendingDevicesChanged%2CDeviceConnected&since=4&timeout=30" {
		t.Fatalf("events query = %s", q)
	}
	last := (*calls)[len(*calls)-1]
	if last.method != http.MethodPost || last.query != "folder=bk-x" || last.body != `{"ignore":["z"]}` {
		t.Fatalf("set ignores call = %+v", last)
	}
}

// TestClientIgnoresFolderError covers the real Syncthing quirk that an
// unknown folder answers /rest/db/ignores with HTTP 200 and a non-empty
// "error" field instead of a non-2xx status.
func TestClientIgnoresFolderError(t *testing.T) {
	c, _ := testServer(t, func(*http.Request) (int, string) {
		return 200, `{"error":"folder nope does not exist","ignore":null}`
	})
	_, err := c.Ignores(context.Background(), "nope")
	if err == nil || !strings.Contains(err.Error(), "folder nope does not exist") {
		t.Fatalf("err = %v", err)
	}
}

// TestClientEndpoints is a table-driven check of the HTTP method, path and
// query that every API method sends, including path escaping of IDs that
// contain characters requiring escaping.
func TestClientEndpoints(t *testing.T) {
	tests := []struct {
		name       string
		call       func(ctx context.Context, c *Client) error
		wantMethod string
		wantPath   string
		wantQuery  string
		resp       string // response body; JSON object by default
	}{
		{"Ping", func(ctx context.Context, c *Client) error { return c.Ping(ctx) }, http.MethodGet, "/rest/system/ping", "", ""},
		{"Version", func(ctx context.Context, c *Client) error { _, err := c.Version(ctx); return err }, http.MethodGet, "/rest/system/version", "", ""},
		{"MyID", func(ctx context.Context, c *Client) error { _, err := c.MyID(ctx); return err }, http.MethodGet, "/rest/system/status", "", ""},
		{"SetOptions", func(ctx context.Context, c *Client) error { return c.SetOptions(ctx, map[string]any{"a": 1}) }, http.MethodPatch, "/rest/config/options", "", ""},
		{"Devices", func(ctx context.Context, c *Client) error { _, err := c.Devices(ctx); return err }, http.MethodGet, "/rest/config/devices", "", "[]"},
		{"PutDevice", func(ctx context.Context, c *Client) error { return c.PutDevice(ctx, Device{DeviceID: "D/1"}) }, http.MethodPut, "/rest/config/devices/D%2F1", "", ""},
		{"DeleteDevice", func(ctx context.Context, c *Client) error { return c.DeleteDevice(ctx, "D/1") }, http.MethodDelete, "/rest/config/devices/D%2F1", "", ""},
		{"Folders", func(ctx context.Context, c *Client) error { _, err := c.Folders(ctx); return err }, http.MethodGet, "/rest/config/folders", "", "[]"},
		{"PutFolder", func(ctx context.Context, c *Client) error { return c.PutFolder(ctx, Folder{ID: "bk-x/y"}) }, http.MethodPut, "/rest/config/folders/bk-x%2Fy", "", ""},
		{"DeleteFolder", func(ctx context.Context, c *Client) error { return c.DeleteFolder(ctx, "bk-x/y") }, http.MethodDelete, "/rest/config/folders/bk-x%2Fy", "", ""},
		{"PendingDevices", func(ctx context.Context, c *Client) error { _, err := c.PendingDevices(ctx); return err }, http.MethodGet, "/rest/cluster/pending/devices", "", ""},
		{"DismissPendingDevice", func(ctx context.Context, c *Client) error { return c.DismissPendingDevice(ctx, "D/1") }, http.MethodDelete, "/rest/cluster/pending/devices", "device=D%2F1", ""},
		{"PendingFolders", func(ctx context.Context, c *Client) error { _, err := c.PendingFolders(ctx); return err }, http.MethodGet, "/rest/cluster/pending/folders", "", ""},
		{"DismissPendingFolder", func(ctx context.Context, c *Client) error { return c.DismissPendingFolder(ctx, "bk-x/y", "D/1") }, http.MethodDelete, "/rest/cluster/pending/folders", "device=D%2F1&folder=bk-x%2Fy", ""},
		{"Ignores", func(ctx context.Context, c *Client) error { _, err := c.Ignores(ctx, "bk-x"); return err }, http.MethodGet, "/rest/db/ignores", "folder=bk-x", ""},
		{"SetIgnores", func(ctx context.Context, c *Client) error { return c.SetIgnores(ctx, "bk-x", []string{"a"}) }, http.MethodPost, "/rest/db/ignores", "folder=bk-x", ""},
		{"FolderStatus", func(ctx context.Context, c *Client) error { _, err := c.FolderStatus(ctx, "bk-x"); return err }, http.MethodGet, "/rest/db/status", "folder=bk-x", ""},
		{"Completion", func(ctx context.Context, c *Client) error { _, err := c.Completion(ctx, "bk-x", "D"); return err }, http.MethodGet, "/rest/db/completion", "device=D&folder=bk-x", ""},
		{"Connections", func(ctx context.Context, c *Client) error { _, err := c.Connections(ctx); return err }, http.MethodGet, "/rest/system/connections", "", ""},
		{"DeviceStats", func(ctx context.Context, c *Client) error { _, err := c.DeviceStats(ctx); return err }, http.MethodGet, "/rest/stats/device", "", ""},
		{"Events", func(ctx context.Context, c *Client) error { _, err := c.Events(ctx, 4, nil, time.Second); return err }, http.MethodGet, "/rest/events", "since=4&timeout=1", "[]"},
		{"Scan", func(ctx context.Context, c *Client) error { return c.Scan(ctx, "bk-x") }, http.MethodPost, "/rest/db/scan", "folder=bk-x", ""},
		{"ScanSub", func(ctx context.Context, c *Client) error { return c.ScanSub(ctx, "bk-x", "My photos/a&b") }, http.MethodPost, "/rest/db/scan", "folder=bk-x&sub=My+photos%2Fa%26b", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := tc.resp
			if resp == "" {
				resp = "{}"
			}
			c, calls := testServer(t, func(*http.Request) (int, string) { return 200, resp })
			if err := tc.call(context.Background(), c); err != nil {
				t.Fatalf("call error: %v", err)
			}
			if len(*calls) != 1 {
				t.Fatalf("expected 1 call, got %d: %+v", len(*calls), *calls)
			}
			got := (*calls)[0]
			if got.method != tc.wantMethod || got.path != tc.wantPath || got.query != tc.wantQuery {
				t.Fatalf("call = %+v, want method=%s path=%s query=%s", got, tc.wantMethod, tc.wantPath, tc.wantQuery)
			}
		})
	}
}

func TestSecondsCeil(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want int
	}{
		{0, 1},
		{100 * time.Millisecond, 1},
		{999 * time.Millisecond, 1},
		{time.Second, 1},
		{1500 * time.Millisecond, 2},
		{30 * time.Second, 30},
	}
	for _, c := range cases {
		if got := secondsCeil(c.d); got != c.want {
			t.Errorf("secondsCeil(%v) = %d, want %d", c.d, got, c.want)
		}
	}
}

// TestClientDecodeError checks that a malformed response body produces an
// error naming the endpoint.
func TestClientDecodeError(t *testing.T) {
	c, _ := testServer(t, func(*http.Request) (int, string) { return 200, "not-json" })
	_, err := c.MyID(context.Background())
	if err == nil {
		t.Fatal("expected decode error")
	}
	if !strings.Contains(err.Error(), "/rest/system/status") {
		t.Fatalf("err missing endpoint context: %v", err)
	}
}

// TestClientTransportError checks that a connection failure produces an
// error naming the endpoint and does not panic.
func TestClientTransportError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens here now; connections are refused quickly

	c := NewClient("http://"+addr, "k")
	err = c.Ping(context.Background())
	if err == nil {
		t.Fatal("expected transport error")
	}
	if !strings.Contains(err.Error(), "/rest/system/ping") {
		t.Fatalf("err missing endpoint context: %v", err)
	}
}

// TestClientContextCancelled checks that an already-cancelled context aborts
// the request with context.Canceled.
func TestClientContextCancelled(t *testing.T) {
	c, _ := testServer(t, func(*http.Request) (int, string) {
		time.Sleep(50 * time.Millisecond)
		return 200, "{}"
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := c.Ping(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// TestClientRequestTimeout checks that do() applies its default per-request
// deadline when ctx carries none. The test sets Client.timeout directly to a
// short value instead of waiting out the real 30s default.
func TestClientRequestTimeout(t *testing.T) {
	c, _ := testServer(t, func(*http.Request) (int, string) {
		time.Sleep(200 * time.Millisecond)
		return 200, "{}"
	})
	c.timeout = 20 * time.Millisecond

	start := time.Now()
	err := c.Ping(context.Background())
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 150*time.Millisecond {
		t.Fatalf("took %v, want well under the 200ms handler delay", elapsed)
	}
}

// TestClientRespectsExistingDeadline checks that do() leaves ctx alone when
// it already carries a deadline, even if that deadline is longer than the
// client's own default timeout.
func TestClientRespectsExistingDeadline(t *testing.T) {
	c, _ := testServer(t, func(*http.Request) (int, string) {
		time.Sleep(50 * time.Millisecond)
		return 200, `{"myID":"X"}`
	})
	c.timeout = time.Millisecond // would fail fast if wrongly applied

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	id, err := c.MyID(ctx)
	if err != nil || id != "X" {
		t.Fatalf("id=%q err=%v", id, err)
	}
}

// TestClientEventsUsesLongPollDeadline checks that Events ignores the
// client's short default timeout and instead derives its deadline from the
// requested long-poll duration plus margin.
func TestClientEventsUsesLongPollDeadline(t *testing.T) {
	c, _ := testServer(t, func(*http.Request) (int, string) {
		time.Sleep(30 * time.Millisecond)
		return 200, "[]"
	})
	c.timeout = 5 * time.Millisecond // default would time out before the handler responds

	if _, err := c.Events(context.Background(), 0, nil, 100*time.Millisecond); err != nil {
		t.Fatalf("events with margin should not time out: %v", err)
	}
}

// TestClientFolderStatusDecodes uses field names from a real Syncthing
// /rest/db/status response.
func TestClientFolderStatusDecodes(t *testing.T) {
	c, _ := testServer(t, func(r *http.Request) (int, string) {
		return 200, `{"state":"idle","needFiles":1,"needBytes":7,"needDeletes":2,"needTotalItems":3,"pullErrors":2,"globalBytes":10,"inSyncBytes":3,"globalFiles":4,"globalDirectories":5,"globalSymlinks":6}`
	})
	fs, err := c.FolderStatus(context.Background(), "bk-x")
	want := FolderStatus{State: "idle", NeedFiles: 1, NeedBytes: 7, NeedTotalItems: 3, PullErrors: 2, GlobalBytes: 10, InSyncBytes: 3, GlobalFiles: 4, GlobalDirectories: 5, GlobalSymlinks: 6}
	if err != nil || fs != want {
		t.Fatalf("status = %+v err = %v", fs, err)
	}
}

// TestClientExpectDeviceIDRejectsMismatch covers minor finding 11: once
// pinned to a device ID, the client must refuse a response whose
// X-Syncthing-Id does not match — the scenario is a local process that won
// the race to bind the GUI address after a Syncthing crash and before the
// supervisor's restart.
func TestClientExpectDeviceIDRejectsMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Syncthing-Id", "SQUATTER-ID")
		w.WriteHeader(200)
		io.WriteString(w, `{"myID":"SQUATTER-ID"}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, "k")

	// Before pinning (e.g. the very first MyID call, which is how the real
	// device ID becomes known in the first place), any response is trusted.
	if _, err := c.MyID(context.Background()); err != nil {
		t.Fatalf("unpinned MyID: %v", err)
	}

	c.ExpectDeviceID("REAL-DEVICE-ID")
	if err := c.Ping(context.Background()); err == nil || !strings.Contains(err.Error(), "REAL-DEVICE-ID") {
		t.Fatalf("Ping after pinning to a different id = %v, want a mismatch error naming it", err)
	}
}

func TestClientExpectDeviceIDAcceptsMatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Syncthing-Id", "REAL-DEVICE-ID")
		w.WriteHeader(200)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, "k")
	c.ExpectDeviceID("REAL-DEVICE-ID")
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("Ping with matching X-Syncthing-Id: %v", err)
	}
}

// TestUnixClientDialsSocketAndUsesCurrentKeyPerRequest: a Client built with
// NewUnixClient talks HTTP over the given unix socket (Syncthing's GUI never
// listens on TCP) and looks up the API key freshly for every request, so
// that once the supervisor's key changes after a crash-restart, the very
// next request already uses it — not a key cached at construction time.
func TestUnixClientDialsSocketAndUsesCurrentKeyPerRequest(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "gui.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var gotKeys []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKeys = append(gotKeys, r.Header.Get("X-API-Key"))
		io.WriteString(w, `{"myID":"ME"}`)
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	key := "key-1"
	c := NewUnixClient(sock, func() string { return key })
	if id, err := c.MyID(context.Background()); err != nil || id != "ME" {
		t.Fatalf("MyID over unix socket = %q, %v", id, err)
	}
	key = "key-2"
	if err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(gotKeys) != 2 || gotKeys[0] != "key-1" || gotKeys[1] != "key-2" {
		t.Fatalf("keys sent = %v, want [key-1 key-2]", gotKeys)
	}
}

func TestNeedAndRemoteNeed(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/rest/db/need":
			w.Write([]byte(`{"progress":[{"name":"a","size":3,"modified":"2026-09-28T10:00:00Z"}],"queued":[],"rest":[{"name":"b","deleted":true}],"page":2,"perpage":10}`))
		case "/rest/db/remoteneed":
			w.Write([]byte(`{"files":[{"name":"c","size":5}],"page":1,"perpage":10}`))
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "k")
	np, err := c.Need(context.Background(), "bk-x", 2, 10)
	if err != nil || len(np.Progress) != 1 || np.Progress[0].Size != 3 || !np.Rest[0].Deleted {
		t.Fatalf("%+v %v", np, err)
	}
	files, err := c.RemoteNeed(context.Background(), "bk-x", "DEV", 1, 10)
	if err != nil || len(files) != 1 || files[0].Name != "c" {
		t.Fatalf("%+v %v", files, err)
	}
	want := []string{"/rest/db/need?folder=bk-x&page=2&perpage=10", "/rest/db/remoteneed?device=DEV&folder=bk-x&page=1&perpage=10"}
	if !slices.Equal(got, want) {
		t.Fatalf("requests %v", got)
	}
}

// TestNeedFileType covers the spike finding (spec §9): Syncthing 2.1.3
// reports the type as a protobuf enum name, which is mapped to
// file/dir/symlink; extra fields are ignored.
func TestNeedFileType(t *testing.T) {
	for raw, want := range map[string]string{
		`"FILE_INFO_TYPE_FILE"`:              "file",
		`"FILE_INFO_TYPE_DIRECTORY"`:         "dir",
		`"FILE_INFO_TYPE_SYMLINK"`:           "symlink",
		`"FILE_INFO_TYPE_SYMLINK_FILE"`:      "symlink",
		`"FILE_INFO_TYPE_SYMLINK_DIRECTORY"`: "symlink",
		`"file"`:                             "file",
		`"FILE_INFO_TYPE_SOMETHING_NEW"`:     "something_new",
	} {
		var f NeedFile
		in := `{"name":"x","size":7,"type":` + raw + `,"modifiedBy":"C6GZKXW","sequence":42,"version":["C6GZKXW:1"],"platform":{}}`
		if err := json.Unmarshal([]byte(in), &f); err != nil {
			t.Fatal(err)
		}
		if f.Type != want || f.Name != "x" || f.Size != 7 {
			t.Errorf("%s: %+v, want type %q", raw, f, want)
		}
	}
}

func TestLocalFile(t *testing.T) {
	status, query := http.StatusOK, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Path + "?" + r.URL.RawQuery
		w.WriteHeader(status)
		w.Write([]byte(`{"local":{"modifiedBy":"ODCTG3C","modified":"2026-12-28T10:47:57.352831357+01:00","size":8,"deleted":false,"invalid":false,"version":["EOVDJO5:1798451962","ODCTG3C:1798451966"]},"global":{"modifiedBy":"XXXXXXX"}}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "k")
	info, ok, err := c.LocalFile(context.Background(), "bk-x", "d/a b.txt")
	if err != nil || !ok || info.ModifiedBy != "ODCTG3C" || info.Size != 8 || info.Modified.Nanosecond() != 352831357 {
		t.Fatalf("%+v %v %v", info, ok, err)
	}
	if at, ok := info.ChangedAt("ODCTG3C"); at != 1798451966 || !ok {
		t.Fatalf("changed at %d %v", at, ok)
	}
	if at, ok := info.FirstChangedAt(); at != 1798451962 || !ok {
		t.Fatalf("first changed at %d %v", at, ok)
	}
	if _, ok := info.ChangedAt("XXXXXXX"); ok {
		t.Fatal("a device that never changed the file has a time")
	}
	for _, v := range [][]string{nil, {"ODCTG3C"}, {"ODCTG3C:x"}} {
		if _, ok := (FileInfo{Version: v}).FirstChangedAt(); ok {
			t.Errorf("version %q has a time", v)
		}
	}
	if want := "/rest/db/file?file=d%2Fa+b.txt&folder=bk-x"; query != want {
		t.Fatalf("request %q, want %q", query, want)
	}
	status = http.StatusNotFound
	if _, ok, err := c.LocalFile(context.Background(), "bk-x", "gone"); ok || err != nil {
		t.Fatalf("404: %v %v", ok, err)
	}
	status = http.StatusInternalServerError
	if _, ok, err := c.LocalFile(context.Background(), "bk-x", "a"); ok || err == nil {
		t.Fatalf("500: %v %v", ok, err)
	}
}

// As Syncthing 2.1.3 answers: a folder without children has no such field, and
// a symlink neither time nor size.
func TestBrowse(t *testing.T) {
	status, query := http.StatusOK, ""
	body := `[
  {"name": "docs \u0026 more", "modTime": "2026-12-29T20:58:19.384413546+01:00", "size": 0, "type": "FILE_INFO_TYPE_DIRECTORY", "children": [
    {"name": "f.txt", "modTime": "2026-12-01T10:00:00.123456789+01:00", "size": 6, "type": "FILE_INFO_TYPE_FILE"},
    {"name": "empty", "modTime": "2026-12-29T20:58:19.381413491+01:00", "size": 0, "type": "FILE_INFO_TYPE_DIRECTORY"}]},
  {"name": "link", "modTime": "1970-01-01T01:00:00+01:00", "size": 0, "type": "FILE_INFO_TYPE_SYMLINK"}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Path + "?" + r.URL.RawQuery
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "k")
	es, err := c.Browse(context.Background(), "bk-x")
	if err != nil || query != "/rest/db/browse?folder=bk-x" || len(es) != 2 || len(es[0].Children) != 2 {
		t.Fatalf("%s %+v %v", query, es, err)
	}
	f := es[0].Children[0]
	if es[0].Name != "docs & more" || es[0].Type != "dir" || es[1].Type != "symlink" || es[0].Children[1].Type != "dir" ||
		f.Name != "f.txt" || f.Type != "file" || f.Size != 6 || f.Modified.Nanosecond() != 123456789 {
		t.Fatalf("%+v", es)
	}
	status, body = http.StatusInternalServerError, "no such folder" // a paused one
	if _, err := c.Browse(context.Background(), "bk-x"); err == nil {
		t.Fatal("no error")
	}
}

func TestFolderErrors(t *testing.T) {
	entry := func(i int) FolderError {
		return FolderError{Path: fmt.Sprintf("My photos/%d", i), Error: "contains ignored files"}
	}
	const n = errorsPerPage + 3
	c, calls := testServer(t, func(r *http.Request) (int, string) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		out := struct {
			Errors []FolderError `json:"errors"`
		}{}
		for i := (page - 1) * errorsPerPage; i < min(page*errorsPerPage, n); i++ {
			out.Errors = append(out.Errors, entry(i))
		}
		b, _ := json.Marshal(out)
		return 200, string(b)
	})
	got, err := c.FolderErrors(context.Background(), "bk-x")
	if err != nil || len(got) != n || got[0] != entry(0) || got[n-1] != entry(n-1) {
		t.Fatalf("%d errors, err = %v", len(got), err)
	}
	if len(*calls) != 2 || (*calls)[0].path != "/rest/folder/errors" || (*calls)[1].query != "folder=bk-x&page=2&perpage=1000" {
		t.Fatalf("calls = %+v", *calls)
	}

	c, _ = testServer(t, func(*http.Request) (int, string) { return 200, `{"errors":null}` })
	if got, err := c.FolderErrors(context.Background(), "bk-x"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("none: %v, err = %v", got, err)
	}

	c, _ = testServer(t, func(*http.Request) (int, string) { return 404, "no such folder" })
	var he *HTTPError
	if _, err := c.FolderErrors(context.Background(), "bk-x"); !errors.As(err, &he) || he.Status != 404 {
		t.Fatalf("unknown folder: err = %v", err)
	}
}

// Syncthing answers 200 also if only other devices have the file; what this one
// has is empty then.
func TestLocalFileOnlyElsewhere(t *testing.T) {
	const others = `{"availability":[{"id":"X","fromTemporary":false}],"global":{"name":"a","size":8,"version":["XXXXXXX:1"]},`
	for local, want := range map[string]bool{
		`{"deleted":false,"ignored":false,"invalid":false,"localFlags":0,"modified":"1970-01-01T01:00:00+01:00","modifiedBy":"","name":"","size":0,"type":"FILE_INFO_TYPE_FILE","version":[]}`: false,
		`{"name":"a","version":[]}`:                           true, // in conflict with the others
		`{"name":"a","deleted":true,"version":["XXXXXXX:1"]}`: true,
	} {
		c, _ := testServer(t, func(*http.Request) (int, string) { return 200, others + `"local":` + local + "}" })
		info, ok, err := c.LocalFile(context.Background(), "bk-x", "a")
		if err != nil || !ok || info.None() == want {
			t.Errorf("%s: %+v %v %v", local, info, ok, err)
		}
	}
}
