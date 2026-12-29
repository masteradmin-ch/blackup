package cli

import (
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// A daemon before API level 5 sends no member list; --json prints [] then.
func TestPoolJSONMembersNeverNull(t *testing.T) {
	for _, args := range [][]string{
		{"pool", "list", "--json"}, {"status", "--json"},
		{"pool", "create", "p", "--path", "/p", "--json"}, {"pool", "join", "BLK1-CODE", "--json"},
	} {
		f := &fake{pools: []model.PoolSummary{{Name: "p"}}}
		code, out, _ := run(t, f, args...)
		if code != 0 || !strings.Contains(out, `"member_list": []`) {
			t.Errorf("%v: exit %d, %s", args, code, out)
		}
	}
}
