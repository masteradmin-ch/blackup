package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

var allFiles = []string{fileBin, fileUnit, fileGUI, fileDesktop, fileIcon}

// release writes a fake release whose files name version v.
func release(t *testing.T, v string) string {
	t.Helper()
	dir := t.TempDir()
	sums := ""
	for name, body := range map[string]string{
		fileBin: "#!/bin/sh\necho " + v + "\n", fileGUI: "gui " + v, fileIcon: "png " + v,
		fileUnit:    "# " + v + "\n[Service]\nExecStart=@BINDIR@/blackup daemon\n",
		fileDesktop: "# " + v + "\n[Desktop Entry]\nExec=@EXEC@\nIcon=@ICON@\n",
	} {
		put(t, filepath.Join(dir, name), body, 0o644)
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(body)), name)
	}
	put(t, filepath.Join(dir, fileSums), sums, 0o644)
	return dir
}

func put(t *testing.T, path, body string, mode fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// No other goroutine starts a program meanwhile: it would inherit the open
	// file, and until it is on its way this one cannot run ("text file busy").
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte(body), mode)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// tree is every file below dir with mode and content (link target).
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type() == fs.ModeSocket {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if to, err := os.Readlink(p); err == nil {
			out[rel] = "-> " + to
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		out[rel] = fi.Mode().String() + " " + strings.ReplaceAll(string(b), dir, "$HOME")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, got, want map[string]string) {
	t.Helper()
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("left over: %s", k)
		}
	}
}

func noEnv(string) string { return "" }

func fuse(string) string { return "0" }

// installed is a home with version v1, installed by hand.
func installed(t *testing.T, gui bool) (home string, target Target) {
	t.Helper()
	home = t.TempDir()
	put(t, filepath.Join(home, ".local/bin/blackup"), "v1", 0o755)
	put(t, filepath.Join(home, ".config/systemd/user/blackup.service"), "unit v1", 0o644)
	if gui {
		put(t, filepath.Join(home, ".local/bin/blackup-gui"), "gui v1", 0o755)
		put(t, filepath.Join(home, ".local/share/applications/blackup-gui.desktop"), "entry v1", 0o600) // the icon is missing
	}
	target, err := Locate(filepath.Join(home, ".local/bin/blackup"), Env{Getenv: noEnv, Home: home, StateDir: filepath.Join(home, ".local/state/blackup")})
	if err != nil {
		t.Fatal(err)
	}
	if target.GUI != gui {
		t.Fatalf("%+v", target)
	}
	target.Unit = true
	return home, target
}

