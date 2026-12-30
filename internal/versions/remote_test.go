package versions

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// clientEnv is a client without its own backup whose hub answers through
// a fake HubCall.
func clientEnv(t *testing.T, hubUp bool) (*Service, string, *[]model.RemoteRequest) {
	t.Helper()
	pool := newPool(t)
	write(t, pool, "a.txt", "now", time.Date(2026, 10, 9, 11, 0, 0, 0, time.UTC))
	var calls []model.RemoteRequest
	s := NewService(Deps{Pools: pools{pool}, RestoreDir: t.TempDir(), Self: "LAP", DeviceName: "lap",
		RemoteDir: filepath.Join(t.TempDir(), "remote"), KeyFile: filepath.Join(t.TempDir(), "key"),
		KeyGen: func(_ context.Context, key, comment string) error {
			os.WriteFile(key, []byte("PRIVATE"), 0o600)
			return os.WriteFile(key+".pub", []byte("ssh-ed25519 AAAAtest "+comment+"\n"), 0o644)
		}})
	s.hub = func(_ context.Context, req model.RemoteRequest, w io.Writer) error {
		calls = append(calls, req)
		if !hubUp {
			return fmt.Errorf("%w: ssh: connect to host docker: timed out", model.ErrHubUnreachable)
		}
		switch req.Op {
		case "versions":
			if req.Path == "sub" || req.Path == "" {
				return json.NewEncoder(w).Encode(model.VersionsView{Kind: model.KindDir, Files: []model.FileVersion{}, Points: []model.FolderPoint{
					{ID: "backup:p-2", Source: model.SourceBackup, Time: time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC), Files: 2},
					{ID: "backup:p-1", Source: model.SourceBackup, Time: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Files: 1}}})
			}
			return json.NewEncoder(w).Encode(model.VersionsView{Kind: model.KindFile, Files: []model.FileVersion{
				{ID: "hub:a~20261008-100000.txt", Source: model.SourceHub, Mtime: time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC), Size: 3},
				{ID: "backup:p-1", Source: model.SourceBackup, Mtime: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Size: 2, Archives: 4}}})
		case "export":
			tw := tar.NewWriter(w)
			name := req.Paths[0]
			if name == "" || name == "sub" {
				tw.WriteHeader(&tar.Header{Name: "sub/", Typeflag: tar.TypeDir, Mode: 0o755})
				name = "sub/x"
			}
			tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 3, Mode: 0o644})
			tw.Write([]byte("old"))
			return tw.Close()
		}
		return errors.New("unexpected op")
	}
	return s, pool, &calls
}

func mustSet(t *testing.T, s *Service, target string) {
	t.Helper()
	if _, err := s.RemoteSet(context.Background(), target); err != nil {
		t.Fatal(err)
	}
}

func TestClientVersionsMergeHub(t *testing.T) {
	s, _, calls := clientEnv(t, true)
	v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || len(v.Files) != 1 || len(*calls) != 0 {
		t.Fatalf("without remote set the hub is not asked: %+v %v", v, err)
	}
	if _, err := s.RemoteSet(context.Background(), "docker"); err != nil {
		t.Fatal(err)
	}
	v, err = s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || len(v.Files) != 3 || v.Files[1].ID != "hub:a~20261008-100000.txt" || v.Files[2].ID != "backup:p-1" {
		t.Fatalf("%+v %v", v, err)
	}
	if last := (*calls)[len(*calls)-1]; last.Op != "versions" || last.Pool != pid || last.Path != "a.txt" {
		t.Fatalf("%+v", last)
	}
	for _, n := range v.Notes {
		if strings.Contains(n, "only the versions") {
			t.Fatal("hub note must go when the hub answered")
		}
	}
}

