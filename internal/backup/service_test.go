package backup

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/borg/borgfake"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestStatusViewStates(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	vs, _ := e.m.BackupStatus(ctx, "projects")
	if vs[0].State != model.BackupPending || vs[0].LastSuccess != nil {
		t.Fatalf("before first backup: %+v", vs[0])
	}
	e.m.Tick(ctx)
	vs, _ = e.m.BackupStatus(ctx, "projects")
	if v := vs[0]; v.State != model.BackupOK || v.LastSuccess == nil || !v.OnChange || v.Next != nil || v.Archives != 1 || v.LastFiles != 2 {
		t.Fatalf("%+v", v)
	}
	e.clock.Advance(time.Second)
	e.pools.set(0, func(p *model.BackupPool) { p.LastChange = e.clock.Now() })
	vs, _ = e.m.BackupStatus(ctx, "projects")
	if v := vs[0]; v.State != model.BackupPending || v.Next == nil || !v.Next.Equal(e.clock.Now().Add(time.Minute)) {
		t.Fatalf("%+v", v)
	}
	// times in the view are UTC, also with a local clock (final review
	// minor 6)
	e.clock.mu.Lock()
	e.clock.t = e.clock.t.In(time.FixedZone("CEST", 2*3600))
	e.clock.mu.Unlock()
	e.clock.Advance(2 * time.Minute)
	vs, _ = e.m.BackupStatus(ctx, "projects")
	if v := vs[0]; v.Next == nil || v.Next.Location() != time.UTC {
		t.Fatalf("%+v", v)
	}
}

