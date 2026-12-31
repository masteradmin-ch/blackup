package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/version"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

const (
	lap   = "LAPAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA"
	evil  = "EVILAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA"
	other = "OTHERAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA"
)

type hub struct {
	acked  []string
	export []string // paths of the last export (nil: whole archive)
	// block, if set, holds ServeVersions after it signalled entered
	block, entered chan struct{}
	// waitSlot, if set, holds ServeExport after it released its place
	waitSlot chan struct{}
	data     []byte // the catalogue ServeCatalogue answers with
}

const known = "0123456789abcdef"

func (h *hub) ServeCatalogue(_ context.Context, pool, revision string) (model.CatalogueAnswer, error) {
	if h.block != nil {
		h.entered <- struct{}{}
		<-h.block
	}
	a := model.CatalogueAnswer{Revision: known, Unchanged: revision == known, Kept: []model.KeptVersion{{ID: "hub:a~20261001-100000", Path: "a"}}}
	if !a.Unchanged {
		a.Data = h.data
	}
	return a, nil
}

func (h *hub) ServeVersions(_ context.Context, pool, rel string) (model.VersionsView, error) {
	if h.block != nil {
		h.entered <- struct{}{}
		<-h.block
	}
	return model.VersionsView{PoolID: pool, Path: rel, Kind: model.KindFile, Files: []model.FileVersion{{ID: "hub:a~x.txt", Source: model.SourceHub}}}, nil
}
func (h *hub) ServeExport(ctx context.Context, pool, version string, paths []string, w io.Writer) error {
	if h.waitSlot != nil { // like an export waiting for the borg slot
		model.Release(ctx)
		h.entered <- struct{}{}
		<-h.waitSlot
		_, err := io.WriteString(w, "TAR")
		return err
	}
	h.export = paths
	_, err := io.WriteString(w, "TAR:"+version+":"+strings.Join(paths, ","))
	return err
}

// alarms of the hub: visible to lap are 0001 (its pool), 0003 (the hub's
// state disk), 0007 (lap not seen) and 0009 (hub-wide config).
func (h *hub) alarms() []model.AlarmView {
	return []model.AlarmView{
		{ID: "aaaa0001", Key: "backup:abcd2345abcd2345:failing", PoolID: "abcd2345abcd2345", Title: "mine"},
		{ID: "aaaa0002", Key: "backup:zzzz2345zzzz2345:failing", PoolID: "zzzz2345zzzz2345", Title: "foreign"},
		{ID: "aaaa0003", Key: "disk:/state", Title: "Low disk space at /srv/secret-pool", Text: "less than 10% free on the filesystem of /srv/secret-pool"},
		{ID: "aaaa0004", Key: "disk:/", Title: "the hub's own hub", OnHub: true},
		{ID: "aaaa0006", Key: "stale:" + other, Title: "secret-device not seen"},
		{ID: "aaaa0007", Key: "stale:" + lap, Title: "lap not seen"},
		{ID: "aaaa0008", Key: "disk:/srv", Title: "Low disk space at /srv/foreign-pool"},
		{ID: "aaaa0009", Key: "backup:config-file", Title: "backup settings broken"},
	}
}

func newServer(h *hub) *Server {
	return &Server{Versions: h, Notify: h, Members: members{}, HubKeys: []string{"backup:config-file", "notify:config-file", "notify:alarm-log", "disk:/state"}}
}
func (h *hub) NotifyStatus(context.Context) (model.NotifyStatusView, error) {
	return model.NotifyStatusView{Channels: []model.ChannelView{{Name: "mail", Target: "secret@host"}}, ConfigError: "secret config",
		Stale: []model.StaleView{{Device: other, Name: "secret-device"}}, Alarms: h.alarms()}, nil
}
func (h *hub) NotifyHistory(context.Context, time.Time) ([]model.AlarmView, error) {
	return append(h.alarms(), model.AlarmView{ID: "aaaa0005", PoolID: "zzzz2345zzzz2345", Title: "foreign resolved"}), nil
}
func (h *hub) NotifyAck(_ context.Context, r model.NotifyAckRequest) (model.NotifyAckResult, error) {
	if !r.Local {
		panic("the server must ack only locally (security review Info I1)")
	}
	h.acked = append(h.acked, r.ID)
	return model.NotifyAckResult{Acked: 1}, nil
}

