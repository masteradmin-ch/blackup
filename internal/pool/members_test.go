package pool

import (
	"context"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

var update = flag.Bool("update", false, "rewrite golden files")

// TestPoolDetailJSONUnchanged: the golden file was written by v0.6.0 (since
// v0.8.1 the ignore list is shorter and shown without "(?d)"). The
// member list moving into PoolSummary must not change GET /v1/pools/{ref}.
func TestPoolDetailJSONUnchanged(t *testing.T) {
	e, id, x, y := syncEnv(t)
	e.fake.Conns[y] = syncthing.Connection{Connected: true}
	e.fake.Stats[x] = syncthing.DeviceStat{LastSeen: time.Date(2026, 9, 28, 14, 2, 0, 0, time.UTC)}
	e.fake.CompletionM[DataFolderID(id)+"/"+x] = syncthing.Completion{Completion: 97.5, NeedItems: 3, NeedBytes: 12000}
	e.fake.CompletionM[DataFolderID(id)+"/"+y] = syncthing.Completion{Completion: 100}
	e.m.d.Stats.MarkSynced(id, x, time.Date(2026, 9, 28, 13, 0, 0, 0, time.UTC))
	noErr(t, os.WriteFile(filepath.Join(e.home, "p", "a.sync-conflict-20260928-140200-AAAAAAA.txt"), nil, 0o644))
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	b, err := json.MarshalIndent(d, "", "  ")
	noErr(t, err)
	got := strings.NewReplacer(id, "$POOL", e.home, "$HOME").Replace(string(b)) + "\n"
	golden := filepath.Join("testdata", "pool_detail.golden.json")
	if *update {
		noErr(t, os.MkdirAll("testdata", 0o755))
		noErr(t, os.WriteFile(golden, []byte(got), 0o644))
	}
	want, err := os.ReadFile(golden)
	noErr(t, err)
	var g, w any
	noErr(t, json.Unmarshal([]byte(got), &g))
	noErr(t, json.Unmarshal(want, &w))
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("pool detail JSON changed:\n%s\nwant:\n%s", got, want)
	}
}

// The list answers the device board with one request: it reuses one
// connections and one device statistics query for all pools, asks each
// member's completion once (as for the counts) and walks no folder.
func TestListPoolsMembers(t *testing.T) {
	e, id, x, y := syncEnv(t)
	e.fake.Conns[y] = syncthing.Connection{Connected: true}
	e.fake.CompletionM[DataFolderID(id)+"/"+x] = syncthing.Completion{Completion: 97.5, NeedItems: 3, NeedBytes: 12000}
	for _, name := range []string{"q", "r"} {
		res := mustCreate(t, e, name, filepath.Join(e.home, name))
		appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	}
	walkDir = func(root string, _ fs.WalkDirFunc) error {
		t.Errorf("walked %s", root)
		return nil
	}
	t.Cleanup(func() { walkDir = filepath.WalkDir })

	e.fake.Calls = nil
	list, err := e.m.ListPools(context.Background())
	noErr(t, err)
	for name, want := range map[string]int{"Connections": 1, "DeviceStats": 1, "Completion": 4} {
		if n := countCalls(e.fake.Calls, name); n != want {
			t.Errorf("%s called %d times, want %d", name, n, want)
		}
	}
	if len(list) != 3 || len(list[0].MemberList) != 3 || len(list[1].MemberList) != 2 || len(list[2].MemberList) != 2 {
		t.Fatalf("list = %+v", list)
	}

	walkDir = filepath.WalkDir
	d, err := e.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	if !reflect.DeepEqual(list[0].MemberList, d.MemberList) {
		t.Fatalf("list members %+v\nshow members %+v", list[0].MemberList, d.MemberList)
	}
}
