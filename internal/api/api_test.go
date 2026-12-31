package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

type fakeService struct {
	calls []string
	err   error
	flood chan error // RemoteServe for device FLOOD writes until a write fails and sends the error here
}

func (f *fakeService) rec(s string) error { f.calls = append(f.calls, s); return f.err }

func (f *fakeService) Status(context.Context) (model.StatusView, error) {
	return model.StatusView{DeviceName: "dev"}, f.rec("Status")
}
func (f *fakeService) ListPools(context.Context) ([]model.PoolSummary, error) {
	return []model.PoolSummary{{Name: "p"}}, f.rec("ListPools")
}
func (f *fakeService) CreatePool(_ context.Context, name, path string, software bool) (model.CreateResult, error) {
	if software {
		return model.CreateResult{Pool: model.PoolSummary{Name: name, Path: path}, Code: "BLK1-S"}, f.rec("CreatePool:software")
	}
	return model.CreateResult{Pool: model.PoolSummary{Name: name, Path: path}, Code: "BLK1-X"}, f.rec("CreatePool")
}
func (f *fakeService) JoinPool(_ context.Context, code, path, name string) (model.PoolSummary, error) {
	return model.PoolSummary{Name: name, Path: path, Status: code}, f.rec("JoinPool")
}
func (f *fakeService) ShowPool(_ context.Context, ref string) (model.PoolDetail, error) {
	return model.PoolDetail{PoolSummary: model.PoolSummary{Name: ref}}, f.rec("ShowPool:" + ref)
}
func (f *fakeService) Invite(_ context.Context, ref string) (string, error) {
	return "BLK1-" + ref, f.rec("Invite")
}
func (f *fakeService) OpenPool(_ context.Context, ref string) error { return f.rec("OpenPool:" + ref) }
func (f *fakeService) ClosePool(_ context.Context, ref string) error {
	return f.rec("ClosePool:" + ref)
}
func (f *fakeService) LeavePool(_ context.Context, ref string) (model.LeaveResult, error) {
	return model.LeaveResult{Note: "not told"}, f.rec("LeavePool:" + ref)
}
func (f *fakeService) RemoveMember(_ context.Context, ref, dev string) error {
	return f.rec("RemoveMember:" + ref + ":" + dev)
}
func (f *fakeService) SetPoolSettings(_ context.Context, ref string, p model.PoolSettingsPatch) (model.PoolSettings, error) {
	return model.PoolSettings{KeepVersionsS: *p.KeepVersionsS}, f.rec("SetPoolSettings:" + ref + ":" + strconv.Itoa(*p.KeepVersionsS))
}
func (f *fakeService) Ignores(context.Context, string) ([]string, error) {
	return []string{"a"}, f.rec("Ignores")
}
func (f *fakeService) SetIgnores(_ context.Context, _ string, p []string) ([]string, error) {
	return p, f.rec("SetIgnores")
}
func (f *fakeService) AddIgnores(_ context.Context, _ string, p []string) ([]string, error) {
	return append([]string{"a"}, p...), f.rec("AddIgnores")
}
func (f *fakeService) RemoveIgnores(_ context.Context, _ string, p []string) ([]string, error) {
	return []string{}, f.rec("RemoveIgnores")
}
func (f *fakeService) Conflicts(context.Context, string) (model.ConflictsView, error) {
	return model.ConflictsView{Files: []string{"x.sync-conflict-1"}, Items: []model.ConflictItem{}}, f.rec("Conflicts")
}
func (f *fakeService) ConflictDiff(_ context.Context, ref, path string) (model.ConflictDiffView, error) {
	return model.ConflictDiffView{Item: model.ConflictItem{Path: path}, Text: true}, f.rec("ConflictDiff:" + ref + ":" + path)
}

// ResolveConflicts skips every item but the first, so a partial result must
// reach the caller.
func (f *fakeService) ResolveConflicts(_ context.Context, ref string, req model.ResolveRequest) (model.ResolveResult, error) {
	res := model.ResolveResult{}
	for i, it := range req.Items {
		r := model.ResolveItemResult{Path: it.Path, Result: "resolved"}
		if i == 0 {
			res.Resolved++
		} else {
			r.Result, r.Reason = "skipped", "changed"
			res.Skipped++
		}
		res.Items = append(res.Items, r)
	}
	return res, f.rec("ResolveConflicts:" + ref + ":" + req.Keep)
}
func (f *fakeService) SetDeviceName(_ context.Context, n string) error {
	return f.rec("SetDeviceName:" + n)
}
func (f *fakeService) GitSettings(context.Context) (model.GitSettingsView, error) {
	return model.GitSettingsView{Installed: true, CheckStat: "minimal"}, f.rec("GitSettings")
}

func (f *fakeService) ApplyGitSettings(context.Context) (model.GitSettingsView, error) {
	return model.GitSettingsView{Installed: true, CheckStat: "minimal"}, f.rec("ApplyGitSettings")
}

func (f *fakeService) DeviceAddresses(context.Context) (model.AddressesView, error) {
	return model.AddressesView{Addresses: []string{"tcp://h:1"}, Pools: []model.AddressPool{{Pool: "p", Announced: true}}}, f.rec("DeviceAddresses")
}
func (f *fakeService) Pending(_ context.Context, ref, device string, limit int) (model.PendingView, error) {
	v := model.PendingView{Pool: ref, Device: device, TotalItems: 2, TotalBytes: 30,
		Files: []model.PendingFile{{Path: "a b/ü.txt", Size: 30, Action: "change", Group: "queued"}}, Truncated: limit == 1}
	return v, f.rec(fmt.Sprintf("Pending:%s:%s:%d", ref, device, limit))
}
func (f *fakeService) History(_ context.Context, ref string, q model.HistoryQuery) ([]model.HistoryEntry, error) {
	var since string
	if !q.Since.IsZero() {
		since = q.Since.UTC().Format(time.RFC3339Nano)
	}
	es := []model.HistoryEntry{{At: time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC), Action: "modified", Kind: "file", Path: "a b/ü.txt",
		Device: "D", DeviceName: "hub", Origin: "remote"}}
	return es, f.rec(fmt.Sprintf("History:%s|%s|%s|%d|%s", ref, q.Device, q.Path, q.Limit, since))
}
func (f *fakeService) Stats(context.Context) (model.StatsView, error) {
	return model.StatsView{Devices: []model.DeviceTraffic{{Device: "D", Name: "hub", Today: model.Traffic{In: 1, Out: 2},
		Week: model.Traffic{In: 3, Out: 4}, Total: model.Traffic{In: 5, Out: 6}}}, Note: "per connection"}, f.rec("Stats")
}
func (f *fakeService) PoolStats(_ context.Context, ref string) (model.PoolStatsView, error) {
	at := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	return model.PoolStatsView{Pool: ref, Days: []model.DayCount{{Day: "2026-09-28", Local: 1, Remote: 2}},
		Members: []model.MemberView{{Device: "D", Name: "hub", LastSynced: &at, Addresses: []string{}}}}, f.rec("PoolStats:" + ref)
}
func (f *fakeService) SetDeviceAddresses(_ context.Context, a []string) (model.AddressesView, error) {
	return model.AddressesView{Addresses: a}, f.rec("SetDeviceAddresses:" + strings.Join(a, ","))
}
func (f *fakeService) PoolEvents(_ context.Context, ref string, limit int) ([]model.PoolEvent, error) {
	at := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	evs := []model.PoolEvent{{At: at, Lamport: 3, Device: "D", DeviceName: "hub", Type: "closed", Text: "closed",
		Applied: false, Reason: "author was not a member at that time"}}
	return evs, f.rec(fmt.Sprintf("PoolEvents:%s:%d", ref, limit))
}

