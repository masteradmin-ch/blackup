package pool

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestSetPoolSettingsKeepVersions(t *testing.T) {
	e := newEnv(t, testDevice(1))
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	d, err := e.m.ShowPool(context.Background(), "p")
	if err != nil || d.KeepVersionsS != DefaultKeepVersionsS {
		t.Fatalf("%d %v", d.KeepVersionsS, err)
	}
	kicks := e.kicks.Load()
	v := 14 * 24 * 3600
	got, err := e.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{KeepVersionsS: &v})
	if err != nil || got.KeepVersionsS != v || e.kicks.Load() == kicks {
		t.Fatalf("%+v %v", got, err)
	}
	p, _ := e.store.Resolve("p")
	if KeepVersions(p) != v {
		t.Fatal("not stored")
	}
	zero := 0
	if got, err := e.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{KeepVersionsS: &zero}); err != nil || got.KeepVersionsS != 0 {
		t.Fatalf("off: %+v %v", got, err)
	}
	if p, _ := e.store.Resolve("p"); p.KeepVersionsS == nil || KeepVersions(p) != 0 {
		t.Fatalf("off must be stored as 0, not as the default: %+v", p.KeepVersionsS)
	}
	if d, _ := e.m.ShowPool(context.Background(), "p"); d.KeepVersionsS != 0 {
		t.Fatalf("show after off: %d", d.KeepVersionsS)
	}
	if _, err := e.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{KeepVersionsS: &v}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []int{-1, 60, 3651 * 24 * 3600} {
		b := bad
		_, err := e.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{KeepVersionsS: &b})
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), strconv.Itoa(bad)) {
			t.Errorf("%d: %v", bad, err)
		}
	}
	if _, err := e.m.SetPoolSettings(context.Background(), "nope", model.PoolSettingsPatch{KeepVersionsS: &v}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

// The result of a change carries the previous value (the CLI decides about
// its deletion note with it); a plain read does not.
func TestSetPoolSettingsReportsPreviousValue(t *testing.T) {
	e := newEnv(t, testDevice(1))
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	v := 3600 * 24 * 30
	got, err := e.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{KeepVersionsS: &v})
	noErr(t, err)
	if got.PreviousKeepVersionsS == nil || *got.PreviousKeepVersionsS != DefaultKeepVersionsS || got.KeepVersionsS != v {
		t.Fatalf("%+v", got)
	}
	off := 0
	got, err = e.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{KeepVersionsS: &off})
	noErr(t, err)
	if got.PreviousKeepVersionsS == nil || *got.PreviousKeepVersionsS != v {
		t.Fatalf("%+v", got)
	}
	got, err = e.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{})
	noErr(t, err)
	if got.PreviousKeepVersionsS != nil {
		t.Fatalf("no change, but %+v", got)
	}
}
