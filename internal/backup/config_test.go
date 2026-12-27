package backup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func ip(n int) *int { return &n }

func TestConfigRoundTripAndDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "backup.json")
	c, err := LoadConfig(p)
	if err != nil || c.Initialized() || c.Defaults != DefaultSettings || c.Pools == nil || c.RemotePath != "borg-1.4" {
		t.Fatalf("%+v %v", c, err)
	}
	c.Target, c.SSHKey = "ssh://u@h.example.org:23/./blackup", "/k"
	c.Pools["abcd2345abcd2345"] = PoolConfig{Enabled: true, Overrides: Overrides{QuietS: ip(0), KeepDaily: ip(30)}}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, p); m != 0o600 {
		t.Fatalf("mode %o", m)
	}
	c2, err := LoadConfig(p)
	if err != nil || !c2.Initialized() {
		t.Fatal(err)
	}
	eff := c2.Effective("abcd2345abcd2345")
	if eff.QuietS != 0 || eff.KeepDaily != 30 || eff.MaxIntervalS != 21600 {
		t.Fatalf("%+v", eff)
	}
	if c2.Effective("zzzz2345zzzz2345") != DefaultSettings {
		t.Fatal("unknown pool must get the defaults")
	}
}

func TestConfigRejectsUnknownFields(t *testing.T) {
	p := filepath.Join(t.TempDir(), "backup.json")
	writeFile(t, p, []byte(`{"target":"/x","defaults":{"quiet_s":1},"typo":1}`), 0o600)
	if _, err := LoadConfig(p); err == nil || !strings.Contains(err.Error(), "typo") {
		t.Fatalf("%v", err)
	}
}

func TestSettingsDurationsAndRetention(t *testing.T) {
	s := DefaultSettings
	if s.Quiet() != time.Minute || s.MaxInterval() != 6*time.Hour {
		t.Fatal("durations")
	}
	r := s.Retention()
	if r.Within != 48*time.Hour || r.Daily != 7 || r.Weekly != 4 || r.Monthly != 12 {
		t.Fatalf("%+v", r)
	}
}

func TestSettingsValidate(t *testing.T) {
	if err := DefaultSettings.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Settings{
		"quiet":    DefaultSettings.With(Overrides{QuietS: ip(-1)}),
		"interval": DefaultSettings.With(Overrides{MaxIntervalS: ip(0)}),
		"keep":     {QuietS: 0, MaxIntervalS: 60},
		"shrink":   DefaultSettings.With(Overrides{ShrinkGuardPct: ip(101)}),
		"negative": DefaultSettings.With(Overrides{KeepDaily: ip(-2)}),
	}
	for name, s := range bad {
		if s.Validate() == nil {
			t.Errorf("%s accepted: %+v", name, s)
		}
	}
}

func TestOverridesApply(t *testing.T) {
	o := Overrides{QuietS: ip(5)}.Apply(Overrides{KeepDaily: ip(3)})
	if *o.QuietS != 5 || *o.KeepDaily != 3 || o.Empty() || !(Overrides{}).Empty() {
		t.Fatalf("%+v", o)
	}
}

func TestConfigKeepsDefaultRemotePathWhenFileOmitsIt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "backup.json")
	writeFile(t, p, []byte(`{"target":"/srv/repos"}`), 0o600)
	c, err := LoadConfig(p)
	if err != nil || c.RemotePath != DefaultRemotePath || c.Defaults != DefaultSettings {
		t.Fatalf("%+v %v", c, err)
	}
	writeFile(t, p, []byte(`{"target":"ssh://u@h/./r","remote_path":"borg-1.5"}`), 0o600)
	if c, _ = LoadConfig(p); c.RemotePath != "borg-1.5" {
		t.Fatalf("%+v", c)
	}
}

func TestPoolConfigOmitsEmptyOverrides(t *testing.T) {
	p := filepath.Join(t.TempDir(), "backup.json")
	c, _ := LoadConfig(p)
	c.Pools["abcd2345abcd2345"] = PoolConfig{Enabled: true}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "overrides") {
		t.Fatalf("empty overrides written: %s", b)
	}
}

func TestOverridesApplyDoesNotAlias(t *testing.T) {
	src := Overrides{QuietS: ip(1)}
	o := Overrides{}.Apply(src)
	*src.QuietS = 99
	if *o.QuietS != 1 {
		t.Fatal("Apply shares pointers with its argument")
	}
}

func TestLoadConfigRejectsTrailingDataAndFillsEmptyRemotePath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "backup.json")
	for _, trailing := range []string{`{"target":"/x"} {"target":"/y"}`, `{"target":"/x"} junk`, `{"target":"/x"}}`} {
		writeFile(t, p, []byte(trailing), 0o600)
		if _, err := LoadConfig(p); err == nil {
			t.Errorf("accepted %q", trailing)
		}
	}
	writeFile(t, p, []byte(`{"target":"/x","remote_path":""}`+"\n"), 0o600)
	c, err := LoadConfig(p)
	if err != nil || c.RemotePath != DefaultRemotePath {
		t.Fatalf("%+v %v", c, err)
	}
}

// With and Apply walk two parallel field lists; every field must be handled.
func TestEveryFieldIsAppliedByWithAndApply(t *testing.T) {
	nf := reflect.TypeFor[Settings]().NumField()
	if reflect.TypeFor[Overrides]().NumField() != nf {
		t.Fatal("Settings and Overrides differ in their field count")
	}
	for i := range nf {
		var o Overrides
		reflect.ValueOf(&o).Elem().Field(i).Set(reflect.ValueOf(ip(100 + i)))
		name := reflect.TypeFor[Overrides]().Field(i).Name
		if o.Empty() {
			t.Errorf("%s: Empty() ignores the field", name)
		}
		applied := Overrides{}.Apply(o)
		if !reflect.DeepEqual(applied, o) {
			t.Errorf("%s: Apply lost the field", name)
		}
		got := Settings{}.With(o)
		want := Settings{}
		reflect.ValueOf(&want).Elem().Field(i).SetInt(int64(100 + i))
		if got != want {
			t.Errorf("%s: With: got %+v want %+v", name, got, want)
		}
		if reflect.TypeFor[Settings]().Field(i).Name != name {
			t.Errorf("field %d: Settings.%s vs Overrides.%s", i, reflect.TypeFor[Settings]().Field(i).Name, name)
		}
	}
}