type members struct{}

func (members) IsMember(pool, dev string) bool { return pool == "abcd2345abcd2345" && dev == lap }
func (members) PoolsOf(dev string) []string {
	if dev == lap {
		return []string{"abcd2345abcd2345"}
	}
	return []string{}
}

func TestServerChecksMembershipAndFiltersAlarms(t *testing.T) {
	h := &hub{}
	s := newServer(h)
	ctx := context.Background()
	var out bytes.Buffer
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "export", Pool: "abcd2345abcd2345", Version: "backup:a", Paths: []string{"x"}}, &out); err != nil || out.String() != "TAR:backup:a:x" {
		t.Fatalf("%q %v", out.String(), err)
	}
	for _, req := range []model.RemoteRequest{{Op: "versions", Pool: "abcd2345abcd2345", Path: "a"}, {Op: "catalogue", Pool: "abcd2345abcd2345"}, {Op: "export", Pool: "abcd2345abcd2345", Version: "backup:a", Paths: []string{"x"}}} {
		out.Reset()
		err := s.Serve(ctx, evil, req, &out)
		if err == nil || !strings.Contains(err.Error(), "not a member") || model.KindOf(err) != model.KindUsage || out.Len() != 0 {
			t.Fatal(err)
		}
	}
	out.Reset()
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "versions", Pool: "abcd2345abcd2345", Path: "a"}, &out); err != nil || !strings.Contains(out.String(), "hub:a~x.txt") {
		t.Fatalf("%s %v", out.String(), err)
	}
	out.Reset()
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "alarms"}, &out); err != nil {
		t.Fatal(err)
	}
	var st model.NotifyStatusView
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range st.Alarms {
		ids = append(ids, a.ID)
	}
	if strings.Join(ids, ",") != "aaaa0001,aaaa0003,aaaa0007,aaaa0009" || st.Alarms[1].Title != "Low disk space on the hub" || len(st.Channels) != 0 || len(st.Stale) != 0 || st.ConfigError != "" ||
		strings.Contains(out.String(), "foreign") || strings.Contains(out.String(), "secret") || strings.Contains(out.String(), "own hub") {
		t.Fatalf("%s", out.String())
	}
	for _, hidden := range []string{"aaaa0006", "aaaa0008"} { // another device's hint, another pool's disk
		if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "ack", AlarmID: hidden}, &out); model.KindOf(err) != model.KindNotFound {
			t.Fatal(hidden, err)
		}
	}
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "ack", AlarmID: "aaaa0002"}, &out); err == nil {
		t.Fatal("acked a foreign alarm")
	}
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "ack", AlarmID: "aaaa0004"}, &out); err == nil {
		t.Fatal("acked an alarm of the hub's own hub")
	}
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "ack", AlarmID: "aaaa0003"}, io.Discard); err != nil || h.acked[0] != "aaaa0003" {
		t.Fatal(err, h.acked)
	}
}

func TestServerHistoryAckAllAndPrefix(t *testing.T) {
	h := &hub{}
	s := newServer(h)
	ctx := context.Background()
	var out bytes.Buffer
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "alarm-history"}, &out); err != nil {
		t.Fatal(err)
	}
	var as []model.AlarmView
	if err := json.Unmarshal(out.Bytes(), &as); err != nil || len(as) != 4 || strings.Contains(out.String(), "foreign") || strings.Contains(out.String(), "secret") {
		t.Fatalf("%s %v", out.String(), err)
	}
	out.Reset()
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "ack", AlarmID: "aaaa"}, &out); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal("prefix of two visible alarms", err)
	}
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "ack", All: true}, &out); err != nil {
		t.Fatal(err)
	}
	var r model.NotifyAckResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Acked != 4 || !r.OnHub || strings.Join(h.acked, ",") != "aaaa0001,aaaa0003,aaaa0007,aaaa0009" {
		t.Fatalf("%+v %v", r, h.acked)
	}
}