func TestLocateRefuses(t *testing.T) {
	home, _ := installed(t, false)
	bin := filepath.Join(home, ".local/bin/blackup")
	env := func(kv ...string) Env {
		return Env{Home: home, StateDir: filepath.Join(home, "state"), Getenv: func(k string) string {
			for i := 0; i < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}}
	}
	other := filepath.Join(home, "src/bin/blackup")
	put(t, other, "v1", 0o755)
	ro := filepath.Join(home, "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(home, "pfx/bin/blackup"), "v1", 0o755)
	for name, tc := range map[string]struct {
		exe  string
		env  Env
		want string
	}{
		"another program":                 {other, env(), "not " + bin},
		"deleted program":                 {bin + " (deleted)", env(), "update it the way it was installed"},
		"instance, no prefix":             {bin, env("BLACKUP_HOME", "/x"), "separate instance"},
		"instance, real one":              {bin, env("BLACKUP_HOME", "/x", "BLACKUP_UPDATE_PREFIX", filepath.Join(home, "pfx")), "not " + filepath.Join(home, "pfx/bin/blackup")},
		"instance, the real installation": {bin, env("BLACKUP_HOME", "/x", "BLACKUP_UPDATE_PREFIX", filepath.Join(home, ".local")), "must not be the real installation"},
		"odd folder":                      {bin, env("XDG_CONFIG_HOME", "/tmp/a b"), "character"},
		"state not writable":              {bin, Env{Home: home, StateDir: filepath.Join(ro, "state"), Getenv: noEnv}, "cannot write to " + ro},
	} {
		if name == "state not writable" && os.Getuid() == 0 {
			continue
		}
		if _, err := Locate(tc.exe, tc.env); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Locate(filepath.Join(home, "pfx/bin/blackup"), env("BLACKUP_HOME", "/x", "BLACKUP_UPDATE_PREFIX", filepath.Join(home, "pfx"))); err != nil {
		t.Errorf("test prefix: %v", err)
	}
	// a link in ~/.local/bin to a build elsewhere is not ours to replace
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, bin); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(other, env()); err == nil {
		t.Error("a link was accepted")
	}
}

func TestSwap(t *testing.T) {
	for _, gui := range []bool{true, false} {
		home, target := installed(t, gui)
		before := tree(t, home)
		s, err := Prepare(target, release(t, "v2"), fuse)
		if err != nil {
			t.Fatal(err)
		}
		if got := tree(t, home); got[".local/bin/blackup"] != before[".local/bin/blackup"] || got[".config/systemd/user/blackup.service"] != before[".config/systemd/user/blackup.service"] {
			t.Fatal("Prepare changed the installation")
		}
		if err := s.Commit(); err != nil {
			t.Fatal(err)
		}
		after := tree(t, home)
		s.Close()
		want := map[string]string{
			".local/bin/blackup":                   "-rwxr-xr-x #!/bin/sh\necho v2\n",
			".config/systemd/user/blackup.service": "-rw-r--r-- # v2\n[Service]\nExecStart=$HOME/.local/bin/blackup daemon\n",
		}
		if gui {
			icon := ".local/share/icons/hicolor/128x128/apps/blackup-gui.png"
			want[".local/bin/blackup-gui"] = "-rwxr-xr-x gui v2"
			want[icon] = "-rw-r--r-- png v2"
			want[".local/share/applications/blackup-gui.desktop"] = "-rw-r--r-- # v2\n[Desktop Entry]\nExec=$HOME/.local/bin/blackup-gui\nIcon=$HOME/" + icon + "\n"
		}
		sameTree(t, tree(t, home), want)
		if after[".local/bin/blackup"] != want[".local/bin/blackup"] {
			t.Error("not in place after Commit")
		}
		// undoing a finished swap needs the copies: do it on a second one
		s, err = Prepare(target, release(t, "v3"), fuse)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := s.Rollback(); err != nil {
			t.Fatal(err)
		}
		s.Close()
		sameTree(t, tree(t, home), want)
	}
}

// Whatever step fails, the old installation comes back completely, and the
// program is there all the time.
func TestSwapFailsAtEveryStep(t *testing.T) {
	const files = 5
	for step := range files + 1 {
		home, target := installed(t, true)
		before := tree(t, home)
		s, err := Prepare(target, release(t, "v2"), fuse)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.files) != files || s.files[files-1].dest != target.Bin() {
			t.Fatal("the program must be replaced last")
		}
		boom := errors.New("boom")
		s.beforeRename = func(i int) error {
			if b, err := os.ReadFile(target.Bin()); err != nil || string(b) != "v1" {
				t.Errorf("step %d: program %q %v", i, b, err)
			}
			if i == step {
				return boom
			}
			return nil
		}
		if err := s.Commit(); (step < files) != errors.Is(err, boom) {
			t.Fatalf("step %d: %v", step, err)
		}
		if err := s.Rollback(); err != nil {
			t.Fatal(err)
		}
		s.Close()
		sameTree(t, tree(t, home), before)
	}
}

func TestPrepareFailsWithoutTraces(t *testing.T) {
	home, target := installed(t, true)
	before := tree(t, home)
	rel := release(t, "v2")
	if err := os.Remove(filepath.Join(rel, fileBin)); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(target, rel, fuse); err == nil {
		t.Fatal("no error")
	}
	sameTree(t, tree(t, home), before)
}