// shortSocket keeps unix socket paths below the 108 byte limit.
func shortSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "bk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func startServer(t *testing.T, svc Service) *Client {
	t.Helper()
	sock := shortSocket(t)
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(Services{Pool: svc}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	httpSrv := &http.Server{Handler: srv.Handler()}
	go httpSrv.Serve(ln)
	t.Cleanup(func() { httpSrv.Shutdown(context.Background()) })
	fi, _ := os.Stat(sock)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket perm %v", fi.Mode().Perm())
	}
	return NewClient(sock)
}

func TestRoundTripAllMethods(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st, err := c.Status(ctx)
	must(err)
	if st.DeviceName != "dev" {
		t.Fatalf("status = %+v", st)
	}
	res, err := c.CreatePool(ctx, "Über", "/home/u/Ü ber", false)
	must(err)
	if res.Code != "BLK1-X" || res.Pool.Path != "/home/u/Ü ber" {
		t.Fatalf("create = %+v", res)
	}
	j, err := c.JoinPool(ctx, "BLK1-C", "/p", "n")
	must(err)
	if j.Status != "BLK1-C" || j.Name != "n" {
		t.Fatalf("join = %+v", j)
	}
	d, err := c.ShowPool(ctx, "a/b c")
	must(err)
	if d.Name != "a/b c" {
		t.Fatalf("ref with slash/space not preserved: %q", d.Name)
	}
	code, _ := c.Invite(ctx, "p")
	must(c.OpenPool(ctx, "p"))
	must(c.ClosePool(ctx, "p"))
	left, err := c.LeavePool(ctx, "p")
	must(err)
	if left.Note != "not told" {
		t.Fatalf("leave note = %q", left.Note)
	}
	must(c.RemoveMember(ctx, "p", "lap"))
	ign, _ := c.AddIgnores(ctx, "p", []string{"x"})
	conf, _ := c.Conflicts(ctx, "p")
	must(c.SetDeviceName(ctx, "neu"))
	if code != "BLK1-p" || !slices.Equal(ign, []string{"a", "x"}) || len(conf.Files) != 1 {
		t.Fatalf("code=%q ign=%v conf=%v", code, ign, conf)
	}
	for _, want := range []string{"OpenPool:p", "ClosePool:p", "LeavePool:p", "RemoveMember:p:lap", "SetDeviceName:neu"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("missing call %s in %v", want, f.calls)
		}
	}
}

func TestErrorKindsSurviveTransport(t *testing.T) {
	for _, kind := range []model.ErrorKind{model.KindUsage, model.KindNotFound, model.KindConflict} {
		f := &fakeService{err: model.Errorf(kind, "nope %s", kind)}
		c := startServer(t, f)
		err := c.OpenPool(context.Background(), "p")
		if model.KindOf(err) != kind || err.Error() != "nope "+string(kind) {
			t.Errorf("kind %s: got %v (%s)", kind, err, model.KindOf(err))
		}
	}
	f := &fakeService{err: errors.New("disk on fire")}
	c := startServer(t, f)
	if err := c.OpenPool(context.Background(), "p"); model.KindOf(err) != model.KindInternal {
		t.Errorf("internal: %v", err)
	}
}

func TestClientUnreachable(t *testing.T) {
	c := NewClient(shortSocket(t))
	if _, err := c.Status(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
}

func TestListenRefusesWhenDaemonRunning(t *testing.T) {
	sock := shortSocket(t)
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	if _, err := Listen(sock); !errors.Is(err, ErrDaemonRunning) {
		t.Fatalf("second Listen: %v", err)
	}
	if c, err := net.Dial("unix", sock); err != nil {
		t.Fatalf("first listener broken: %v", err)
	} else {
		c.Close()
	}
}

// TestListenUsesRestrictiveUmaskAndRestoresIt covers minor finding 9: Listen
// must not leave the socket briefly at the process's ambient umask mode,
// and must restore that ambient umask afterwards
// so it does not leak into anything else the process creates.
func TestListenUsesRestrictiveUmaskAndRestoresIt(t *testing.T) {
	const ambient = 0o022 // a permissive-ish umask a real process might run with
	prev := syscall.Umask(ambient)
	t.Cleanup(func() { syscall.Umask(prev) })

	sock := shortSocket(t)
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Listen must have put the ambient umask back exactly as it found it.
	got := syscall.Umask(ambient)
	syscall.Umask(got)
	if got != ambient {
		t.Fatalf("umask after Listen = %o, want restored to %o", got, ambient)
	}

	fi, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	// S2: the bind umask alone gives 0600; there is no chmod after it.
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket mode = %v, want 0600 from the bind umask", fi.Mode())
	}
}

// TestListenNeverExposesSocketAtAmbientUmaskMode is a race-hunting test for
// the window this closes: without the internal umask, net.Listen creates the
// socket at (0777 &^ ambient-umask) and only the later os.Chmod narrows it,
// so a fully permissive ambient umask (0) briefly leaves it world
// read/write/executable. A concurrent stat loop tries to catch that window.
func TestListenNeverExposesSocketAtAmbientUmaskMode(t *testing.T) {
	if testing.Short() {
		t.Skip("race-hunting test")
	}
	prev := syscall.Umask(0) // worst case for the bug: nothing masked at all
	t.Cleanup(func() { syscall.Umask(prev) })

	sock := shortSocket(t)
	var mu sync.Mutex
	var widest os.FileMode
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if fi, err := os.Stat(sock); err == nil {
				if p := fi.Mode().Perm(); p&0o077 != 0 {
					mu.Lock()
					if p > widest {
						widest = p
					}
					mu.Unlock()
				}
			}
		}
	}()
	ln, err := Listen(sock)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if widest != 0 {
		t.Fatalf("socket observed at mode %v (group/other accessible) during Listen", widest)
	}
}

func TestListenReplacesStaleSocket(t *testing.T) {
	sock := shortSocket(t)
	os.WriteFile(sock, nil, 0o600) // leftover file, nobody listening
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}

func TestRejectsUnknownJSONFields(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	var out map[string]any
	err := c.call(context.Background(), "POST", "/v1/pools", map[string]string{"name": "x", "pth": "/typo"}, &out)
	if model.KindOf(err) != model.KindUsage {
		t.Fatalf("err = %v", err)
	}
}

type fakeUpdate struct{ enabled bool }

func (f *fakeUpdate) UpdateInfo(context.Context) (model.UpdateView, error) {
	return model.UpdateView{Enabled: f.enabled, Current: "v0.5.2"}, nil
}
func (f *fakeUpdate) UpdateCheck(context.Context) (model.UpdateView, error) {
	return model.UpdateView{Latest: "v0.6.0", Available: true}, nil
}
func (f *fakeUpdate) UpdateSettings(_ context.Context, r model.UpdateSettingsRequest) (model.UpdateView, error) {
	f.enabled = r.Enabled
	return model.UpdateView{Enabled: r.Enabled}, nil
}