// A device that is in none of the hub's pools sees no alarms at all.
func TestServerRefusesAlarmsToStrangers(t *testing.T) {
	h := &hub{}
	s := newServer(h)
	for _, req := range []model.RemoteRequest{{Op: "alarms"}, {Op: "alarm-history"}, {Op: "ack", AlarmID: "aaaa0003"}, {Op: "ack", All: true}} {
		var out bytes.Buffer
		if err := s.Serve(context.Background(), evil, req, &out); err == nil || out.Len() != 0 {
			t.Fatalf("%s: %v %q", req.Op, err, out.String())
		}
	}
	if len(h.acked) != 0 {
		t.Fatal(h.acked)
	}
}

// Serve checks the device and the request again (they reach it through the
// daemon's API, not only through Decode).
func TestServerValidates(t *testing.T) {
	h := &hub{}
	s := newServer(h)
	ctx := context.Background()
	for name, c := range map[string]struct {
		dev string
		req model.RemoteRequest
	}{
		"bad device":   {"LAP", model.RemoteRequest{Op: "alarms"}},
		"empty device": {"", model.RemoteRequest{Op: "alarms"}},
		"bad revision": {lap, model.RemoteRequest{Op: "catalogue", Pool: "abcd2345abcd2345", Revision: "../../x"}},
		"bad op":       {lap, model.RemoteRequest{Op: "shell"}},
		"dotdot":       {lap, model.RemoteRequest{Op: "export", Pool: "abcd2345abcd2345", Version: "backup:a", Paths: []string{"../x"}}},
	} {
		if err := s.Serve(ctx, c.dev, c.req, io.Discard); err == nil || model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// F12: the pool root is the whole archive.
func TestServerExportRootIsWholeArchive(t *testing.T) {
	h := &hub{export: []string{"x"}}
	s := newServer(h)
	if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "export", Pool: "abcd2345abcd2345", Version: "backup:a", Paths: []string{""}}, io.Discard); err != nil || h.export != nil {
		t.Fatal(err, h.export)
	}
}

func TestServerWithoutNotifications(t *testing.T) {
	h := &hub{}
	s := &Server{Versions: h, Members: members{}}
	if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "alarms"}, io.Discard); err == nil {
		t.Fatal("no notify service")
	}
}

// Listing and exporting parse a whole archive index or stream data: only a
// few run at once, the rest are told at once to try again (security review
// L2). Alarms are cheap and never limited.
func TestServerLimitsConcurrentListingsAndExports(t *testing.T) {
	h := &hub{block: make(chan struct{}), entered: make(chan struct{}, 2)}
	s := newServer(h)
	s.MaxBusy = 2
	ctx := context.Background()
	req := model.RemoteRequest{Op: "versions", Pool: "abcd2345abcd2345", Path: "a"}
	cat := model.RemoteRequest{Op: "catalogue", Pool: "abcd2345abcd2345"}
	errs := make(chan error, 2)
	for _, r := range []model.RemoteRequest{req, cat} {
		go func() { errs <- s.Serve(ctx, lap, r, io.Discard) }()
		<-h.entered
	}
	for _, r := range []model.RemoteRequest{req, cat, {Op: "export", Pool: "abcd2345abcd2345", Version: "backup:a", Paths: []string{"x"}}} {
		err := s.Serve(ctx, lap, r, io.Discard)
		if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("%s: %v", r.Op, err)
		}
	}
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "alarms"}, io.Discard); err != nil {
		t.Fatalf("alarms are not limited: %v", err)
	}
	close(h.block)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	h.block = nil
	if err := s.Serve(ctx, lap, req, io.Discard); err != nil {
		t.Fatalf("free again: %v", err)
	}
}