func TestClientVersionsOfAFolderMergeHubPoints(t *testing.T) {
	s, pool, _ := clientEnv(t, true)
	write(t, pool, "sub/x", "x", time.Date(2026, 10, 9, 11, 0, 0, 0, time.UTC))
	mustSet(t, s, "docker")
	v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "sub"})
	if err != nil || v.Kind != model.KindDir || len(v.Points) != 3 || v.Points[0].ID != model.SourceCurrent || v.Points[1].ID != "backup:p-2" || len(v.Files) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestClientVersionsHubDown(t *testing.T) {
	s, _, _ := clientEnv(t, false)
	mustSet(t, s, "docker")
	v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || len(v.Files) != 1 || !strings.Contains(strings.Join(v.Notes, "|"), "hub not reachable") {
		t.Fatalf("%+v %v", v, err)
	}
}

// An answer of the hub itself (a refusal) is shown as it is.
func TestClientVersionsHubRefuses(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	mustSet(t, s, "docker")
	s.hub = func(context.Context, model.RemoteRequest, io.Writer) error {
		return errors.New("hub: this device is not a member of that pool")
	}
	v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || strings.Join(v.Notes, "|") != "hub: this device is not a member of that pool" {
		t.Fatalf("%q %v", v.Notes, err)
	}
	s.hub = func(_ context.Context, _ model.RemoteRequest, w io.Writer) error {
		_, err := io.WriteString(w, "TAR…")
		return err
	}
	if v, err = s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"}); err != nil || !strings.Contains(strings.Join(v.Notes, "|"), "nonsense") {
		t.Fatalf("%q %v", v.Notes, err)
	}
}

func TestClientRestoreFromHub(t *testing.T) {
	s, pool, calls := clientEnv(t, true)
	mustSet(t, s, "docker")
	at := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	to := filepath.Join(t.TempDir(), "r")
	sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at, To: to})
	if err != nil || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	last := (*calls)[len(*calls)-1]
	if last.Op != "export" || last.Pool != pid || last.Version != "hub:a~20261008-100000.txt" || last.Paths[0] != "a.txt" {
		t.Fatalf("%+v", last)
	}
	if read(t, filepath.Join(to, "a.txt")) != "old" || read(t, filepath.Join(pool, "a.txt")) != "now" {
		t.Fatal("content")
	}
}

// --version backup:… without an own backup asks the hub directly (no list).
func TestClientRestoreBackupVersionFromHub(t *testing.T) {
	s, _, calls := clientEnv(t, true)
	mustSet(t, s, "docker")
	to := filepath.Join(t.TempDir(), "r")
	sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:p-2026-10-01T00:00:00Z", To: to})
	if err != nil || sum.Files != 1 || len(*calls) != 1 || (*calls)[0].Op != "export" || (*calls)[0].Version != "backup:p-2026-10-01T00:00:00Z" {
		t.Fatalf("%+v %v %+v", sum, err, *calls)
	}
	if !strings.Contains(sum.Source, "hub") {
		t.Fatalf("source %q", sum.Source)
	}
	// the default target is named after the archive's time
	sum, err = s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:p-2026-10-01T00:00:00Z"})
	want := "projects-" + time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Local().Format("2006-01-02T15-04-05")
	if err != nil || filepath.Base(sum.Target) != want {
		t.Fatalf("%+v %v", sum, err)
	}
	// hub: versions too, and a version of another file is refused here
	if _, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "hub:b~20261008-100000.txt"}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
	to = filepath.Join(t.TempDir(), "r")
	if sum, err = s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "hub:a~20261008-100000.txt", To: to}); err != nil || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
}

