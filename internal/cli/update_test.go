package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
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
	for _, args := range [][]string{{"--auto-check", "maybe"}, {"--auto-check", ""}, {"--check", "--auto-check", "on"}} {
		f := &fake{}
		if code, _, _ := run(t, f, append([]string{"update"}, args...)...); code != 2 || len(f.calls) != 0 {
			t.Errorf("%v: code %d calls %v", args, code, f.calls)
		}
	}
}