// An export that waits for the borg slot gives its place back, so waiting
// restores never lock clients out of listings (re-review minor 1).
func TestServerExportWaitingForTheSlotHoldsNoPlace(t *testing.T) {
	h := &hub{waitSlot: make(chan struct{}), entered: make(chan struct{}, 2)}
	s := newServer(h)
	s.MaxBusy = 1
	ctx := context.Background()
	exp := model.RemoteRequest{Op: "export", Pool: "abcd2345abcd2345", Version: "backup:a", Paths: []string{"x"}}
	errs := make(chan error, 2)
	var once sync.Once
	free := func() { once.Do(func() { close(h.waitSlot) }) }
	t.Cleanup(free)
	for range 2 {
		go func() { errs <- s.Serve(ctx, lap, exp, io.Discard) }()
		select {
		case <-h.entered:
		case err := <-errs:
			t.Fatalf("export refused while another waits for the slot: %v", err)
		}
	}
	if err := s.Serve(ctx, lap, model.RemoteRequest{Op: "versions", Pool: "abcd2345abcd2345", Path: "a"}, io.Discard); err != nil {
		t.Fatalf("listing refused while exports wait for the slot: %v", err)
	}
	free()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestServerCatalogue(t *testing.T) {
	h := &hub{data: []byte("packed")}
	s := newServer(h)
	ask := func(revision string) (a model.CatalogueAnswer) {
		t.Helper()
		var out bytes.Buffer
		if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "catalogue", Pool: "abcd2345abcd2345", Revision: revision}, &out); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out.Bytes(), &a); err != nil {
			t.Fatalf("%s %v", out.String(), err)
		}
		return a
	}
	if a := ask(""); a.Unchanged || string(a.Data) != "packed" || a.Revision != known || len(a.Kept) != 1 {
		t.Fatalf("%+v", a)
	}
	if a := ask(known); !a.Unchanged || a.Data != nil || len(a.Kept) != 1 {
		t.Fatalf("%+v", a)
	}
	// a pool lap is not in
	var out bytes.Buffer
	err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "catalogue", Pool: "zzzz2345zzzz2345"}, &out)
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "not a member") || out.Len() != 0 {
		t.Fatal(err)
	}
}

// What counts is the answer as sent: base64 makes the data a third larger.
func TestServerRefusesATooLargeCatalogue(t *testing.T) {
	const mib = 1 << 20
	h := &hub{data: make([]byte, versions.MaxHubAnswer/4*3-mib)}
	s := newServer(h)
	req := model.RemoteRequest{Op: "catalogue", Pool: "abcd2345abcd2345"}
	var out bytes.Buffer
	if err := s.Serve(context.Background(), lap, req, &out); err != nil || out.Len() > versions.MaxHubAnswer {
		t.Fatal(out.Len(), err)
	}
	h.data = make([]byte, versions.MaxHubAnswer/4*3)
	out.Reset()
	err := s.Serve(context.Background(), lap, req, &out)
	if model.CodeOf(err) != model.CodeTooLarge || model.KindOf(err) != model.KindUsage || out.Len() != 0 {
		t.Fatal(out.Len(), err)
	}
}

type hubBackup struct {
	infoFor []string
	set     []string // "by:pool:keep_daily"
	devices []string
	deny    bool
}

func (b *hubBackup) ServeBackupInfo(_ context.Context, ids []string) (model.HubBackupView, error) {
	b.infoFor = ids
	v := model.HubBackupView{Pools: []model.HubBackupPool{}}
	for _, id := range ids {
		v.Pools = append(v.Pools, model.HubBackupPool{PoolID: id, Pool: "p-" + id})
	}
	return v, nil
}
func (b *hubBackup) ServeBackupSet(_ context.Context, device, by string, req model.HubBackupSetRequest) error {
	b.devices = append(b.devices, device)
	if b.deny {
		return model.ErrorWithCode(model.KindUsage, model.CodeRemoteSettingsDenied, "the backup settings can only be changed on the hub")
	}
	b.set = append(b.set, fmt.Sprintf("%s:%s:%d", by, req.PoolID, *req.Patch.KeepDaily))
	return nil
}

func TestServerInfo(t *testing.T) {
	s := newServer(&hub{})
	var out bytes.Buffer
	if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "info"}, &out); err != nil {
		t.Fatal(err)
	}
	var v model.HubInfoView
	if json.Unmarshal(out.Bytes(), &v) != nil || v.Version != version.Version || v.Version == "" {
		t.Fatalf("%s", out.String())
	}
	// a device of no pool learns nothing
	out.Reset()
	if err := s.Serve(context.Background(), evil, model.RemoteRequest{Op: "info"}, &out); model.KindOf(err) != model.KindUsage || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
}