// F12 over the hub: the pool root is sent as [""]; --at on a folder takes a
// hub archive point.
func TestClientRestoreRootAndFolderFromHub(t *testing.T) {
	s, _, calls := clientEnv(t, true)
	mustSet(t, s, "docker")
	to := filepath.Join(t.TempDir(), "r")
	sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:p-1", To: to})
	last := (*calls)[len(*calls)-1]
	if err != nil || sum.Files != 1 || len(last.Paths) != 1 || last.Paths[0] != "" || read(t, filepath.Join(to, "sub/x")) != "old" {
		t.Fatalf("%+v %v %+v", sum, err, last)
	}
	at := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	to = filepath.Join(t.TempDir(), "r")
	sum, err = s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, At: &at, To: to})
	last = (*calls)[len(*calls)-1]
	if err != nil || sum.Files != 1 || last.Version != "backup:p-1" || last.Paths[0] != "sub" {
		t.Fatalf("%+v %v %+v", sum, err, last)
	}
}

// The hub's tar goes through Extract: nothing escapes the target.
func TestClientRestoreDistrustsTheHub(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	mustSet(t, s, "docker")
	s.hub = func(_ context.Context, _ model.RemoteRequest, w io.Writer) error {
		tw := tar.NewWriter(w)
		tw.WriteHeader(&tar.Header{Name: "../evil", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644})
		tw.Write([]byte("x"))
		return tw.Close()
	}
	base := t.TempDir()
	to := filepath.Join(base, "r")
	sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:p-1", To: to})
	if err != nil || sum.Files != 0 || len(sum.Skipped) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if _, err := os.Stat(filepath.Join(base, "evil")); err == nil {
		t.Fatal("escaped")
	}
	// a stream the hub breaks off is an error, with the hub's reason
	s.hub = func(_ context.Context, _ model.RemoteRequest, w io.Writer) error {
		tw := tar.NewWriter(w)
		tw.WriteHeader(&tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Size: 10, Mode: 0o644})
		tw.Write([]byte("abc"))
		return errors.New("hub: borg failed")
	}
	_, err = s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:p-1", To: filepath.Join(base, "r2")})
	if err == nil || !strings.Contains(err.Error(), "borg failed") {
		t.Fatal(err)
	}
}

func TestClientWithoutHubRefusesHubVersions(t *testing.T) {
	s, _, calls := clientEnv(t, true)
	for _, v := range []string{"hub:a~20261008-100000.txt", "backup:p-1"} {
		_, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: v})
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "backup remote set") {
			t.Fatalf("%s: %v", v, err)
		}
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}

