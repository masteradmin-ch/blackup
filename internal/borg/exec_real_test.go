package borg

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRealBorgRoundTrip(t *testing.T) {
	bin, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	if v, _ := exec.Command(bin, "--version").Output(); !strings.HasPrefix(string(v), "borg 1.4.") {
		t.Skipf("needs borg 1.4.x, found %q (see docs/backup.md)", strings.TrimSpace(string(v)))
	}
	base := t.TempDir()
	pass := filepath.Join(base, "pass")
	must(t, os.WriteFile(pass, []byte("pw\n"), 0o600))
	x := &Exec{Bin: bin, PassFile: pass, BaseDir: filepath.Join(base, "borgbase"), KillDelay: 10 * time.Second}
	data := filepath.Join(base, "data")
	for p, c := range map[string]string{
		"a.txt": "hello", "-dash.txt": "d", "sub/b.txt": "world", "ä ö 'x'.txt": "q", "sh:x": "s", "x": "not sh:x",
		".stfolder/marker": "", ".stversions/a~20261009-120000.txt": "old",
		".stignore": "(?d).DS_Store\n", ".syncthing.a.tmp": "t", "sub/~syncthing~b.tmp": "t", "sub/.stversions/keep": "k",
	} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(data, p)), 0o755))
		must(t, os.WriteFile(filepath.Join(data, p), []byte(c), 0o644))
	}
	must(t, os.Symlink("a.txt", filepath.Join(data, "link")))
	ctx := context.Background()
	repo := filepath.Join(base, "repo", "p1")
	if err := x.Init(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if err := x.Init(ctx, repo); !IsConfigProblem(err) || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second init: %v", err)
	}
	name := ArchiveName("p", time.Now())
	res, err := x.Create(ctx, repo, name, data)
	if err != nil || res.Files != 7 {
		t.Fatalf("%+v %v (a.txt, -dash.txt, sub/b.txt, ä ö 'x'.txt, sh:x, x, sub/.stversions/keep)", res, err)
	}
	as, err := x.Archives(ctx, repo)
	if err != nil || len(as) != 1 || as[0].Name != name || time.Since(as[0].Time) > time.Minute {
		t.Fatalf("%+v %v", as, err)
	}
	items, err := x.Items(ctx, repo, name)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, it := range items {
		paths = append(paths, it.Path)
		if it.Path == "link" && (it.Type != "l" || it.Target != "a.txt") {
			t.Errorf("symlink item %+v", it)
		}
		if it.Path == "a.txt" && (it.Type != "-" || it.Size != 5 || it.Mtime.IsZero()) {
			t.Errorf("file item %+v", it)
		}
	}
	slices.Sort(paths)
	if want := []string{"-dash.txt", "a.txt", "link", "sh:x", "sub", "sub/.stversions", "sub/.stversions/keep", "sub/b.txt", "x", "ä ö 'x'.txt"}; !slices.Equal(paths, want) {
		t.Fatalf("paths %q\nwant  %q", paths, want)
	}
	var buf bytes.Buffer
	if err := x.ExportTar(ctx, repo, name, []string{"sub", "ä ö 'x'.txt", "nope", "-dash.txt", "--rsh=nope", "sh:x"}, &buf); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&buf)
	var got []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.TrimSuffix(h.Name, "/"))
	}
	slices.Sort(got)
	// "sh:x" is the file of that name, not the shell pattern "x" (M1)
	if want := []string{"-dash.txt", "sh:x", "sub", "sub/.stversions", "sub/.stversions/keep", "sub/b.txt", "ä ö 'x'.txt"}; !slices.Equal(got, want) {
		t.Fatalf("tar %q", got)
	}
	if info, err := x.RepoInfo(ctx, repo); err != nil || info.DedupBytes <= 0 {
		t.Fatalf("%+v %v", info, err)
	}
	if key, err := x.KeyExportPaper(ctx, repo); err != nil || !strings.Contains(key, "BORG PAPER KEY v1") {
		t.Fatalf("%q %v", key, err)
	}
	time.Sleep(1100 * time.Millisecond)
	name2 := ArchiveName("p", time.Now())
	if _, err := x.Create(ctx, repo, name2, data); err != nil {
		t.Fatal(err)
	}
	pr, err := x.Prune(ctx, repo, Retention{Daily: 1})
	if err != nil || len(pr.Pruned) != 1 || pr.Pruned[0] != name {
		t.Fatalf("%+v %v", pr, err)
	}
	if err := x.Compact(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if err := x.BreakLock(ctx, repo); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(pass, []byte("wrong\n"), 0o600))
	if _, err := x.Archives(ctx, repo); !IsConfigProblem(err) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if err := x.Probe(ctx, filepath.Join(base, "target")); err != nil {
		t.Fatalf("probe local: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestRealBorgCrashIsSummarized is G11 with real borg: an unreadable repo
// config makes borg die on a Python exception.
func TestRealBorgCrashIsSummarized(t *testing.T) {
	bin, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	if v, _ := exec.Command(bin, "--version").Output(); !strings.HasPrefix(string(v), "borg 1.4.") {
		t.Skipf("needs borg 1.4.x, found %q (see docs/backup.md)", strings.TrimSpace(string(v)))
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	base := t.TempDir()
	pass := filepath.Join(base, "pass")
	must(t, os.WriteFile(pass, []byte("pw\n"), 0o600))
	x := &Exec{Bin: bin, PassFile: pass, BaseDir: filepath.Join(base, "borgbase"), KillDelay: 10 * time.Second}
	ctx := context.Background()
	repo := filepath.Join(base, "repo")
	if err := x.Init(ctx, repo); err != nil {
		t.Fatal(err)
	}
	must(t, os.Chmod(filepath.Join(repo, "config"), 0))
	t.Cleanup(func() { os.Chmod(filepath.Join(repo, "config"), 0o600) })
	_, err = x.Create(ctx, repo, ArchiveName("p", time.Now()), base)
	var be *Error
	if !errors.As(err, &be) || be.Msg != "Permission denied: '"+filepath.Join(repo, "config")+"'" {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(be.Output, "Traceback (most recent call last):") || strings.Contains(be.Error(), "\n") {
		t.Fatalf("error %q, output:\n%s", be.Error(), be.Output)
	}
}