func TestServerBackupInfoOnlyOwnPools(t *testing.T) {
	b := &hubBackup{}
	s := newServer(&hub{})
	s.Backup = b
	var out bytes.Buffer
	if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "backup-info"}, &out); err != nil {
		t.Fatal(err)
	}
	var v model.HubBackupView
	if json.Unmarshal(out.Bytes(), &v) != nil || len(v.Pools) != 1 || v.Pools[0].PoolID != "abcd2345abcd2345" || !slices.Equal(b.infoFor, []string{"abcd2345abcd2345"}) {
		t.Fatalf("%s %v", out.String(), b.infoFor)
	}
	// a device of no pool learns nothing
	if err := s.Serve(context.Background(), evil, model.RemoteRequest{Op: "backup-info"}, &out); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
	// without a backup manager: not available
	s.Backup = nil
	if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "backup-info"}, &out); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func TestServerBackupSetMembersOnlyAndNamesTheDevice(t *testing.T) {
	b := &hubBackup{}
	s := newServer(&hub{})
	s.Backup = b
	s.DeviceName = func(d string) string {
		if d == lap {
			return "laptop"
		}
		return ""
	}
	nine := 9
	req := model.RemoteRequest{Op: "backup-set", Pool: "abcd2345abcd2345", Patch: &model.BackupSettingsPatch{KeepDaily: &nine}}
	var out bytes.Buffer
	if err := s.Serve(context.Background(), lap, req, &out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.set, []string{"laptop (LAPAAAA):abcd2345abcd2345:9"}) || !slices.Equal(b.devices, []string{lap}) {
		t.Fatalf("%v %v", b.set, b.devices)
	}
	var v model.HubBackupView
	if json.Unmarshal(out.Bytes(), &v) != nil || len(v.Pools) != 1 {
		t.Fatalf("the answer is the view after the change: %s", out.String())
	}
	// a pool lap is not in
	foreign := req
	foreign.Pool = "zzzz2345zzzz2345"
	if err := s.Serve(context.Background(), lap, foreign, &out); model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "not a member") {
		t.Fatal(err)
	}
	// a device of no pool cannot change anything
	if err := s.Serve(context.Background(), evil, req, &out); model.KindOf(err) != model.KindUsage || len(b.set) != 1 {
		t.Fatal(err, b.set)
	}
	// unnamed devices are shown by their short ID
	s.DeviceName = nil
	b.set = nil
	if err := s.Serve(context.Background(), lap, req, &out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.set, []string{"LAPAAAA:abcd2345abcd2345:9"}) {
		t.Fatalf("%v", b.set)
	}
	// the hub's refusal keeps its code
	b.deny = true
	if err := s.Serve(context.Background(), lap, req, &out); model.CodeOf(err) != model.CodeRemoteSettingsDenied {
		t.Fatal(err)
	}
}

// Security review M6: a name from the ledger is any member's choice; it
// reaches the hub's notice and backup log only as one short printable line.
func TestServerWhoSanitizesTheName(t *testing.T) {
	s := newServer(&hub{})
	name := "evil\nFAKE: all backups deleted\x1b[31m\u202e" + strings.Repeat("é", 100)
	s.DeviceName = func(string) string { return name }
	got := s.who(lap)
	for _, r := range got {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			t.Fatalf("control character %U in %q", r, got)
		}
	}
	if !strings.HasSuffix(got, " (LAPAAAA)") || utf8.RuneCountInString(strings.TrimSuffix(got, " (LAPAAAA)")) > 64 {
		t.Fatalf("%q", got)
	}
	if !strings.HasPrefix(got, "evil?FAKE") {
		t.Fatalf("%q", got)
	}
	s.DeviceName = func(string) string { return "\n\t" }
	if got := s.who(lap); got != "LAPAAAA" { // only blanks: the short ID alone
		t.Fatalf("%q", got)
	}
}

// pausedHub has the hub's own pause alarm and another key of that kind.
type pausedHub struct{ *hub }