func TestUpdateRoundTrip(t *testing.T) {
	ctx := context.Background()
	f := &fakeUpdate{}
	srv := httptest.NewServer(NewServer(Services{Pool: &fakeService{}, Update: f}, slog.New(slog.DiscardHandler)).Handler())
	defer srv.Close()
	c := &Client{hc: &http.Client{Transport: toServer(srv.Listener.Addr().String())}}
	if v, err := c.UpdateSettings(ctx, model.UpdateSettingsRequest{Enabled: true}); err != nil || !v.Enabled || !f.enabled {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := c.UpdateInfo(ctx); err != nil || !v.Enabled || v.Current != "v0.5.2" || v.CheckedAt != nil {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := c.UpdateCheck(ctx); err != nil || !v.Available || v.Latest != "v0.6.0" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := startServer(t, &fakeService{}).UpdateInfo(ctx); model.KindOf(err) == "" || err == nil {
		t.Fatalf("without the part: %v", err)
	}
}

func toServer(addr string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}}
}

func TestGitSettingsRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	for _, call := range []func(context.Context) (model.GitSettingsView, error){c.GitSettings, c.ApplyGitSettings} {
		if v, err := call(context.Background()); err != nil || !v.Installed || v.CheckStat != "minimal" {
			t.Fatalf("%+v %v", v, err)
		}
	}
	if !slices.Equal(f.calls, []string{"GitSettings", "ApplyGitSettings"}) {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestDeviceAddressesRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	v, err := c.SetDeviceAddresses(context.Background(), []string{"tcp://a:1", "quic://a:1"})
	if err != nil || !slices.Equal(v.Addresses, []string{"tcp://a:1", "quic://a:1"}) {
		t.Fatalf("%+v %v", v, err)
	}
	v, err = c.DeviceAddresses(context.Background())
	if err != nil || !v.Pools[0].Announced {
		t.Fatalf("%+v %v", v, err)
	}
	if !slices.Equal(f.calls, []string{"SetDeviceAddresses:tcp://a:1,quic://a:1", "DeviceAddresses"}) {
		t.Fatalf("calls = %v", f.calls)
	}
}

// TestPendingRoundTrip checks that ref (with slash and space), device and
// limit reach the service unchanged, and that an invalid limit is a usage
// error.
func TestPendingRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	ctx := context.Background()
	v, err := c.Pending(ctx, "a/b c", "hub 1", 1)
	if err != nil || v.Pool != "a/b c" || v.Device != "hub 1" || !v.Truncated || len(v.Files) != 1 || v.Files[0].Path != "a b/ü.txt" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := c.Pending(ctx, "p", "", 0); err != nil { // --all: no limit, no device
		t.Fatal(err)
	}
	if _, err := c.Pending(ctx, "p", "&x=1", 100); err != nil {
		t.Fatal(err)
	}
	want := []string{"Pending:a/b c:hub 1:1", "Pending:p::0", "Pending:p:&x=1:100"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls = %q", f.calls)
	}
	var out model.PendingView
	if err := c.call(ctx, "GET", "/v1/pools/p/pending?limit=abc", nil, &out); model.KindOf(err) != model.KindUsage {
		t.Fatalf("invalid limit: %v", err)
	}
}

// TestHistoryRoundTrip checks that ref (special characters), since (exact,
// sub-second and time zone), device, path (with space) and limit reach the
// service unchanged, and that invalid since/limit are usage errors.
func TestHistoryRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	ctx := context.Background()
	since := time.Date(2026, 9, 1, 13, 14, 15, 123456789, time.FixedZone("CEST", 2*3600))
	es, err := c.History(ctx, "a/b c&d?", model.HistoryQuery{Since: since, Device: "hub 1", Path: "src dir/ü", Limit: 7})
	if err != nil || len(es) != 1 || es[0].Path != "a b/ü.txt" || es[0].DeviceName != "hub" || !es[0].At.Equal(time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", es, err)
	}
	if _, err := c.History(ctx, "p", model.HistoryQuery{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"History:a/b c&d?|hub 1|src dir/ü|7|2026-09-01T11:14:15.123456789Z", "History:p|||0|"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls = %q", f.calls)
	}
	var out []model.HistoryEntry
	for _, q := range []string{"since=yesterday", "limit=x"} {
		if err := c.call(ctx, "GET", "/v1/pools/p/history?"+q, nil, &out); model.KindOf(err) != model.KindUsage {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// TestPoolEventsRoundTrip checks that a pool ref with special characters and
// the limit reach the service unchanged, that an event's Applied/Reason
// survive the round trip, and that an invalid limit is a usage error.
func TestPoolEventsRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	ctx := context.Background()
	evs, err := c.PoolEvents(ctx, "a/b c&d?", 5)
	if err != nil || len(evs) != 1 || evs[0].Text != "closed" || evs[0].Applied || evs[0].Reason == "" {
		t.Fatalf("%+v %v", evs, err)
	}
	if _, err := c.PoolEvents(ctx, "p", 0); err != nil {
		t.Fatal(err)
	}
	want := []string{"PoolEvents:a/b c&d?:5", "PoolEvents:p:0"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls = %q", f.calls)
	}
	var out []model.PoolEvent
	if err := c.call(ctx, "GET", "/v1/pools/p/events?limit=abc", nil, &out); model.KindOf(err) != model.KindUsage {
		t.Fatalf("invalid limit: %v", err)
	}
}

// TestStatsRoundTrip checks both statistics endpoints, including a pool ref
// with special characters.
func TestStatsRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	ctx := context.Background()
	sv, err := c.Stats(ctx)
	want := model.DeviceTraffic{Device: "D", Name: "hub", Today: model.Traffic{In: 1, Out: 2}, Week: model.Traffic{In: 3, Out: 4}, Total: model.Traffic{In: 5, Out: 6}}
	if err != nil || len(sv.Devices) != 1 || sv.Devices[0] != want || sv.Note != "per connection" {
		t.Fatalf("%+v %v", sv, err)
	}
	ps, err := c.PoolStats(ctx, "a/b c&d?")
	if err != nil || ps.Pool != "a/b c&d?" || len(ps.Days) != 1 || ps.Days[0] != (model.DayCount{Day: "2026-09-28", Local: 1, Remote: 2}) ||
		len(ps.Members) != 1 || ps.Members[0].LastSynced == nil || !ps.Members[0].LastSynced.Equal(time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", ps, err)
	}
	if want := []string{"Stats", "PoolStats:a/b c&d?"}; !slices.Equal(f.calls, want) {
		t.Fatalf("calls = %q", f.calls)
	}
	f.err = model.Errorf(model.KindNotFound, "no pool")
	if _, err := c.PoolStats(ctx, "x"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("error kind: %v", err)
	}
}

func TestNeedReportsMissingService(t *testing.T) {
	if err := need(nil, "backup"); model.KindOf(err) != model.KindNotFound || !strings.Contains(err.Error(), "backup is not available") {
		t.Fatal(err)
	}
	var b BackupService = &fakeService{}
	if err := need(b, "backup"); err != nil {
		t.Fatal(err)
	}
}

func TestSetPoolSettingsRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	v := 3600
	got, err := c.SetPoolSettings(context.Background(), "p q", model.PoolSettingsPatch{KeepVersionsS: &v})
	if err != nil || got.KeepVersionsS != 3600 || f.calls[0] != "SetPoolSettings:p q:3600" {
		t.Fatalf("%+v %v %v", got, err, f.calls)
	}
}

