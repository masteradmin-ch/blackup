package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestGitSettings(t *testing.T) {
	good := model.GitSettingsView{Installed: true, CheckStat: "minimal", TrustCTime: "false", OK: true}
	for name, tc := range map[string]struct {
		view model.GitSettingsView
		args []string
		call string
		want []string
	}{
		"unset":      {model.GitSettingsView{Installed: true}, nil, "GitSettings", []string{"core.checkStat: not set (should be minimal)", "core.trustctime: not set (should be false)", "blackup device git-settings --apply"}},
		"good":       {good, nil, "GitSettings", []string{"core.checkStat: minimal\n", "core.trustctime: false\n"}},
		"apply":      {good, []string{"--apply"}, "ApplyGitSettings", []string{"Do this on every device that shares the folder."}},
		"overridden": {model.GitSettingsView{Installed: true, CheckStat: "minimal", TrustCTime: "true"}, []string{"--apply"}, "ApplyGitSettings", []string{"true (should be false)", "overrides"}},
		"no git":     {model.GitSettingsView{}, nil, "GitSettings", []string{"not installed"}},
		"json":       {good, []string{"--json"}, "GitSettings", []string{`"check_stat": "minimal"`, `"ok": true`}},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fake{git: tc.view}
			code, out, errb := run(t, f, append([]string{"device", "git-settings"}, tc.args...)...)
			if code != 0 || !slices.Equal(f.calls, []string{tc.call}) {
				t.Fatalf("code %d calls %v stderr %q", code, f.calls, errb)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in %q", w, out)
				}
			}
		})
	}
}