func TestSwapAfterACutOffUpdate(t *testing.T) {
	home, target := installed(t, false)
	put(t, target.Bin()+".new", "half", 0o600)
	put(t, filepath.Join(target.updateDir(), "previous", "9-old"), "old", 0o600)
	s, err := Prepare(target, release(t, "v2"), fuse)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := tree(t, home); len(got) != 2 || !strings.HasPrefix(got[".local/bin/blackup"], "-rwxr-xr-x #!/bin/sh") {
		t.Fatalf("%v", got)
	}
}

func TestSwapLinksAndMaskedUnit(t *testing.T) {
	home, target := installed(t, true)
	unit := filepath.Join(target.UnitDir, unitName)
	gui := filepath.Join(target.BinDir, guiName)
	for path, to := range map[string]string{unit: "/dev/null", gui: "../lib/gui-v1"} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
	}
	before := tree(t, home)
	s, err := Prepare(target, release(t, "v2"), fuse)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(); err != nil {
		t.Fatal(err)
	}
	if to, _ := os.Readlink(unit); to != "/dev/null" {
		t.Error("masked unit was overwritten")
	}
	if err := s.Rollback(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	sameTree(t, tree(t, home), before)
}

// An update leaves exactly what install.sh of the same release installs.
func TestSameResultAsInstallSh(t *testing.T) {
	script, err := filepath.Abs("../../scripts/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	put(t, filepath.Join(fake, "systemctl"), "#!/bin/sh\ncase \"$*\" in *is-enabled*) echo enabled ;; esac\n", 0o755)
	v1, v2 := release(t, "v1"), release(t, "v2")
	for _, nofuse := range []string{"0", "1"} {
		for _, args := range [][]string{nil, {"--no-gui"}} {
			install := func(home, from string) {
				t.Helper()
				cmd := exec.Command("bash", append([]string{script, "--from", from}, args...)...)
				cmd.Env = []string{"HOME=" + home, "PATH=" + fake + ":" + os.Getenv("PATH"), "BLACKUP_INSTALL_NO_FUSE=" + nofuse}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			}
			byScript, byUpdate := t.TempDir(), t.TempDir()
			install(byScript, v2)
			install(byUpdate, v1)
			target, err := Locate(filepath.Join(byUpdate, ".local/bin/blackup"), Env{Getenv: noEnv, Home: byUpdate, StateDir: filepath.Join(byUpdate, ".local/state/blackup")})
			if err != nil {
				t.Fatal(err)
			}
			target.Unit = true
			s, err := Prepare(target, v2, func(string) string { return nofuse })
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Commit(); err != nil {
				t.Fatal(err)
			}
			s.Close()
			sameTree(t, tree(t, byUpdate), tree(t, byScript))
		}
	}
}

// serve offers dir as release v2; change may replace an answer.
func serve(t *testing.T, dir string, change func(w http.ResponseWriter, name string) bool) Source {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/v2/")
		if change != nil && change(w, name) {
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, name))
	}))
	t.Cleanup(srv.Close)
	return Source{BaseURL: srv.URL, HTTP: &http.Client{CheckRedirect: noDowngrade}}
}

func TestDownload(t *testing.T) {
	rel, to := release(t, "v2"), t.TempDir()
	if err := Download(context.Background(), serve(t, rel, nil), "v2", to, allFiles); err != nil {
		t.Fatal(err)
	}
	want := tree(t, rel)
	delete(want, fileSums)
	for k, v := range want {
		want[k] = strings.Replace(v, "-rw-r--r--", "-rw-------", 1)
	}
	sameTree(t, tree(t, to), want)
}