func TestRemoteSetShowClear(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	ctx := context.Background()
	if v, err := s.RemoteShow(ctx); err != nil || v.Configured {
		t.Fatal("not configured yet", err)
	}
	for _, bad := range []string{"-oProxyCommand=evil", "", "a b", "host;rm", "a\nb", strings.Repeat("a", 300)} {
		if _, err := s.RemoteSet(ctx, bad); model.KindOf(err) != model.KindUsage {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	v, err := s.RemoteSet(ctx, "user@hub")
	if err != nil || !v.Configured || v.Target != "user@hub" || v.Device != "LAP" || !strings.HasPrefix(v.PublicKey, "ssh-ed25519 AAAAtest blackup-restore@lap") ||
		v.AuthorizedKeysLine != `command="blackup remote-serve --device LAP",restrict `+v.PublicKey {
		t.Fatalf("%+v %v", v, err)
	}
	fi, _ := os.Stat(s.d.RemoteDir)
	cf, _ := os.Stat(filepath.Join(s.d.RemoteDir, "remote.json"))
	if fi == nil || fi.Mode().Perm() != 0o700 || cf == nil || cf.Mode().Perm() != 0o600 {
		t.Fatalf("modes %v %v", fi, cf)
	}
	if err := s.RemoteClear(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := s.RemoteShow(ctx); err != nil || v.Configured || v.PublicKey == "" {
		t.Fatalf("clear keeps the key: %+v", v)
	}
	if err := s.RemoteClear(ctx); err != nil {
		t.Fatal("clearing twice", err)
	}
}

func TestRemoteSetKeepsAnExistingKey(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	gens := 0
	gen := s.d.KeyGen
	s.d.KeyGen = func(ctx context.Context, key, comment string) error { gens++; return gen(ctx, key, comment) }
	mustSet(t, s, "a")
	mustSet(t, s, "b")
	if v, err := s.RemoteShow(context.Background()); err != nil || gens != 1 || v.Target != "b" {
		t.Fatal(gens, v)
	}
	s.d.KeyGen = func(context.Context, string, string) error { return errors.New("no ssh-keygen") }
	os.Remove(s.d.KeyFile)
	if _, err := s.RemoteSet(context.Background(), "c"); err == nil {
		t.Fatal("key generation failure ignored")
	}
}

// The key comment carries the device name, made safe for authorized_keys
// and the hub scripts.
func TestRemoteSetKeyCommentIsSafe(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	var got string
	s.d.DeviceName = `Alex's "laptop" $x`
	s.d.KeyGen = func(_ context.Context, _, comment string) error { got = comment; return nil }
	mustSet(t, s, "hub")
	if got != "blackup-restore@Alex_s__laptop___x" {
		t.Fatalf("%q", got)
	}
}

// A hand-edited remote.json with an option as target is ignored.
func TestRemoteTargetFromFileIsChecked(t *testing.T) {
	s, _, calls := clientEnv(t, true)
	if err := os.MkdirAll(s.d.RemoteDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.d.RemoteDir, "remote.json"), []byte(`{"target":"-oProxyCommand=evil"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, err := s.RemoteShow(context.Background()); err != nil || v.Configured {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}

func TestHubCallUsesDial(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	if err := s.HubCall(context.Background(), model.RemoteRequest{Op: "alarms"}, io.Discard); !errors.Is(err, ErrNoHub) {
		t.Fatal(err)
	}
	var target, key string
	s.d.Dial = func(t, k string) func(context.Context, model.RemoteRequest, io.Writer) error {
		target, key = t, k
		return func(_ context.Context, _ model.RemoteRequest, w io.Writer) error {
			_, err := io.WriteString(w, "ok")
			return err
		}
	}
	mustSet(t, s, "hub")
	var out bytes.Buffer
	if err := s.HubCall(context.Background(), model.RemoteRequest{Op: "alarms"}, &out); err != nil || out.String() != "ok" || target != "hub" || key != s.d.KeyFile {
		t.Fatal(err, out.String(), target, key)
	}
}

func TestRemoteServeNeedsTheServer(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	if err := s.RemoteServe(context.Background(), "LAP", model.RemoteRequest{Op: "alarms"}, io.Discard); err == nil {
		t.Fatal("served without a server")
	}
	var dev string
	s.SetServe(func(_ context.Context, d string, _ model.RemoteRequest, _ io.Writer) error { dev = d; return nil })
	if err := s.RemoteServe(context.Background(), "LAP", model.RemoteRequest{Op: "alarms"}, io.Discard); err != nil || dev != "LAP" {
		t.Fatal(err, dev)
	}
}

func TestServeVersionsRenamesLocalToHub(t *testing.T) {
	e := newEnv(t)
	v, err := e.s.ServeVersions(context.Background(), pid, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range v.Files {
		if f.Source == model.SourceCurrent || f.Source == model.SourceLocal {
			t.Fatalf("%+v", f)
		}
	}
	if v.Files[0].ID != "hub:a~20261009-100000.txt" || v.Files[0].Source != model.SourceHub || v.Files[1].ID != "backup:a2" {
		t.Fatalf("%+v", v.Files)
	}
	v, err = e.s.ServeVersions(context.Background(), pid, "sub")
	if err != nil || v.Kind != model.KindDir || len(v.Points) != 2 || v.Points[0].ID != "backup:a2" {
		t.Fatalf("the current point stays on the hub: %+v %v", v, err)
	}
	for _, n := range v.Notes {
		if strings.Contains(n, "only the versions") {
			t.Fatal(n)
		}
	}
}

// The hub serves a pool by its exact ID only: no names, no prefixes.
func TestServeByExactPoolID(t *testing.T) {
	e := newEnv(t)
	other := t.TempDir()
	write(t, other, "a.txt", "other", e.clock)
	s := NewService(Deps{Pools: twoPools{e.pool, other}, Backup: archives{e.fake}, Now: func() time.Time { return e.clock }})
	ctx := context.Background()
	// pool "zzzz2345zzzz2345" is named like the first pool's ID
	v, err := s.ServeVersions(ctx, pid, "a.txt")
	if err != nil || v.PoolID != pid {
		t.Fatalf("%+v %v", v, err)
	}
	for _, ref := range []string{"abcd", "projects", "zzzz"} {
		if _, err := s.ServeVersions(ctx, ref, "a.txt"); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s: %v", ref, err)
		}
		if err := s.ServeExport(ctx, ref, "backup:a1", []string{"a.txt"}, io.Discard); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s: %v", ref, err)
		}
	}
}

type twoPools struct{ dir, other string }

func (p twoPools) BackupPools(context.Context) ([]model.BackupPool, error) {
	return []model.BackupPool{{ID: pid, Name: "projects", Path: p.dir, Member: true}, {ID: "zzzz2345zzzz2345", Name: pid, Path: p.other, Member: true}}, nil
}

func untar(t *testing.T, b []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		c, _ := io.ReadAll(tr)
		out[h.Name] = string(c)
	}
}

func TestServeExport(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var buf bytes.Buffer
	if err := e.s.ServeExport(ctx, pid, "hub:a~20261009-100000.txt", []string{"a.txt"}, &buf); err != nil {
		t.Fatal(err)
	}
	if got := untar(t, buf.Bytes()); len(got) != 1 || got["a.txt"] != "v2b" {
		t.Fatalf("%v", got)
	}
	buf.Reset()
	if err := e.s.ServeExport(ctx, pid, "backup:a1", []string{"sub", "a.txt"}, &buf); err != nil {
		t.Fatal(err)
	}
	if got := untar(t, buf.Bytes()); got["a.txt"] != "v1" || got["sub/x"] != "x1" {
		t.Fatalf("%v", got)
	}
	buf.Reset()
	if err := e.s.ServeExport(ctx, pid, "backup:a2", nil, &buf); err != nil { // F12: whole archive
		t.Fatal(err)
	}
	if got := untar(t, buf.Bytes()); got["sub/y"] != "y2" || got["a.txt"] != "v2" {
		t.Fatalf("%v", got)
	}
	for _, c := range []struct{ version, path string }{
		{"hub:a~20261009-100000.txt", "b.txt"},    // not a version of b.txt
		{"hub:a~20261001-100000.txt", "a.txt"},    // no such version
		{"backup:nope", "a.txt"},                  // no such archive
		{"backup:a1", "sub/y"},                    // not in a1
		{"local:a~20261009-100000.txt", "a.txt"},  // only hub: and backup:
		{"current", "a.txt"},                      // the client has it
		{"hub:../a~20261009-100000.txt", "a.txt"}, // outside .stversions
	} {
		if err := e.s.ServeExport(ctx, pid, c.version, []string{c.path}, io.Discard); err == nil {
			t.Errorf("%s %s served", c.version, c.path)
		}
	}
}

// A hub without its own backup does not pass a request on to a hub of its
// own: it only serves what it keeps.
func TestServeExportNeverAsksAnotherHub(t *testing.T) {
	s, _, calls := clientEnv(t, true)
	mustSet(t, s, "docker")
	if err := s.ServeExport(context.Background(), pid, "backup:p-1", []string{"a.txt"}, io.Discard); model.KindOf(err) != model.KindNotFound || !strings.Contains(err.Error(), "keeps no backup") {
		t.Fatal("served a backup it does not have", err)
	}
	if v, err := s.ServeVersions(context.Background(), pid, "a.txt"); err != nil || len(v.Files) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}

// The real ssh-keygen makes an ed25519 key with the comment, only readable
// by its owner.
func TestDefaultKeyGen(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not installed")
	}
	key := filepath.Join(t.TempDir(), "ssh", "blackup_restore")
	s := NewService(Deps{Pools: pools{newPool(t)}, Self: "LAP", DeviceName: "my lap", RemoteDir: t.TempDir(), KeyFile: key})
	v, err := s.RemoteSet(context.Background(), "hub")
	if err != nil || !strings.HasPrefix(v.PublicKey, "ssh-ed25519 ") || !strings.HasSuffix(v.PublicKey, " blackup-restore@my_lap") {
		t.Fatalf("%+v %v", v, err)
	}
	fi, _ := os.Stat(key)
	di, _ := os.Stat(filepath.Dir(key))
	if fi == nil || fi.Mode().Perm() != 0o600 || di == nil || di.Mode().Perm() != 0o700 {
		t.Fatalf("modes %v %v", fi, di)
	}
}

// I1: with the hub set up but not reachable, --at must not silently pick an
// older version of this device; --version local:… still works offline.
func TestClientRestoreAtFailsWhileTheHubIsDown(t *testing.T) {
	s, pool, _ := clientEnv(t, false)
	mustSet(t, s, "docker")
	write(t, pool, ".stversions/a~20261001-100000.txt", "ancient", time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC))
	write(t, pool, "sub/x", "x", time.Date(2026, 10, 9, 11, 0, 0, 0, time.UTC))
	at := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for _, p := range []string{"a.txt", "sub"} {
		to := filepath.Join(t.TempDir(), "r")
		_, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{p}, At: &at, To: to})
		if err == nil || !strings.Contains(err.Error(), "the hub is not reachable") || !strings.Contains(err.Error(), "--version local:") {
			t.Fatalf("%s: %v", p, err)
		}
		if _, err := os.Stat(to); err == nil {
			t.Fatalf("%s: a target was made", p)
		}
	}
	to := filepath.Join(t.TempDir(), "r")
	sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "local:a~20261001-100000.txt", To: to})
	if err != nil || sum.Files != 1 || read(t, filepath.Join(to, "a.txt")) != "ancient" {
		t.Fatalf("%+v %v", sum, err)
	}
	// a hub that answers with a refusal is not "unreachable", but --at
	// still cannot choose
	s.hub = func(context.Context, model.RemoteRequest, io.Writer) error {
		return errors.New("hub: this device is not a member of that pool")
	}
	if _, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at}); err == nil ||
		!strings.Contains(err.Error(), "not a member") || !strings.Contains(err.Error(), "--version local:") {
		t.Fatal(err)
	}
}

// I3: listing versions on the hub is bounded (120 s); an export stream is not.
func TestHubCallDeadlines(t *testing.T) {
	s, _, _ := clientEnv(t, true)
	mustSet(t, s, "docker")
	hub := s.hub
	deadlines := map[string]time.Duration{}
	s.hub = func(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
		if dl, ok := ctx.Deadline(); ok {
			deadlines[req.Op] = time.Until(dl)
		} else {
			deadlines[req.Op] = -1
		}
		return hub(ctx, req, w)
	}
	at := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	if _, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at, To: filepath.Join(t.TempDir(), "r")}); err != nil {
		t.Fatal(err)
	}
	if d := deadlines["versions"]; d <= 100*time.Second || d > 120*time.Second {
		t.Fatalf("versions deadline %v", d)
	}
	if d := deadlines["export"]; d != -1 {
		t.Fatalf("export deadline %v", d)
	}
}

// A hub that is reached but does not answer within the listing deadline is
// "slow", not "not reachable"; --at refuses with that reason.
func TestClientSlowHub(t *testing.T) {
	old := hubListTimeout
	hubListTimeout = time.Second
	t.Cleanup(func() { hubListTimeout = old })
	s, _, _ := clientEnv(t, true)
	mustSet(t, s, "docker")
	s.hub = func(ctx context.Context, _ model.RemoteRequest, _ io.Writer) error {
		<-ctx.Done()
		return fmt.Errorf("%w: no answer in time (%w)", model.ErrHubUnreachable, ctx.Err())
	}
	v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || strings.Join(v.Notes, "|") != "the hub did not answer within 1 s" || len(v.Files) != 1 {
		t.Fatalf("%q %v", v.Notes, err)
	}
	at := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	_, err = s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at})
	if err == nil || !strings.HasPrefix(err.Error(), "the hub did not answer within 1 s, so hub/backup versions are unknown") || strings.Contains(err.Error(), "not reachable") {
		t.Fatal(err)
	}
}

// C1 through the hub: the hub lists a kept conflict copy of a.txt; the
// client asks it to export the copy's own name and restores it as the copy.
func TestClientRestoreKeptConflictCopyFromHub(t *testing.T) {
	s, _, calls := clientEnv(t, true)
	mustSet(t, s, "docker")
	to := filepath.Join(t.TempDir(), "r")
	const id = "hub:a.sync-conflict-20261008-100000-ABCDEFG~20261009-110000.txt"
	sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: id, To: to})
	if err != nil || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	last := (*calls)[len(*calls)-1]
	if last.Op != "export" || last.Version != id || len(last.Paths) != 1 || last.Paths[0] != "a.sync-conflict-20261008-100000-ABCDEFG.txt" {
		t.Fatalf("%+v", last)
	}
	if read(t, filepath.Join(to, "a.sync-conflict-20261008-100000-ABCDEFG.txt")) != "old" {
		t.Fatal("content")
	}
}

// The hub side: ServeExport of a kept conflict copy, asked by its own name.
func TestServeExportKeptConflictCopy(t *testing.T) {
	pool := t.TempDir()
	write(t, pool, ".stversions/a.sync-conflict-20261008-100000-ABCDEFG~20261009-110000.txt", "copy", time.Date(2026, 10, 9, 11, 0, 0, 0, time.UTC))
	s := NewService(Deps{Pools: pools{pool}, RestoreDir: t.TempDir(), Now: time.Now})
	v, err := s.ServeVersions(context.Background(), pid, "a.txt")
	if err != nil || len(v.Files) != 1 || v.Files[0].ID != "hub:a.sync-conflict-20261008-100000-ABCDEFG~20261009-110000.txt" ||
		v.Files[0].Name != "a.sync-conflict-20261008-100000-ABCDEFG.txt" {
		t.Fatalf("%+v %v", v, err)
	}
	var buf bytes.Buffer
	if err := s.ServeExport(context.Background(), pid, v.Files[0].ID, []string{v.Files[0].Name}, &buf); err != nil {
		t.Fatal(err)
	}
	h, err := tar.NewReader(&buf).Next()
	if err != nil || h.Name != "a.sync-conflict-20261008-100000-ABCDEFG.txt" {
		t.Fatalf("%+v %v", h, err)
	}
}

// A hub that does not answer is no internal error of a restore: who asked can
// tell it from others by its kind and code, as with every other question.
func TestRestoreWithoutHubHasCode(t *testing.T) {
	s, _, _ := clientEnv(t, false)
	mustSet(t, s, "docker")
	for _, req := range []model.RestoreRequest{{}, {InPlace: true}, {Beside: true}} {
		req.Pool, req.Paths, req.Version = "projects", []string{"a.txt"}, "backup:p-1"
		_, err := s.Restore(context.Background(), req)
		if model.CodeOf(err) != model.CodeHubUnreachable || model.KindOf(err) != model.KindConflict || !errors.Is(err, model.ErrHubUnreachable) {
			t.Errorf("%+v: %v (kind %v, code %q)", req, err, model.KindOf(err), model.CodeOf(err))
		}
	}
}