func startFull(t *testing.T, f *fakeService, s Services) *Client {
	t.Helper()
	ln, err := net.Listen("unix", shortSocket(t))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewServer(s, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return NewClient(ln.Addr().String())
}

func (f *fakeService) BackupInit(_ context.Context, r model.BackupInitRequest) (model.BackupInitResult, error) {
	return model.BackupInitResult{Target: r.Target, Passphrase: "PASS"}, f.rec("BackupInit:" + r.Target + ":" + r.SSHKey)
}
func (f *fakeService) BackupEnable(_ context.Context, ref string) (model.BackupEnableResult, error) {
	return model.BackupEnableResult{Pool: ref, PaperKey: "KEY"}, f.rec("BackupEnable:" + ref)
}
func (f *fakeService) BackupDisable(_ context.Context, ref string) error {
	return f.rec("BackupDisable:" + ref)
}
func (f *fakeService) BackupSet(_ context.Context, r model.BackupSetRequest) (model.BackupSettingsView, error) {
	q := -1
	if r.Patch.QuietS != nil {
		q = *r.Patch.QuietS
	}
	return model.BackupSettingsView{Pool: r.Pool}, f.rec(fmt.Sprintf("BackupSet:%s:%d:%v", r.Pool, q, r.Reset))
}
func (f *fakeService) BackupStatus(_ context.Context, ref string) ([]model.BackupStatusView, error) {
	return []model.BackupStatusView{{Pool: "p", State: model.BackupOK}}, f.rec("BackupStatus:" + ref)
}
func (f *fakeService) BackupRun(_ context.Context, r model.BackupRunRequest) (model.BackupStatusView, error) {
	return model.BackupStatusView{Pool: r.Pool, State: model.BackupOK}, f.rec(fmt.Sprintf("BackupRun:%s:%v:%v", r.Pool, r.AcceptShrink, r.NoWait))
}
func (f *fakeService) BackupLog(_ context.Context, ref string, q model.BackupLogQuery) ([]model.BackupRunView, error) {
	return []model.BackupRunView{{Result: "ok"}}, f.rec(fmt.Sprintf("BackupLog:%s:%s:%v:%d", ref, q.Since.UTC().Format(time.RFC3339), q.FailedOnly, q.Limit))
}
func (f *fakeService) BackupEnv(_ context.Context, ref string) (model.BackupEnvView, error) {
	return model.BackupEnvView{Pool: ref, Lines: []string{"export BORG_REPO='/r'"}}, f.rec("BackupEnv:" + ref)
}
func (f *fakeService) BackupReindex(_ context.Context, ref string) (model.BackupStatusView, error) {
	return model.BackupStatusView{Pool: ref}, f.rec("BackupReindex:" + ref)
}
func (f *fakeService) RemoteSettingsStatus(context.Context) (model.RemoteSettingsView, error) {
	return model.RemoteSettingsView{Limits: model.DefaultRemoteSettingsLimits()}, f.rec("RemoteSettingsStatus")
}
func (f *fakeService) SetRemoteSettings(_ context.Context, r model.RemoteSettingsRequest) (model.RemoteSettingsView, error) {
	daily := -1
	if r.Limits != nil {
		daily = r.Limits.MinKeepDaily
	}
	return model.RemoteSettingsView{Allowed: r.Allow}, f.rec(fmt.Sprintf("SetRemoteSettings:%v:%d", r.Allow, daily))
}

func TestBackupRoutes(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Backup: f})
	ctx := context.Background()
	if r, err := c.BackupInit(ctx, model.BackupInitRequest{Target: "/t", SSHKey: "/k"}); err != nil || r.Passphrase != "PASS" {
		t.Fatal(r, err)
	}
	c.BackupEnable(ctx, "p q")
	c.BackupDisable(ctx, "p")
	z := 0
	c.BackupSet(ctx, model.BackupSetRequest{Pool: "p", Patch: model.BackupSettingsPatch{QuietS: &z}, Reset: true})
	c.BackupStatus(ctx, "p")
	c.BackupRun(ctx, model.BackupRunRequest{Pool: "p", AcceptShrink: true})
	since := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	c.BackupLog(ctx, "p", model.BackupLogQuery{Since: since, FailedOnly: true, Limit: 5})
	if v, err := c.BackupEnv(ctx, "p"); err != nil || len(v.Lines) != 1 {
		t.Fatal(v, err)
	}
	c.BackupReindex(ctx, "p")
	want := []string{"BackupInit:/t:/k", "BackupEnable:p q", "BackupDisable:p", "BackupSet:p:0:true", "BackupStatus:p",
		"BackupRun:p:true:false", "BackupLog:p:2026-10-01T00:00:00Z:true:5", "BackupEnv:p", "BackupReindex:p"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("%q", f.calls)
	}
}

func TestRemoteSettingsRoutes(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Backup: f})
	ctx := context.Background()
	if v, err := c.RemoteSettingsStatus(ctx); err != nil || v.Limits.MinKeepDaily != 7 {
		t.Fatal(v, err)
	}
	lim := model.DefaultRemoteSettingsLimits()
	lim.MinKeepDaily = 14
	if v, err := c.SetRemoteSettings(ctx, model.RemoteSettingsRequest{Allow: true, Limits: &lim}); err != nil || !v.Allowed {
		t.Fatal(v, err)
	}
	c.SetRemoteSettings(ctx, model.RemoteSettingsRequest{})
	want := []string{"RemoteSettingsStatus", "SetRemoteSettings:true:14", "SetRemoteSettings:false:-1"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("%v", f.calls)
	}
	// without a backup manager: not available
	c = startFull(t, f, Services{Pool: f})
	if _, err := c.RemoteSettingsStatus(ctx); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func TestBackupLogWithoutSinceAndBadQuery(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Backup: f})
	if _, err := c.BackupLog(context.Background(), "a/b", model.BackupLogQuery{}); err != nil {
		t.Fatal(err)
	}
	if want := "BackupLog:a/b:0001-01-01T00:00:00Z:false:0"; len(f.calls) != 1 || f.calls[0] != want {
		t.Fatalf("%q", f.calls)
	}
	var out []model.BackupRunView
	for _, q := range []string{"since=yesterday", "limit=x"} {
		if err := c.call(context.Background(), http.MethodGet, "/v1/backup/pools/p/log?"+q, nil, &out); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func TestBackupErrorKindsPassThrough(t *testing.T) {
	f := &fakeService{err: model.Errorf(model.KindConflict, "busy")}
	c := startFull(t, f, Services{Pool: f, Backup: f})
	if _, err := c.BackupRun(context.Background(), model.BackupRunRequest{Pool: "p"}); model.KindOf(err) != model.KindConflict {
		t.Fatal(err)
	}
}

func TestBackupUnavailableWithoutService(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f})
	if _, err := c.BackupStatus(context.Background(), ""); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if err := c.BackupDisable(context.Background(), "p"); model.KindOf(err) != model.KindNotFound || len(f.calls) != 0 {
		t.Fatal(err, f.calls)
	}
}