func TestDownloadRefuses(t *testing.T) {
	defer func(m int64, s time.Duration) { fileMax, stallTimeout = m, s }(fileMax, stallTimeout)
	fileMax, stallTimeout = 1000, 200*time.Millisecond
	bin := func(f func(w http.ResponseWriter)) func(http.ResponseWriter, string) bool {
		return func(w http.ResponseWriter, name string) bool {
			if name != fileBin {
				return false
			}
			f(w)
			return true
		}
	}
	for name, tc := range map[string]struct {
		change func(http.ResponseWriter, string) bool
		want   string
	}{
		"wrong content": {bin(func(w http.ResponseWriter) { io.WriteString(w, "evil") }), "checksum"},
		"missing":       {bin(func(w http.ResponseWriter) { w.WriteHeader(404) }), "404"},
		"too large":     {bin(func(w http.ResponseWriter) { io.WriteString(w, strings.Repeat("x", 1001)) }), "larger than expected"},
		"cut off": {bin(func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", "500")
			io.WriteString(w, "#!/bin")
		}), "EOF"},
		"stalled": {bin(func(w http.ResponseWriter) {
			io.WriteString(w, "#!/bin")
			w.(http.Flusher).Flush()
			time.Sleep(time.Second)
		}), "stopped answering"},
		"not listed": {func(w http.ResponseWriter, name string) bool {
			if name == fileSums {
				fmt.Fprintf(w, "%064d  %s\n", 0, "something-else")
			}
			return name == fileSums
		}, "not listed"},
		"no sums": {func(w http.ResponseWriter, name string) bool {
			if name == fileSums {
				w.WriteHeader(500)
			}
			return name == fileSums
		}, "500"},
	} {
		t.Run(name, func(t *testing.T) {
			err := Download(context.Background(), serve(t, release(t, "v2"), tc.change), "v2", t.TempDir(), allFiles)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v", err)
			}
		})
	}
}

func TestNoRedirectToHTTP(t *testing.T) {
	plain := httptest.NewServer(http.FileServer(http.Dir(release(t, "v2"))))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusFound))
	defer tls.Close()
	c := tls.Client()
	c.CheckRedirect = noDowngrade
	err := Download(context.Background(), Source{BaseURL: tls.URL, HTTP: c}, "v2", t.TempDir(), allFiles)
	if err == nil || !strings.Contains(err.Error(), "unencrypted") {
		t.Fatalf("%v", err)
	}
	if DefaultSource(noEnv).HTTP.CheckRedirect == nil {
		t.Fatal("the default source follows any redirect")
	}
}

func TestLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	release, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, ErrRunning) {
		t.Fatalf("second lock: %v", err)
	}
	release()
	if release, err = Lock(dir); err != nil {
		t.Fatal(err)
	}
	release()
}

func TestAllowed(t *testing.T) {
	if err := allowed("v0.5.2", "v0.6.0"); err != nil {
		t.Error(err)
	}
	for _, c := range [][3]string{{"v0.6.0", "v0.6.0", "already installed"}, {"v0.6.1", "v0.6.0", "older"}, {"dev", "v0.6.0", "development build"}, {"v0.5.2", "v0.6.0-rc1", "not a release"}} {
		if err := allowed(c[0], c[1]); err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if !slices.Contains(Target{GUI: true}.Files(), fileGUI) || slices.Contains(Target{}.Files(), fileGUI) {
		t.Error("GUI files")
	}
}

func TestManagedBy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "managed-by")
	if got := ManagedBy(p); got != "" {
		t.Errorf("no file: %q", got)
	}
	put(t, p, "scripts/hub/setup.sh\nmore\n", 0o644)
	if got := ManagedBy(p); got != "scripts/hub/setup.sh" {
		t.Errorf("%q", got)
	}
	put(t, p, "", 0o644)
	if got := ManagedBy(p); !strings.Contains(got, p) {
		t.Errorf("empty file: %q", got)
	}

}

// Going back must work on a full disk: the very same file returns.
func TestRollbackNeedsNoSpace(t *testing.T) {
	_, target := installed(t, false)
	old, err := os.Stat(target.Bin())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(target, release(t, "v2"), fuse)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // twice: cut off and taken up again
		if err := s.Rollback(); err != nil {
			t.Fatal(err)
		}
		if now, err := os.Stat(target.Bin()); err != nil || !os.SameFile(old, now) {
			t.Fatalf("a copy came back: %v", err)
		}
		for _, p := range s.files {
			p.swapped = true
		}
	}
	s.Close()
}
