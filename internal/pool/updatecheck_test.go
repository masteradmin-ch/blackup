package pool

import (
	"os"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/config"
)

func TestSetUpdateCheck(t *testing.T) {
	e := newEnv(t, testDevice(1))
	if !e.m.UpdateCheckOn() {
		t.Fatal("off by default")
	}
	stored := func() (config.Config, string) {
		b, err := os.ReadFile(e.m.d.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(e.m.d.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		return c, string(b)
	}
	if err := e.m.SetUpdateCheck(false); err != nil || e.m.UpdateCheckOn() {
		t.Fatal(err)
	}
	if c, _ := stored(); c.UpdateCheckOn() {
		t.Fatal("not stored")
	}
	if err := e.m.SetUpdateCheck(true); err != nil || !e.m.UpdateCheckOn() {
		t.Fatal(err)
	}
	// a version before v0.6 refuses a config with a key it does not know
	if c, raw := stored(); !c.UpdateCheckOn() || strings.Contains(raw, "update_check") {
		t.Fatalf("stored %s", raw)
	}
}