func TestStatusViewFailingConfigSuspiciousRunning(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	show := func() model.BackupStatusView {
		t.Helper()
		vs, err := e.m.BackupStatus(ctx, "")
		if err != nil || len(vs) != 1 {
			t.Fatalf("%+v %v", vs, err)
		}
		return vs[0]
	}
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "Connection closed"})
	e.m.Tick(ctx)
	if v := show(); v.State != model.BackupFailing || v.FailingSince == nil || v.Next == nil || v.LastError == "" {
		t.Fatalf("%+v", v)
	}
	st := e.status(t)
	st.State = StateConfigError
	e.m.status.Save(st)
	if v := show(); v.State != model.BackupConfigError {
		t.Fatalf("%+v", v)
	}
	st.State, st.Suspicious = StateSuspicious, "pool folder is empty"
	e.m.status.Save(st)
	if v := show(); v.State != model.BackupSuspicious || v.Suspicious == "" {
		t.Fatalf("%+v", v)
	}

	release := e.fake.Hold()
	defer release()
	e.clock.Advance(time.Hour)
	done := make(chan struct{})
	go func() { defer close(done); e.m.Tick(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	// RUNNING shows as soon as the run holds the borg slot; the run marker
	// reaches the status file a moment later (security review I8).
	for show().State != model.BackupRunning || !e.status(t).InRun {
		if time.Now().After(deadline) {
			t.Fatal("never RUNNING")
		}
		time.Sleep(time.Millisecond)
	}
	if st := e.status(t); !st.InRun || st.State != StateSuspicious {
		t.Fatalf("run marker must not change the state: %+v", st)
	}
	release()
	<-done
	if v := show(); v.State != model.BackupOK {
		t.Fatalf("%+v", v)
	}
}

func TestStatusListsOnlyPoolsWithBackupUnlessNamed(t *testing.T) {
	e := newMgrEnv(t)
	e.pools.pools = append(e.pools.pools, model.BackupPool{ID: "wxyz7777wxyz7777", Name: "other", Member: true})
	e.setup(t)
	vs, err := e.m.BackupStatus(context.Background(), "")
	if err != nil || len(vs) != 1 || vs[0].Pool != "projects" {
		t.Fatalf("%+v %v", vs, err)
	}
	vs, err = e.m.BackupStatus(context.Background(), "other")
	if err != nil || len(vs) != 1 || vs[0].State != model.BackupDisabled || vs[0].Enabled {
		t.Fatalf("%+v %v", vs, err)
	}
	e2 := newMgrEnv(t)
	if vs, err := e2.m.BackupStatus(context.Background(), ""); err != nil || vs == nil || len(vs) != 0 {
		t.Fatalf("empty list must be [], got %#v %v", vs, err)
	}
}

func TestSetValidatesAndClearsConfigError(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	zero, neg, d := 0, -1, 30
	v, err := e.m.BackupSet(ctx, model.BackupSetRequest{Pool: "projects", Patch: model.BackupSettingsPatch{QuietS: &zero, KeepDaily: &d}})
	if err != nil || v.Effective.QuietS != 0 || v.Effective.KeepDaily != 30 || v.Effective.KeepWeekly != 4 || *v.Overrides.QuietS != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := e.m.BackupSet(ctx, model.BackupSetRequest{Patch: model.BackupSettingsPatch{QuietS: &neg}}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
	st := e.status(t)
	st.State, st.LastError = StateConfigError, "bad"
	e.m.status.Save(st)
	if _, err := e.m.BackupSet(ctx, model.BackupSetRequest{Patch: model.BackupSettingsPatch{KeepMonthly: &d}}); err != nil {
		t.Fatal(err)
	}
	if e.status(t).State != StateNew {
		t.Fatal("a config change must clear CONFIG ERROR")
	}
	v, _ = e.m.BackupSet(ctx, model.BackupSetRequest{Pool: "projects", Reset: true})
	if v.Overrides.QuietS != nil || v.Effective.QuietS != 60 || v.Effective.KeepMonthly != 30 {
		t.Fatalf("%+v", v)
	}
}

func TestSetRejectsWhatMakesAPoolInvalidAndSaves(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	zero := 0
	// The pool keeps only daily archives; dropping that default would leave
	// it without any keep rule.
	if _, err := e.m.BackupSet(ctx, model.BackupSetRequest{Pool: "projects", Patch: model.BackupSettingsPatch{KeepWithinS: &zero, KeepWeekly: &zero, KeepMonthly: &zero}}); err != nil {
		t.Fatal(err)
	}
	_, err := e.m.BackupSet(ctx, model.BackupSetRequest{Patch: model.BackupSettingsPatch{KeepDaily: &zero}})
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "projects") {
		t.Fatal(err)
	}
	if _, err := e.m.BackupSet(ctx, model.BackupSetRequest{Pool: "nope"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(e.deps.Files.Config())
	if err != nil || cfg.Defaults.KeepDaily != 7 || *cfg.Pools[pid].Overrides.KeepWeekly != 0 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestEnvLinesNeverContainThePassphrase(t *testing.T) {
	e := newMgrEnv(t)
	e.deps.SSHPath = "/opt/ssh" // as in the daemon: set even for local targets
	e.m = e.newManager(t)
	ctx := context.Background()
	res, _ := e.m.BackupInit(ctx, model.BackupInitRequest{Target: e.target})
	e.m.BackupEnable(ctx, "projects")
	v, err := e.m.BackupEnv(ctx, "projects")
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(v.Lines, "\n")
	for _, want := range []string{"export BORG_REPO='" + e.target + "/" + pid + "'", "export BORG_PASSCOMMAND='cat '\"'\"'" + res.PassphraseFile,
		"export BORG_BASE_DIR="} {
		if !strings.Contains(all, want) {
			t.Errorf("lacks %q in\n%s", want, all)
		}
	}
	if strings.Contains(all, res.Passphrase) {
		t.Fatal("passphrase leaked")
	}
	// Only what a user needs in the shell: no TZ/LANG (they would change
	// the user's shell), no ssh settings for a local target.
	if got := envKeys(v.Lines); !slices.Equal(got, []string{"BORG_REPO", "BORG_BASE_DIR", "BORG_PASSCOMMAND"}) {
		t.Fatalf("%v", got)
	}
}

func envKeys(lines []string) []string {
	var keys []string
	for _, l := range lines {
		k, _, _ := strings.Cut(strings.TrimPrefix(l, "export "), "=")
		keys = append(keys, k)
	}
	return keys
}

func TestEnvLinesForSSHTarget(t *testing.T) {
	e := newMgrEnv(t)
	key := filepath.Join(t.TempDir(), "id")
	cfg := Config{Target: "ssh://u@h.example.org:23/./blackup", SSHKey: key, RemotePath: DefaultRemotePath, Defaults: DefaultSettings,
		Pools: map[string]PoolConfig{pid: {Enabled: true}}}
	if err := cfg.Save(e.deps.Files.Config()); err != nil {
		t.Fatal(err)
	}
	e.deps.SSHPath = "/opt/ssh"
	m := e.newManager(t)
	v, err := m.BackupEnv(context.Background(), "projects")
	if err != nil {
		t.Fatal(err)
	}
	if got := envKeys(v.Lines); !slices.Equal(got, []string{"BORG_REPO", "BORG_BASE_DIR", "BORG_PASSCOMMAND", "BORG_RSH", "BORG_REMOTE_PATH"}) {
		t.Fatalf("%v", got)
	}
	all := strings.Join(v.Lines, "\n")
	for _, want := range []string{"export BORG_REPO='ssh://u@h.example.org:23/./blackup/" + pid + "'", "/opt/ssh -i", key, "export BORG_REMOTE_PATH='borg-1.4'"} {
		if !strings.Contains(all, want) {
			t.Errorf("lacks %q in\n%s", want, all)
		}
	}
}

func TestExecForRemotePathOnlyForSSH(t *testing.T) {
	e := newMgrEnv(t)
	if x := e.m.execFor(Config{Target: "ssh://u@h.example.org:23/./blackup", RemotePath: "borg-1.4"}); x.RemotePath != "borg-1.4" {
		t.Fatal(x.RemotePath)
	}
	if x := e.m.execFor(Config{Target: "/srv/b", RemotePath: "borg-1.4"}); x.RemotePath != "" {
		t.Fatal(x.RemotePath)
	}
}

// Without Deps.NewBorg the manager runs the real program; the remote path
// (spike P17) must only reach borg for ssh:// targets.
func TestDefaultBorgRemotePathOnlyForSSH(t *testing.T) {
	for target, want := range map[string]string{"ssh://u@h.example.org:23/./blackup": DefaultRemotePath, "/srv/b": ""} {
		files := Files{Dir: t.TempDir()}
		if err := (Config{Target: target, RemotePath: DefaultRemotePath, Defaults: DefaultSettings}).Save(files.Config()); err != nil {
			t.Fatal(err)
		}
		m, err := NewManager(Deps{Files: files, Pools: &fakePools{}, BorgBin: "/opt/borg", SSHPath: "/opt/ssh", Log: quietLog()})
		if err != nil {
			t.Fatal(err)
		}
		x, ok := m.bg.(*borg.Exec)
		if !ok || x.RemotePath != want || x.Bin != "/opt/borg" || x.SSH != "/opt/ssh" || x.PassFile != files.Passphrase() || x.BaseDir != files.BorgBase() {
			t.Fatalf("%s: %+v", target, m.bg)
		}
		hasRemote := false
		for _, kv := range x.Env(false) {
			hasRemote = hasRemote || strings.HasPrefix(kv, "BORG_REMOTE_PATH=")
		}
		if hasRemote != (want != "") {
			t.Fatalf("%s: BORG_REMOTE_PATH in env = %v", target, hasRemote)
		}
	}
}

func TestReindexRebuildsIndex(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	e.m.Tick(ctx)
	e.m.index.Drop(pid)
	v, err := e.m.BackupReindex(ctx, "projects")
	if err != nil || v.Archives != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	as, _ := e.m.IndexedArchives(pid)
	if len(as) != 1 {
		t.Fatalf("%+v", as)
	}
}

func TestReindexReplacesCorruptFilesAndClearsStale(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	e.m.Tick(ctx)
	name := e.status(t).LastArchive
	p := filepath.Join(e.m.d.Files.IndexDir(), pid, fileName(name))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// Damage the gzip checksum: head and trailer stay readable, so Archives
	// still lists the file and only a full read notices.
	gz := strings.LastIndex(string(b), "\n"+trailerPrefix)
	b[gz-8] ^= 0xff
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.IndexedItems(pid, name); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("setup: %v", err)
	}
	if as, _ := e.m.IndexedArchives(pid); len(as) != 1 {
		t.Fatalf("setup: %+v", as)
	}
	// A removed archive must leave the index too.
	if err := e.m.index.Write(pid, borg.Archive{Name: "projects-gone", Time: e.clock.Now()}, nil); err != nil {
		t.Fatal(err)
	}
	st := e.status(t)
	st.IndexStale = true
	e.m.status.Save(st)

	if _, err := e.m.BackupReindex(ctx, pid[:4]); err != nil {
		t.Fatal(err)
	}
	items, err := e.m.IndexedItems(pid, name)
	if err != nil || len(items) != 2 {
		t.Fatalf("%+v %v", items, err)
	}
	as, _ := e.m.IndexedArchives(pid)
	if len(as) != 1 || as[0].Name != name {
		t.Fatalf("%+v", as)
	}
	if st := e.status(t); st.IndexStale || st.Archives != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestReindexFailureKeepsStale(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	e.m.Tick(ctx)
	st := e.status(t)
	st.IndexStale = true
	e.m.status.Save(st)
	e.fake.FailNext("archives", &borg.Error{Op: "list", RC: 2, Msg: "Connection closed"})
	if _, err := e.m.BackupReindex(ctx, "projects"); err == nil {
		t.Fatal("want error")
	}
	if !e.status(t).IndexStale {
		t.Fatal("a failed reindex must keep the stale mark")
	}
}

func TestResolveExactIDWinsOverName(t *testing.T) {
	pools := []model.BackupPool{{ID: "abcd1111abcd1111", Name: "abcd2222abcd2222"}, {ID: "abcd2222abcd2222", Name: "docs"}}
	if p, err := resolveIn(pools, "abcd2222abcd2222"); err != nil || p.Name != "docs" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestResolveAmbiguousAndUnknown(t *testing.T) {
	e := newMgrEnv(t)
	e.pools.pools = append(e.pools.pools, model.BackupPool{ID: "abcd7777abcd7777", Name: "other", Member: true})
	if _, err := e.m.BackupStatus(context.Background(), "abcd"); model.KindOf(err) != model.KindUsage {
		t.Fatalf("ambiguous: %v", err)
	}
	if _, err := e.m.BackupStatus(context.Background(), "zz"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := e.m.BackupStatus(context.Background(), "abc"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("prefix shorter than 4: %v", err)
	}
	if vs, err := e.m.BackupStatus(context.Background(), "abcd7"); err != nil || vs[0].Pool != "other" {
		t.Fatalf("%+v %v", vs, err)
	}
}

func TestLogListsRunsNewestFirst(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	e.m.Tick(ctx)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "Connection closed"})
	e.clock.Advance(time.Hour)
	e.pools.set(0, func(p *model.BackupPool) { p.LastChange = e.clock.Now().Add(-2 * time.Minute) })
	e.m.Tick(ctx)
	vs, err := e.m.BackupLog(ctx, "projects", model.BackupLogQuery{})
	if err != nil || len(vs) != 2 || vs[0].Result != ResultFailed || vs[1].Result != ResultOK || vs[1].Files != 2 || vs[1].Archive == "" {
		t.Fatalf("%+v %v", vs, err)
	}
	vs, _ = e.m.BackupLog(ctx, "projects", model.BackupLogQuery{FailedOnly: true})
	if len(vs) != 1 {
		t.Fatalf("%+v", vs)
	}
	e2 := newMgrEnv(t)
	if vs, err := e2.m.BackupLog(ctx, "projects", model.BackupLogQuery{}); err != nil || vs == nil || len(vs) != 0 {
		t.Fatalf("empty log must be [], got %#v %v", vs, err)
	}
}

// paddedExport is borg's export-tar: Python's tarfile pads the stream after
// the end marker to a full 10240-byte record, in a separate write.
type paddedExport struct {
	*borgfake.Fake
	tail int
}

func (p paddedExport) ExportTar(ctx context.Context, r, name string, paths []string, w io.Writer) error {
	if err := p.Fake.ExportTar(ctx, r, name, paths, w); err != nil {
		return err
	}
	_, err := w.Write(make([]byte, p.tail))
	return err
}

// endlessExport writes until its context ends, like a huge archive.
type endlessExport struct {
	*borgfake.Fake
	written *atomic.Int64
}

func (x endlessExport) ExportTar(ctx context.Context, _, _ string, _ []string, w io.Writer) error {
	buf := make([]byte, 32<<10)
	for x.written.Load() < 1<<30 {
		if ctx.Err() != nil {
			return borg.ErrInterrupted
		}
		if _, err := w.Write(buf); err != nil {
			return err
		}
		x.written.Add(int64(len(buf)))
	}
	return nil
}

// readUntilEnd is how a restore consumes Export: it stops at the tar end
// marker and closes its end of the pipe (Task 67).
func readUntilEnd(pr *io.PipeReader) error {
	tr := tar.NewReader(pr)
	var err error
	for {
		if _, err = tr.Next(); err != nil {
			break
		}
		io.Copy(io.Discard, tr)
	}
	pr.CloseWithError(errors.New("restore ended"))
	if err == io.EOF {
		return nil
	}
	return err
}

func TestExportToleratesAReaderThatStopsAtTheEndMarker(t *testing.T) {
	e := newMgrEnv(t)
	e.deps.NewBorg = func(Config) borg.Borg { return paddedExport{Fake: e.fake, tail: 9216} }
	e.m = e.newManager(t)
	e.setup(t)
	ctx := context.Background()
	e.m.Tick(ctx)
	name := e.status(t).LastArchive
	pr, pw := io.Pipe()
	exported := make(chan error, 1)
	go func() {
		err := e.m.Export(ctx, pid, name, nil, pw)
		pw.CloseWithError(err)
		exported <- err
	}()
	if err := readUntilEnd(pr); err != nil {
		t.Fatal(err)
	}
	if err := <-exported; err != nil {
		t.Fatalf("export failed although the reader got everything: %v", err)
	}
	if err := e.m.Export(ctx, "zzzz2222zzzz2222", name, nil, io.Discard); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func TestExportStopsWhenTheReaderGoesAwayMidStream(t *testing.T) {
	e := newMgrEnv(t)
	var written atomic.Int64
	e.deps.NewBorg = func(Config) borg.Borg { return endlessExport{Fake: e.fake, written: &written} }
	e.m = e.newManager(t)
	e.setup(t)
	pr, pw := io.Pipe()
	exported := make(chan error, 1)
	go func() { exported <- e.m.Export(context.Background(), pid, "x", nil, pw) }()
	pr.Read(make([]byte, 1))
	pr.CloseWithError(errors.New("client went away"))
	select {
	case err := <-exported:
		if err == nil || !strings.Contains(err.Error(), "client went away") {
			t.Fatalf("want the reader's error, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("export hangs after the reader left")
	}
	if n := written.Load(); n > 4<<20 {
		t.Fatalf("export went on for %d bytes after the reader left", n)
	}
}

// Enable, reindex and Export wait for the borg slot only as long as their
// context allows, and say what they waited for.
func TestBorgSlotWaitHonoursContextAndNamesTheJob(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	release := e.fake.Hold()
	ticked := make(chan struct{})
	go func() {
		defer close(ticked)
		e.m.Tick(context.Background())
	}()
	// On every path (also t.Fatal): let the run end before the test's
	// directories go.
	t.Cleanup(func() {
		release()
		<-ticked
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if j, ok := e.m.Busy(); ok {
			if j.Op != "backup" || j.Pool != "projects" || j.PoolID != pid || !j.Since.Equal(e.clock.Now()) {
				t.Fatalf("%+v", j)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never took the slot")
		}
		time.Sleep(time.Millisecond)
	}
	// the job's age as a duration, no clock time in any zone (G13 review)
	running := "(running for less than a minute)"
	wait := func(name string, call func(ctx context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		err := call(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "waiting for the backup of pool projects "+running) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// an export gives up its remote-serve place while it waits for the
	// slot (re-review minor 1)
	var released atomic.Bool
	wait("export", func(ctx context.Context) error {
		return e.m.Export(model.WithRelease(ctx, func() { released.Store(true) }), pid, "x", nil, io.Discard)
	})
	if !released.Load() {
		t.Error("export kept its place while waiting for the borg slot")
	}
	e.clock.Advance(90*time.Minute + 20*time.Second)
	running = "(running for 1 h 30 min)"
	wait("reindex", func(ctx context.Context) error { _, err := e.m.BackupReindex(ctx, "projects"); return err })
	wait("enable", func(ctx context.Context) error { _, err := e.m.BackupEnable(ctx, "projects"); return err })
	release()
	<-ticked
	if _, ok := e.m.Busy(); ok {
		t.Fatal("slot not released")
	}
	if _, err := e.m.BackupReindex(context.Background(), "projects"); err != nil {
		t.Fatal(err)
	}
}

// A broken backup.json must not stop the daemon (sync matters more): the
// manager starts without backups, every call says what is wrong, and an
// alarm is raised.
func TestBrokenConfigFileDegrades(t *testing.T) {
	e := newMgrEnv(t)
	if err := e.deps.Files.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.deps.Files.Config(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(e.deps)
	if err != nil {
		t.Fatalf("NewManager must not fail on a broken backup.json: %v", err)
	}
	ctx := context.Background()
	check := func(name string, err error) {
		t.Helper()
		if err == nil || model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "backup.json is invalid") ||
			!strings.Contains(err.Error(), "fix or move it") {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err = m.BackupInit(ctx, model.BackupInitRequest{Target: e.target})
	check("init", err)
	_, err = m.BackupEnable(ctx, "projects")
	check("enable", err)
	check("disable", m.BackupDisable(ctx, "projects"))
	z := 0
	_, err = m.BackupSet(ctx, model.BackupSetRequest{Patch: model.BackupSettingsPatch{QuietS: &z}})
	check("set", err)
	_, err = m.BackupStatus(ctx, "")
	check("status", err)
	_, err = m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"})
	check("run", err)
	_, err = m.BackupLog(ctx, "projects", model.BackupLogQuery{})
	check("log", err)
	_, err = m.BackupEnv(ctx, "projects")
	check("env", err)
	_, err = m.BackupReindex(ctx, "projects")
	check("reindex", err)
	if b, _ := os.ReadFile(e.deps.Files.Config()); string(b) != "{broken" {
		t.Fatalf("backup.json was changed: %q", b)
	}
	m.Tick(ctx)
	if k := e.alarms.keys(); len(k) != 1 || k[0] != "backup:config-file" {
		t.Fatalf("alarms %v", k)
	}
	if c := e.alarms.active["backup:config-file"]; c.Severity != model.SeverityAlarm || c.Code != model.AlarmBackupConfig || !strings.Contains(c.Text, "fix or move it") {
		t.Fatalf("%+v", c)
	}
	if len(e.fake.Calls()) != 0 {
		t.Fatalf("borg ran: %v", e.fake.Calls())
	}
}
