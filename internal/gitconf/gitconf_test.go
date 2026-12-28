package gitconf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// globalConfig makes a private global Git config with this content and
// returns its path.
func globalConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", path)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return path
}

func TestRead(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want model.GitSettingsView
	}{
		"unset":        {"", model.GitSettingsView{Installed: true}},
		"right":        {"[core]\ncheckStat = minimal\ntrustctime = false\n", model.GitSettingsView{Installed: true, CheckStat: "minimal", TrustCTime: "false", OK: true}},
		"spellings":    {"[core]\ncheckstat = Minimal\ntrustCTime = off\n", model.GitSettingsView{Installed: true, CheckStat: "minimal", TrustCTime: "false", OK: true}},
		"one only":     {"[core]\ncheckStat = minimal\n", model.GitSettingsView{Installed: true, CheckStat: "minimal"}},
		"wrong":        {"[core]\ncheckStat = default\ntrustctime = true\n", model.GitSettingsView{Installed: true, CheckStat: "default", TrustCTime: "true"}},
		"quoted blank": {"[core]\ncheckStat = \" minimal\"\ntrustctime = false\n", model.GitSettingsView{Installed: true, CheckStat: " minimal", TrustCTime: "false"}},
		"last wins":    {"[core]\ntrustctime = true\ncheckStat = minimal\ntrustctime = no\n", model.GitSettingsView{Installed: true, CheckStat: "minimal", TrustCTime: "false", OK: true}},
	} {
		t.Run(name, func(t *testing.T) {
			path := globalConfig(t, tc.body)
			got, err := Read(context.Background())
			if err != nil || got != tc.want {
				t.Fatalf("got %+v %v, want %+v", got, err, tc.want)
			}
			if b, _ := os.ReadFile(path); string(b) != tc.body {
				t.Fatalf("Read changed the file: %q", b)
			}
		})
	}
}

func TestReadFollowsIncludes(t *testing.T) {
	path := globalConfig(t, "[include]\npath = more\n")
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "more"), []byte("[core]\ncheckStat = minimal\ntrustctime = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Read(context.Background()); err != nil || !got.OK {
		t.Fatalf("%+v %v", got, err)
	}
}

// Git reads ~/.config/git/config next to ~/.gitconfig.
func TestReadXDGConfig(t *testing.T) {
	home := filepath.Dir(globalConfig(t, ""))
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	if err := os.MkdirAll(filepath.Join(home, "xdg", "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{".gitconfig": "[user]\nname = x\n", "xdg/git/config": "[core]\ncheckStat = minimal\ntrustctime = false\n"} {
		if err := os.WriteFile(filepath.Join(home, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := Read(context.Background()); err != nil || !got.OK {
		t.Fatalf("%+v %v", got, err)
	}
}

// A client that goes away must not leave one setting or Git's lock behind.
func TestApplyIsNotCancelled(t *testing.T) {
	path := globalConfig(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = Apply(ctx)
	if got, err := Read(context.Background()); err != nil || !got.OK {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("lock left behind: %v", err)
	}
}

func TestReadBrokenConfig(t *testing.T) {
	globalConfig(t, "[core\n")
	if got, err := Read(context.Background()); err == nil {
		t.Fatalf("a broken config was read as %+v", got)
	}
}

func TestApply(t *testing.T) {
	path := globalConfig(t, "[user]\nname = Someone\n[core]\neditor = vi\ntrustctime = true\ntrustctime = yes\n")
	got, err := Apply(context.Background())
	if err != nil || !got.OK {
		t.Fatalf("%+v %v", got, err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "name = Someone") || !strings.Contains(string(b), "editor = vi") {
		t.Fatalf("other settings are gone: %q %v", b, err)
	}
}

func TestWithoutGit(t *testing.T) {
	globalConfig(t, "")
	t.Setenv("PATH", t.TempDir())
	if got, err := Read(context.Background()); err != nil || got != (model.GitSettingsView{}) {
		t.Fatalf("read: %+v %v", got, err)
	}
	if _, err := Apply(context.Background()); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("apply: %v", err)
	}
}