func (f *fakeService) NotifyStatus(context.Context) (model.NotifyStatusView, error) {
	return model.NotifyStatusView{Alarms: []model.AlarmView{{ID: "a1"}}}, f.rec("NotifyStatus")
}
func (f *fakeService) NotifyHistory(ctx context.Context, since time.Time) ([]model.AlarmView, error) {
	model.AddNote(ctx, "alarms of the hub not listed: hub not reachable:\n ä")
	return []model.AlarmView{{ID: "a1"}}, f.rec("NotifyHistory:" + since.UTC().Format(time.RFC3339))
}
func (f *fakeService) NotifyAck(_ context.Context, r model.NotifyAckRequest) (model.NotifyAckResult, error) {
	return model.NotifyAckResult{Acked: 1}, f.rec(fmt.Sprintf("NotifyAck:%s:%v", r.ID, r.All))
}
func (f *fakeService) NotifySet(_ context.Context, r model.NotifySetRequest) (model.NotifySetResult, error) {
	s := -1
	if r.StaleS != nil {
		s = *r.StaleS
	}
	return model.NotifySetResult{Topic: "blackup-t"}, f.rec(fmt.Sprintf("NotifySet:%s:%s:%d:%v", r.Channel, r.Device, s, r.GenerateTopic))
}
func (f *fakeService) NotifyTest(_ context.Context, ch string) ([]model.ChannelTestResult, error) {
	return []model.ChannelTestResult{{Channel: "ntfy", OK: true}}, f.rec("NotifyTest:" + ch)
}

func TestNotifyRoutes(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Notify: f})
	ctx := context.Background()
	if v, err := c.NotifyStatus(ctx); err != nil || len(v.Alarms) != 1 {
		t.Fatal(v, err)
	}
	c.NotifyHistory(ctx, time.Time{})
	if h, err := c.NotifyHistory(ctx, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)); err != nil || len(h) != 1 {
		t.Fatal(h, err)
	}
	c.NotifyAck(ctx, model.NotifyAckRequest{ID: "a1b2"})
	c.NotifyAck(ctx, model.NotifyAckRequest{All: true})
	z := 0
	if r, err := c.NotifySet(ctx, model.NotifySetRequest{Channel: "stale", Device: "lap", StaleS: &z}); err != nil || r.Topic != "blackup-t" {
		t.Fatal(r, err)
	}
	c.NotifySet(ctx, model.NotifySetRequest{Channel: "ntfy", GenerateTopic: true})
	if r, err := c.NotifyTest(ctx, "mail"); err != nil || len(r) != 1 || !r[0].OK {
		t.Fatal(r, err)
	}
	c.NotifyTest(ctx, "")
	want := []string{"NotifyStatus", "NotifyHistory:0001-01-01T00:00:00Z", "NotifyHistory:2026-10-01T00:00:00Z", "NotifyAck:a1b2:false",
		"NotifyAck::true", "NotifySet:stale:lap:0:false", "NotifySet:ntfy::-1:true", "NotifyTest:mail", "NotifyTest:"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("%q", f.calls)
	}
	var out []model.AlarmView
	if err := c.call(ctx, http.MethodGet, "/v1/notify/history?since=yesterday", nil, &out); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
}

func TestNotifyUnavailableWithoutService(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f})
	if _, err := c.NotifyStatus(context.Background()); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if _, err := c.NotifyAck(context.Background(), model.NotifyAckRequest{All: true}); model.KindOf(err) != model.KindNotFound || len(f.calls) != 0 {
		t.Fatal(err, f.calls)
	}
}

func TestNotifyErrorKindsPassThrough(t *testing.T) {
	f := &fakeService{err: model.Errorf(model.KindConflict, "notify.json is invalid")}
	c := startFull(t, f, Services{Pool: f, Notify: f})
	if _, err := c.NotifySet(context.Background(), model.NotifySetRequest{Channel: "mail"}); model.KindOf(err) != model.KindConflict {
		t.Fatal(err)
	}
}

func (f *fakeService) Versions(_ context.Context, req model.VersionsRequest) (model.VersionsView, error) {
	return model.VersionsView{Pool: req.Pool, Path: req.Path, Kind: model.KindFile}, f.rec("Versions:" + req.Pool + ":" + req.Path)
}
func (f *fakeService) Restore(_ context.Context, r model.RestoreRequest) (model.RestoreSummary, error) {
	at := ""
	if r.At != nil {
		at = r.At.UTC().Format(time.RFC3339)
	}
	return model.RestoreSummary{Target: r.To, Files: 2},
		f.rec(fmt.Sprintf("Restore:%s:%s:%s:%s:%s:%v", r.Pool, strings.Join(r.Paths, ","), r.Version, at, r.To, r.InPlace))
}

func TestVersionRoutes(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	ctx := context.Background()
	if v, err := c.Versions(ctx, model.VersionsRequest{Pool: "p q", Path: "a/b c.txt"}); err != nil || v.Kind != model.KindFile || v.Path != "a/b c.txt" {
		t.Fatal(v, err)
	}
	at := time.Date(2026, 10, 8, 18, 0, 0, 0, time.FixedZone("CEST", 2*3600))
	if s, err := c.Restore(ctx, model.RestoreRequest{Pool: "p", Paths: []string{"a", "b"}, At: &at, To: "/t"}); err != nil || s.Files != 2 || s.Target != "/t" {
		t.Fatal(s, err)
	}
	c.Restore(ctx, model.RestoreRequest{Pool: "p", Paths: []string{"a"}, Version: "backup:x", InPlace: true})
	want := []string{"Versions:p q:a/b c.txt", "Restore:p:a,b::2026-10-08T16:00:00Z:/t:false", "Restore:p:a:backup:x:::true"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("%q", f.calls)
	}
}

func (f *fakeService) States(_ context.Context, r model.StatesRequest) (model.StatesView, error) {
	return model.StatesView{Pool: r.Pool}, f.rec(fmt.Sprintf("States:%s:%v", r.Pool, r.Refresh))
}
func (f *fakeService) Browse(_ context.Context, r model.BrowseRequest) (model.BrowseView, error) {
	return model.BrowseView{Dir: r.Dir, At: r.At}, f.rec(fmt.Sprintf("Browse:%s:%s:%s:%s:%v:%d", r.Pool, r.Dir, r.At, r.Search, r.Deleted, r.Offset))
}
func (f *fakeService) PathHistory(_ context.Context, r model.PathHistoryRequest) (model.PathHistoryView, error) {
	return model.PathHistoryView{Path: r.Path}, f.rec(fmt.Sprintf("PathHistory:%s:%s:%d", r.Pool, r.Path, r.Offset))
}

