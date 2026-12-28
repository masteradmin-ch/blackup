package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/update"
)

func TestStatusNamesNewVersion(t *testing.T) {
	const line = "Version v0.6.0 is available, install it with: blackup update\n"
	v := model.UpdateView{Enabled: true, Current: "v0.5.2", Latest: "v0.6.0", Available: true}
	if code, out, _ := run(t, &fake{update: v}, "status"); code != 0 || !strings.Contains(out, line) {
		t.Fatalf("code %d out %q", code, out)
	}
	managed := v
	managed.Managed = "scripts/hub/setup.sh"
	if _, out, _ := run(t, &fake{update: managed}, "status"); strings.Contains(out, "blackup update") || !strings.Contains(out, "update this installation with scripts/hub/setup.sh") {
		t.Fatalf("managed: %q", out)
	}
	off, none := v, v
	off.Enabled, none.Available = false, false
	for _, u := range []model.UpdateView{off, none, {}} {
		if _, out, _ := run(t, &fake{update: u}, "status"); strings.Contains(out, "is available") {
			t.Errorf("%+v: %q", u, out)
		}
	}
	if _, out, _ := run(t, &fake{update: v}, "status", "--json"); strings.Contains(out, "is available") {
		t.Errorf("json: %q", out)
	}
}

func TestUpdateCheckCommand(t *testing.T) {
	for want, v := range map[string]model.UpdateView{
		"Version v0.6.0 is available, install it with: blackup update\n":           {Current: "v0.5.2", Latest: "v0.6.0", Available: true},
		"blackup v0.6.0 is the latest version.\n":                                  {Current: "v0.6.0", Latest: "v0.6.0"},
		"The latest release is v0.6.0. This is dev, there is nothing to update.\n": {Current: "dev", Latest: "v0.6.0"},
	} {
		f := &fake{update: v}
		if code, out, _ := run(t, f, "update", "--check"); code != 0 || !strings.HasPrefix(out, want) || !slices.Contains(f.calls, "UpdateCheck") {
			t.Errorf("code %d out %q, want %q", code, out, want)
		}
	}
	if code, _, errb := run(t, &fake{err: errors.New("cannot check\n\x1b[31mred")}, "update", "--check"); code != 1 || errb != "error: cannot check\n\"\\x1b[31mred\"\n" {
		t.Errorf("code %d err %q", code, errb)
	}
}

func TestUpdateAutoCheck(t *testing.T) {
	for arg, want := range map[string]string{"on": "Daily check: on\n", "off": "Daily check: off"} {
		f := &fake{}
		if code, out, _ := run(t, f, "update", "--auto-check", arg); code != 0 || !strings.HasPrefix(out, want) || slices.Contains(f.calls, "UpdateCheck") {
			t.Errorf("%s: code %d out %q calls %v", arg, code, out, f.calls)
		}
	}
	for _, args := range [][]string{{"--auto-check", "maybe"}, {"--auto-check", ""}, {"--check", "--auto-check", "on"}, {"--yes", "--check"}, {"--yes", "--auto-check", "on"}, {}} {
		f := &fake{}
		if code, _, _ := run(t, f, append([]string{"update"}, args...)...); code != 2 || len(f.calls) != 0 {
			t.Errorf("%v: code %d calls %v", args, code, f.calls)
		}
	}
}

// updateApp is an App whose installation finds the release latest.
func updateApp(t *testing.T, latest, stdin string) (a *App, out, errb *bytes.Buffer, asked *int) {
	t.Helper()
	asked = new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/latest" {
			*asked++
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write([]byte(`{"tag_name":"` + latest + `"}`))
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	out, errb = &bytes.Buffer{}, &bytes.Buffer{}
	a = &App{Stdout: out, Stderr: errb, Stdin: strings.NewReader(stdin), IsTerminal: func() bool { return true },
		UpdateOptions: func() (update.Options, error) {
			return update.Options{Current: "v1.0.0", Source: update.Source{APIURL: srv.URL + "/latest", BaseURL: srv.URL, HTTP: srv.Client()},
				Target:     update.Target{BinDir: filepath.Join(dir, "bin"), UnitDir: dir, StateDir: filepath.Join(dir, "state")},
				ConfigFile: filepath.Join(dir, "config.json"), Getenv: func(string) string { return "" }, Socket: func() string { return "" }}, nil
		}}
	return a, out, errb, asked
}

func TestUpdateCommandAsks(t *testing.T) {
	a, _, errb, downloads := updateApp(t, "v2.0.0", "n\n")
	if code := a.Run([]string{"update"}); code != 1 || *downloads != 0 || errb.String() != "Update blackup v1.0.0 to v2.0.0 and restart the daemon? [y/N] Nothing changed.\n" {
		t.Fatalf("code %d, %d downloads, %q", code, *downloads, errb)
	}
	a, _, errb, downloads = updateApp(t, "v2.0.0", "y\n")
	if code := a.Run([]string{"update"}); code != 1 || *downloads != 1 || !strings.Contains(errb.String(), "404") {
		t.Fatalf("code %d, %d downloads, %q", code, *downloads, errb)
	}
	a, _, errb, downloads = updateApp(t, "v2.0.0", "")
	a.IsTerminal = func() bool { return false }
	if code := a.Run([]string{"update"}); code != 2 || *downloads != 0 || !strings.Contains(errb.String(), "--yes") {
		t.Fatalf("no terminal: code %d %q", code, errb)
	}
}

func TestUpdateCommandUpToDate(t *testing.T) {
	a, out, _, _ := updateApp(t, "v1.0.0", "")
	if code := a.Run([]string{"update"}); code != 0 || !strings.HasSuffix(out.String(), "blackup v1.0.0 is the latest version.\n") {
		t.Fatalf("code %d %q", code, out)
	}
}

func TestUpdateCommandJSONLines(t *testing.T) {
	a, out, errb, _ := updateApp(t, "v2.0.0", "")
	if code := a.Run([]string{"update", "--yes", "--json"}); code != 1 || errb.Len() != 0 {
		t.Fatalf("code %d %q", code, errb)
	}
	var last map[string]string
	for l := range strings.Lines(out.String()) {
		last = nil
		if err := json.Unmarshal([]byte(l), &last); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
	}
	if last["step"] != "failed" || last["from"] != "v1.0.0" || last["to"] != "v2.0.0" || !strings.Contains(last["text"], "404") {
		t.Fatalf("%v", last)
	}
}

func TestUpdateRefusesAManagedInstallation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BLACKUP_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "managed-by"), []byte("scripts/hub/setup.sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, UpdateOptions: updateOptions}
	if code := a.Run([]string{"update", "--yes"}); code != 2 || !strings.Contains(errb.String(), "updated with scripts/hub/setup.sh") {
		t.Fatalf("code %d %q %q", code, &out, &errb)
	}
}