func (p pausedHub) NotifyStatus(context.Context) (model.NotifyStatusView, error) {
	return model.NotifyStatusView{Alarms: []model.AlarmView{
		{ID: "aaaa0010", Key: "pause:device", Title: "Syncing on vps has been paused for over 24 hours", Text: "Resume it in blackup or with 'blackup resume'.",
			Code: model.AlarmPausedLong, Args: map[string]string{"device": "vps"}},
		{ID: "aaaa0011", Key: "pause:other", Title: "not listed"},
		{ID: "aaaa0012", Key: "pause:syncthing", Title: "Syncing on vps has not started again after a pause", Text: "See 'blackup status'.",
			Code: model.AlarmPauseStuck, Args: map[string]string{"device": "vps"}},
	}}, nil
}

// A paused hub concerns every client, who must not read "resume" as its own.
func TestServerShowsThePausedHub(t *testing.T) {
	s := newServer(&hub{})
	s.Notify, s.HubKeys = pausedHub{&hub{}}, append(s.HubKeys, "pause:device", "pause:syncthing")
	var out bytes.Buffer
	if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "alarms"}, &out); err != nil {
		t.Fatal(err)
	}
	var st model.NotifyStatusView
	if err := json.Unmarshal(out.Bytes(), &st); err != nil || len(st.Alarms) != 2 {
		t.Fatalf("%s %v", out.String(), err)
	}
	if a := st.Alarms[1]; a.ID != "aaaa0012" || a.Title != "Syncing on vps has not started again after a pause" || !strings.Contains(a.Text, "on the hub") {
		t.Fatalf("%+v", a)
	}
	if a := st.Alarms[0]; a.ID != "aaaa0010" || a.Title != "Syncing on vps has been paused for over 24 hours" || a.Text != "Resume it on the hub with 'blackup resume'." {
		t.Fatalf("%+v", a)
	}
	// the window goes by the code and on_hub, and has the same words: alarm.….textHub in gui/src/lib/i18n
	if a, b := st.Alarms[0], st.Alarms[1]; a.Code != model.AlarmPausedLong || b.Code != model.AlarmPauseStuck || a.Args["device"] != "vps" ||
		b.Text != "Syncthing does not run on the hub, so nothing is synced through it. See 'blackup status' on the hub." {
		t.Fatalf("%+v %+v", a, b)
	}
}

// ignoredHub has a hint about files that were moved aside on the hub.
type ignoredHub struct{ *hub }

func (h ignoredHub) NotifyStatus(context.Context) (model.NotifyStatusView, error) {
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var v model.NotifyStatusView
	for i, pool := range []string{"abcd2345abcd2345", "zzzz2345zzzz2345"} {
		set := model.AsideSet{PoolID: pool, Pool: "p", Folder: "/srv/p/.stversions/.blackup-ignored/20261231-120000", Paths: []string{"House"}, At: at, Until: at.Add(7 * 24 * time.Hour)}
		for key, c := range notify.IgnoredConditions([]model.AsideSet{set}, at) {
			v.Alarms = append(v.Alarms, model.AlarmView{ID: fmt.Sprintf("aaaa002%d", i), Key: key, PoolID: c.PoolID, Severity: c.Severity, Title: c.Title, Text: c.Text, Code: c.Code, Args: c.Args})
		}
	}
	return v, nil
}

// Members of the pool see the hub's hint, with its code; "here" would be
// read as their own device.
func TestServerShowsFilesKeptOnTheHub(t *testing.T) {
	s := newServer(&hub{})
	s.Notify = ignoredHub{&hub{}}
	var out bytes.Buffer
	if err := s.Serve(context.Background(), lap, model.RemoteRequest{Op: "alarms"}, &out); err != nil {
		t.Fatal(err)
	}
	var st model.NotifyStatusView
	if err := json.Unmarshal(out.Bytes(), &st); err != nil || len(st.Alarms) != 1 {
		t.Fatalf("%s %v", out.String(), err)
	}
	if a := st.Alarms[0]; a.Code != model.AlarmIgnoredKept || a.Args["path"] != "House" || strings.Contains(a.Text, "here") || !strings.Contains(a.Text, "They are kept on the hub until 2027-01-0") {
		t.Fatalf("%+v", a)
	}
}