// The explorer asks with POST and changes nothing, so the watchers are not
// told; lists are [] even when the daemon sends null.
func TestExplorerRoutes(t *testing.T) {
	f := &fakeService{}
	changed := 0
	c := startFull(t, f, Services{Pool: f, Versions: f, OnChange: func() { changed++ }})
	ctx := context.Background()
	if v, err := c.States(ctx, model.StatesRequest{Pool: "p", Refresh: true}); err != nil || v.Pool != "p" || v.States == nil {
		t.Fatal(v, err)
	}
	if v, err := c.Browse(ctx, model.BrowseRequest{Pool: "p", Dir: "a/b c", At: "backup:x", Search: "ü", Deleted: true, Offset: 500}); err != nil || v.Dir != "a/b c" || v.At != "backup:x" || v.Entries == nil {
		t.Fatal(v, err)
	}
	if v, err := c.PathHistory(ctx, model.PathHistoryRequest{Pool: "p", Path: "a", Offset: 20}); err != nil || v.Path != "a" || v.Entries == nil {
		t.Fatal(v, err)
	}
	if want := []string{"States:p:true", "Browse:p:a/b c:backup:x:ü:true:500", "PathHistory:p:a:20"}; !slices.Equal(f.calls, want) || changed != 0 {
		t.Fatalf("%q, changed %d", f.calls, changed)
	}
	for _, route := range []string{"states", "browse", "history"} {
		if err := c.call(ctx, http.MethodPost, "/v1/explorer/"+route, map[string]string{"evil": "1"}, nil); model.KindOf(err) != model.KindUsage {
			t.Fatal(route, err)
		}
	}
	c = startFull(t, f, Services{Pool: f})
	if _, err := c.Browse(ctx, model.BrowseRequest{Pool: "p"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func (f *fakeService) RestorePreview(_ context.Context, r model.RestoreRequest) (model.RestorePreview, error) {
	return model.RestorePreview{Back: 3}, f.rec(fmt.Sprintf("RestorePreview:%s:%s:%v", r.Pool, r.Version, r.Beside))
}
func (f *fakeService) RestoreStart(_ context.Context, r model.RestoreRequest) (model.RestoreJob, error) {
	return model.RestoreJob{ID: "j", State: model.RestoreRunning, Request: r}, f.rec(fmt.Sprintf("RestoreStart:%s:%s:%v", r.Pool, r.Version, r.InPlace))
}
func (f *fakeService) RestoreJob(_ context.Context, pool string) (model.RestoreJob, error) {
	return model.RestoreJob{ID: "j", State: model.RestoreDone, Summary: &model.RestoreSummary{Files: 2}}, f.rec("RestoreJob:" + pool)
}
func (f *fakeService) RestoreCancel(_ context.Context, pool string) (model.RestoreJob, error) {
	return model.RestoreJob{ID: "j"}, f.rec("RestoreCancel:" + pool)
}

// Only the start and the end of a restore are changes; lists are [] even when
// the daemon sends null.
func TestRestoreJobRoutes(t *testing.T) {
	f := &fakeService{}
	changed := 0
	c := startFull(t, f, Services{Pool: f, Versions: f, OnChange: func() { changed++ }})
	ctx := context.Background()
	if v, err := c.RestorePreview(ctx, model.RestoreRequest{Pool: "p", Paths: []string{"a"}, Version: "backup:x", Beside: true}); err != nil || v.Back != 3 || v.Reasons == nil {
		t.Fatal(v, err)
	}
	if j, err := c.RestoreJob(ctx, "p q&ü"); err != nil || j.State != model.RestoreDone || j.Summary == nil || j.Summary.Files != 2 || j.Summary.Skipped == nil || j.Request.Paths == nil {
		t.Fatal(j, err)
	}
	if changed != 0 {
		t.Fatal("reading told the watchers")
	}
	if j, err := c.RestoreStart(ctx, model.RestoreRequest{Pool: "p", Paths: []string{"a"}, Version: "backup:x", InPlace: true}); err != nil || j.ID != "j" || j.State != model.RestoreRunning || !slices.Equal(j.Request.Paths, []string{"a"}) {
		t.Fatal(j, err)
	}
	if j, err := c.RestoreCancel(ctx, "p"); err != nil || j.ID != "j" {
		t.Fatal(j, err)
	}
	if want := []string{"RestorePreview:p:backup:x:true", "RestoreJob:p q&ü", "RestoreStart:p:backup:x:true", "RestoreCancel:p"}; !slices.Equal(f.calls, want) || changed != 2 {
		t.Fatalf("%q, changed %d", f.calls, changed)
	}
	for _, route := range []string{"preview", "start", "cancel"} {
		if err := c.call(ctx, http.MethodPost, "/v1/restore/"+route, map[string]string{"evil": "1"}, nil); model.KindOf(err) != model.KindUsage {
			t.Fatal(route, err)
		}
	}
	c = startFull(t, f, Services{Pool: f})
	if _, err := c.RestoreJob(ctx, "p"); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func TestVersionsUnavailableWithoutService(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f})
	if _, err := c.Versions(context.Background(), model.VersionsRequest{Pool: "p", Path: "a"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if _, err := c.Restore(context.Background(), model.RestoreRequest{Pool: "p", Paths: []string{"a"}, Version: "current"}); model.KindOf(err) != model.KindNotFound || len(f.calls) != 0 {
		t.Fatal(err, f.calls)
	}
}

// --json lists of a restore are [] even when the daemon sends null.
func TestRestoreSkippedNeverNull(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	s, err := c.Restore(context.Background(), model.RestoreRequest{Pool: "p", Paths: []string{"a"}, Version: "current"})
	if err != nil || s.Skipped == nil {
		t.Fatal(s, err)
	}
	v, err := c.Versions(context.Background(), model.VersionsRequest{Pool: "p", Path: "a"})
	if err != nil || v.Files == nil || v.Points == nil || v.Notes == nil {
		t.Fatal(v, err)
	}
}

func (f *fakeService) RemoteShow(context.Context) (model.RemoteView, error) {
	return model.RemoteView{Configured: true, Target: "hub", Device: "D"}, f.rec("RemoteShow")
}
func (f *fakeService) RemoteSet(_ context.Context, target string) (model.RemoteView, error) {
	return model.RemoteView{Configured: true, Target: target}, f.rec("RemoteSet:" + target)
}
func (f *fakeService) RemoteClear(context.Context) error { return f.rec("RemoteClear") }
func (f *fakeService) RemoteServe(_ context.Context, device string, req model.RemoteRequest, w io.Writer) error {
	if err := f.rec("RemoteServe:" + device + ":" + req.Op + ":" + strings.Join(req.Paths, ",")); err != nil {
		return err
	}
	switch device {
	case "FLOOD":
		chunk := make([]byte, 64<<10)
		for {
			if _, err := w.Write(chunk); err != nil {
				f.flood <- err
				return err
			}
		}
	case "BIG":
		_, err := w.Write(make([]byte, 16<<20))
		return err
	case "EARLY":
		return model.Errorf(model.KindUsage, "this device is not a member of that pool")
	case "MID":
		io.WriteString(w, "partial")
		return errors.New("borg failed")
	}
	_, err := io.WriteString(w, "STREAM:"+device+":"+req.Op)
	return err
}

func TestRemoteRoutes(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	ctx := context.Background()
	if v, err := c.RemoteShow(ctx); err != nil || !v.Configured || v.Target != "hub" {
		t.Fatal(v, err)
	}
	if v, err := c.RemoteSet(ctx, "user@hub"); err != nil || v.Target != "user@hub" {
		t.Fatal(v, err)
	}
	if err := c.RemoteClear(ctx); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	dev := "AAAAAAA-BBBBBBB"
	if err := c.RemoteServe(ctx, dev, model.RemoteRequest{Op: "export", Paths: []string{"a b", ""}}, &out); err != nil || out.String() != "STREAM:"+dev+":export" {
		t.Fatal(out.String(), err)
	}
	want := []string{"RemoteShow", "RemoteSet:user@hub", "RemoteClear", "RemoteServe:" + dev + ":export:a b,"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("%q", f.calls)
	}
}

// An error before the first byte keeps its kind; one after it breaks the
// stream (never a short stream that looks complete).
func TestRemoteServeErrors(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	ctx := context.Background()
	var out strings.Builder
	err := c.RemoteServe(ctx, "EARLY", model.RemoteRequest{Op: "versions"}, &out)
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "not a member") || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := c.RemoteServe(ctx, "MID", model.RemoteRequest{Op: "export"}, &out); err == nil {
		t.Fatalf("a broken stream must fail: %q", out.String())
	}
	var e model.Error
	if err := c.call(ctx, http.MethodPost, "/v1/remote/serve?device=X", map[string]string{"op": "alarms", "evil": "1"}, &e); model.KindOf(err) != model.KindUsage {
		t.Fatal("unknown fields must be refused", err)
	}
	c2 := startFull(t, f, Services{Pool: f})
	if err := c2.RemoteServe(ctx, "X", model.RemoteRequest{Op: "alarms"}, &out); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if _, err := c2.RemoteShow(ctx); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

// Notes of a request (e.g. "hub not reachable") reach the caller's context.
func TestNotesTravelToTheClient(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Notify: f})
	ctx, notes := model.WithNotes(context.Background())
	if _, err := c.NotifyHistory(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := notes.List(); len(got) != 1 || got[0] != "alarms of the hub not listed: hub not reachable:\n ä" {
		t.Fatalf("%q", got)
	}
	if _, err := c.NotifyHistory(context.Background(), time.Time{}); err != nil {
		t.Fatal("no collector: notes are dropped", err)
	}
}

// I3: a client that stops reading an export must not hold the hub's borg
// export forever: a write without progress for remoteStall fails.
func TestRemoteServeStalledReaderEndsTheExport(t *testing.T) {
	old := remoteStall
	remoteStall = 300 * time.Millisecond
	t.Cleanup(func() { remoteStall = old })
	f := &fakeService{flood: make(chan error, 1)}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	hr, err := http.NewRequest(http.MethodPost, "http://blackup/v1/remote/serve?device=FLOOD", strings.NewReader(`{"op":"export"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.hc.Do(hr)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	resp.Body.Read(make([]byte, 1)) // then stop reading
	select {
	case err := <-f.flood:
		if err == nil {
			t.Fatal("no write error")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the export kept waiting for the stalled reader")
	}
}

// A slow reader that keeps reading gets its answer, also one the service
// writes at once and that takes longer than remoteStall as a whole.
func TestRemoteServeSlowReaderOfOneBigWrite(t *testing.T) {
	old := remoteStall
	remoteStall = 600 * time.Millisecond
	t.Cleanup(func() { remoteStall = old })
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	hr, err := http.NewRequest(http.MethodPost, "http://blackup/v1/remote/serve?device=BIG", strings.NewReader(`{"op":"catalogue"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.hc.Do(hr)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	total, buf := 0, make([]byte, 256<<10)
	for {
		n, err := io.ReadFull(resp.Body, buf)
		total += n
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("after %d bytes: %v", total, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if total != 16<<20 {
		t.Fatal(total)
	}
}

// The answer to catalogue has an end, also for a reader that takes a little again
// and again; an export has none.
func TestRemoteServeListHasAnEnd(t *testing.T) {
	old := remoteList
	remoteList = 700 * time.Millisecond
	t.Cleanup(func() { remoteList = old })
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	for op, whole := range map[string]bool{"catalogue": false, "export": true} {
		hr, err := http.NewRequest(http.MethodPost, "http://blackup/v1/remote/serve?device=BIG", strings.NewReader(`{"op":"`+op+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.hc.Do(hr)
		if err != nil {
			t.Fatal(err)
		}
		total, buf := 0, make([]byte, 256<<10)
		for err == nil {
			var n int
			n, err = io.ReadFull(resp.Body, buf)
			total += n
			time.Sleep(25 * time.Millisecond)
		}
		resp.Body.Close()
		if (total == 16<<20 && err == io.EOF) != whole {
			t.Errorf("%s: %d bytes, %v", op, total, err)
		}
	}
}

// A ResponseWriter that cannot take a write deadline leaves the export
// without stall guard: that is logged, not ignored.
func TestRemoteServeLogsMissingStallGuard(t *testing.T) {
	f := &fakeService{}
	var logs strings.Builder
	srv := NewServer(Services{Pool: f, Versions: f}, slog.New(slog.NewTextHandler(&logs, nil)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/remote/serve?device=D", strings.NewReader(`{"op":"alarms"}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "STREAM:D:alarms" || strings.Count(logs.String(), "without stall guard") != 1 {
		t.Fatalf("%d %q %q", rec.Code, rec.Body.String(), logs.String())
	}
}

func TestErrorCodeSurvivesTransport(t *testing.T) {
	f := &fakeService{err: model.ErrorWithCode(model.KindUsage, model.CodeRemoteSettingsDenied, "only on the hub")}
	c := startServer(t, f)
	err := c.OpenPool(context.Background(), "p")
	if model.KindOf(err) != model.KindUsage || model.CodeOf(err) != model.CodeRemoteSettingsDenied || err.Error() != "only on the hub" {
		t.Fatalf("got %v kind=%s code=%q", err, model.KindOf(err), model.CodeOf(err))
	}
}

// P4-83b: an unreachable hub reaches the GUI as "not possible right now"
// (conflict) with its code, not as an internal error.
func TestHubUnreachableSurvivesTransport(t *testing.T) {
	f := &fakeService{err: model.WithCode(model.KindConflict, model.CodeHubUnreachable,
		fmt.Errorf("%w: ssh: connect to host docker port 22: Connection timed out", model.ErrHubUnreachable))}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	_, err := c.HubBackupInfo(context.Background())
	if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodeHubUnreachable ||
		err.Error() != "hub not reachable: ssh: connect to host docker port 22: Connection timed out" {
		t.Fatalf("got %v kind=%s code=%q", err, model.KindOf(err), model.CodeOf(err))
	}
}

func TestStatusReportsAPILevel(t *testing.T) {
	c := startServer(t, &fakeService{})
	st, err := c.Status(context.Background())
	if err != nil || st.APILevel != model.APILevel {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

func (f *fakeService) HubInfo(context.Context) (model.HubInfoView, error) {
	return model.HubInfoView{Version: "v0.6.0", Older: true}, f.rec("HubInfo")
}

func (f *fakeService) HubBackupInfo(context.Context) (model.HubBackupView, error) {
	return model.HubBackupView{Pools: []model.HubBackupPool{{PoolID: "abcd2345abcd2345", Pool: "p"}}}, f.rec("HubBackupInfo")
}
func (f *fakeService) HubBackupSet(_ context.Context, r model.HubBackupSetRequest) (model.HubBackupView, error) {
	return model.HubBackupView{Pools: []model.HubBackupPool{}}, f.rec(fmt.Sprintf("HubBackupSet:%s:%d", r.PoolID, *r.Patch.KeepDaily))
}

func TestHubSettingsRoutes(t *testing.T) {
	f := &fakeService{}
	c := startFull(t, f, Services{Pool: f, Versions: f})
	ctx := context.Background()
	if v, err := c.HubInfo(ctx); err != nil || v.Version != "v0.6.0" || !v.Older {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := c.HubBackupInfo(ctx); err != nil || len(v.Pools) != 1 {
		t.Fatal(v, err)
	}
	n := 9
	if _, err := c.HubBackupSet(ctx, model.HubBackupSetRequest{PoolID: "p q", Patch: model.BackupSettingsPatch{KeepDaily: &n}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.calls, []string{"HubInfo", "HubBackupInfo", "HubBackupSet:p q:9"}) {
		t.Fatalf("%v", f.calls)
	}
}

func TestConflictDiffAndResolveRoundTrip(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	ctx := context.Background()
	copy := "dir/a b#1.sync-conflict-20261010-120000-ABCDEFG.txt"
	d, err := c.ConflictDiff(ctx, "my pool", copy)
	if err != nil || d.Item.Path != copy || !d.Text {
		t.Fatalf("diff = %+v %v", d, err)
	}
	res, err := c.ResolveConflicts(ctx, "my pool", model.ResolveRequest{Keep: "copy",
		Items: []model.ResolveItem{{Path: copy}, {Path: "x.sync-conflict-20261010-120000-ABCDEFG"}}})
	if err != nil || res.Resolved != 1 || res.Skipped != 1 || len(res.Items) != 2 || res.Items[1].Reason != "changed" {
		t.Fatalf("partial result lost: %+v %v", res, err)
	}
	for _, want := range []string{"ConflictDiff:my pool:" + copy, "ResolveConflicts:my pool:copy"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("missing call %q in %v", want, f.calls)
		}
	}
}

func TestConflictDiffWithoutPathIsUsage(t *testing.T) {
	c := startServer(t, &fakeService{})
	var out model.ConflictDiffView
	err := c.call(context.Background(), http.MethodGet, poolPath("p", "/conflicts/diff"), nil, &out)
	if model.KindOf(err) != model.KindUsage {
		t.Fatalf("err = %v (%s)", err, model.KindOf(err))
	}
}

func TestResolveErrorKindSurvives(t *testing.T) {
	c := startServer(t, &fakeService{err: model.Errorf(model.KindNotFound, `not a member of pool "p"`)})
	_, err := c.ResolveConflicts(context.Background(), "p", model.ResolveRequest{Keep: "current"})
	if model.KindOf(err) != model.KindNotFound {
		t.Fatalf("err = %v", err)
	}
}

// postRaw sends body as is to the daemon and returns the status and the
// decoded error.
func postRaw(t *testing.T, c *Client, path string, body io.Reader) (int, model.Error) {
	t.Helper()
	resp, err := c.hc.Post("http://blackup"+path, "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var e model.Error
	_ = json.NewDecoder(resp.Body).Decode(&e)
	return resp.StatusCode, e
}

// CR-j: a body over 1 MiB is answered 413 with a clear message, not
// "unexpected EOF".
func TestResolveBodyTooLarge(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	head := `{"keep":"copy","items":[{"path":"`
	tail := `"}]}`
	body := head + strings.Repeat("a", 1<<20+1-len(head)-len(tail)) + tail
	if len(body) != 1<<20+1 {
		t.Fatalf("body %d", len(body))
	}
	code, e := postRaw(t, c, poolPath("p", "/conflicts/resolve"), strings.NewReader(body))
	if code != http.StatusRequestEntityTooLarge || !strings.Contains(e.Message, "request too large") || e.Kind != model.KindUsage {
		t.Fatalf("status %d err %+v", code, e)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls %v", f.calls)
	}
	// exactly 1 MiB still goes through
	body = head + strings.Repeat("a", 1<<20-len(head)-len(tail)) + tail
	if code, e := postRaw(t, c, poolPath("p", "/conflicts/resolve"), strings.NewReader(body)); code != http.StatusOK {
		t.Fatalf("1 MiB: status %d err %+v", code, e)
	}
}

func TestResolveBodyMalformedOrUnknownField(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	for _, body := range []string{`{"keep":"copy","items":[`, `not json`, `{"keep":"copy","items":[],"evil":1}`, `{"keep":"copy","items":[{"path":"a","x":2}]}`} {
		code, e := postRaw(t, c, poolPath("p", "/conflicts/resolve"), strings.NewReader(body))
		if code != http.StatusBadRequest || e.Kind != model.KindUsage || !strings.HasPrefix(e.Message, "invalid request") {
			t.Errorf("%s: status %d err %+v", body, code, e)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls %v", f.calls)
	}
}

// The diff path travels as a query parameter; %, + and & must survive.
func TestConflictDiffPathEscaping(t *testing.T) {
	f := &fakeService{}
	c := startServer(t, f)
	copy := "a%20b+c&d=e?f.sync-conflict-20261010-120000-ABCDEFG.txt"
	d, err := c.ConflictDiff(context.Background(), "p", copy)
	if err != nil || d.Item.Path != copy || !slices.Contains(f.calls, "ConflictDiff:p:"+copy) {
		t.Fatalf("diff %+v err %v calls %q", d, err, f.calls)
	}
}

// oldConflicts answers like an API-level-2 daemon: names, no items.
type oldConflicts struct{ fakeService }

func (o *oldConflicts) Conflicts(context.Context, string) (model.ConflictsView, error) {
	return model.ConflictsView{Files: []string{"x.sync-conflict-1"}}, nil
}

// The CLI tells an old daemon by its missing item list: after the client's
// JSON decode an empty list stays non-nil, a missing one is nil.
func TestConflictsItemsNilVersusEmpty(t *testing.T) {
	ctx := context.Background()
	v, err := startServer(t, &fakeService{}).Conflicts(ctx, "p")
	if err != nil || v.Items == nil || len(v.Items) != 0 || len(v.Files) != 1 {
		t.Fatalf("current daemon: %#v %v", v, err)
	}
	v, err = startServer(t, &oldConflicts{}).Conflicts(ctx, "p")
	if err != nil || v.Items != nil || len(v.Files) != 1 {
		t.Fatalf("old daemon: %#v %v", v, err)
	}
	var missing model.ConflictsView
	if err := json.Unmarshal([]byte(`{"files":["x.sync-conflict-1"]}`), &missing); err != nil || missing.Items != nil {
		t.Fatalf("missing key: %#v %v", missing, err)
	}
}

// An older daemon does not have the endpoint: its router answers in plain text.
func TestUnknownEndpointNamesOldDaemon(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.NewServeMux()}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	_, err = NewClient(sock).GitSettings(context.Background())
	if err == nil || !strings.Contains(err.Error(), "older than this program") {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateSoftware(t *testing.T) {
	c := startServer(t, &fakeService{})
	for software, want := range map[bool]string{false: "BLK1-X", true: "BLK1-S"} {
		if res, err := c.CreatePool(context.Background(), "p", "/p", software); err != nil || res.Code != want {
			t.Fatalf("software %v: %+v %v", software, res, err)
		}
	}
}
