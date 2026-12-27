package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// Settings of the backup of one pool (spec §3.2, defaults §11).
type Settings struct {
	QuietS         int `json:"quiet_s"`
	MaxIntervalS   int `json:"max_interval_s"`
	KeepWithinS    int `json:"keep_within_s"`
	KeepDaily      int `json:"keep_daily"`
	KeepWeekly     int `json:"keep_weekly"`
	KeepMonthly    int `json:"keep_monthly"`
	ShrinkGuardPct int `json:"shrink_guard_pct"`
}

// Upper bounds of every setting (Task 103, security review I2): ten years
// in seconds stays far below the int64 nanoseconds of time.Duration, so a
// value can never wrap around and drop a keep rule; 10000 archives per
// rule is more than any real schedule keeps.
const (
	MaxSettingSeconds = 315360000
	MaxKeepCount      = 10000
)

var DefaultSettings = Settings{QuietS: 60, MaxIntervalS: 21600, KeepWithinS: 172800, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12, ShrinkGuardPct: 50}

func (s Settings) Quiet() time.Duration       { return time.Duration(s.QuietS) * time.Second }
func (s Settings) MaxInterval() time.Duration { return time.Duration(s.MaxIntervalS) * time.Second }

func (s Settings) Retention() borg.Retention {
	return borg.Retention{Within: time.Duration(s.KeepWithinS) * time.Second, Daily: s.KeepDaily, Weekly: s.KeepWeekly, Monthly: s.KeepMonthly}
}

func (s Settings) Validate() error {
	switch {
	case s.QuietS < 0:
		return errors.New("quiet must not be negative")
	case s.MaxIntervalS < 1:
		return errors.New("max interval must be at least 1s")
	case s.KeepWithinS < 0 || s.KeepDaily < 0 || s.KeepWeekly < 0 || s.KeepMonthly < 0:
		return errors.New("keep values must not be negative")
	case s.KeepWithinS == 0 && s.KeepDaily == 0 && s.KeepWeekly == 0 && s.KeepMonthly == 0:
		return errors.New("at least one keep rule must be greater than zero, or every archive would be pruned")
	case s.ShrinkGuardPct < 0 || s.ShrinkGuardPct > 100:
		return errors.New("shrink guard must be between 0 (off) and 100 percent")
	case s.QuietS > MaxSettingSeconds || s.MaxIntervalS > MaxSettingSeconds || s.KeepWithinS > MaxSettingSeconds:
		return fmt.Errorf("quiet, max interval and keep within must be at most %ds (10 years)", MaxSettingSeconds)
	case s.KeepDaily > MaxKeepCount || s.KeepWeekly > MaxKeepCount || s.KeepMonthly > MaxKeepCount:
		return fmt.Errorf("keep daily, weekly and monthly must be at most %d", MaxKeepCount)
	}
	return nil
}

// Overrides are a pool's deviations from the defaults; nil = inherit.
type Overrides struct {
	QuietS         *int `json:"quiet_s,omitempty"`
	MaxIntervalS   *int `json:"max_interval_s,omitempty"`
	KeepWithinS    *int `json:"keep_within_s,omitempty"`
	KeepDaily      *int `json:"keep_daily,omitempty"`
	KeepWeekly     *int `json:"keep_weekly,omitempty"`
	KeepMonthly    *int `json:"keep_monthly,omitempty"`
	ShrinkGuardPct *int `json:"shrink_guard_pct,omitempty"`
}

// settingFields and overrideFields list the fields in the same order; they
// take pointers so that writes reach the caller's copy.
func settingFields(s *Settings) []*int {
	return []*int{&s.QuietS, &s.MaxIntervalS, &s.KeepWithinS, &s.KeepDaily, &s.KeepWeekly, &s.KeepMonthly, &s.ShrinkGuardPct}
}

func overrideFields(o *Overrides) []**int {
	return []**int{&o.QuietS, &o.MaxIntervalS, &o.KeepWithinS, &o.KeepDaily, &o.KeepWeekly, &o.KeepMonthly, &o.ShrinkGuardPct}
}

func (s Settings) With(o Overrides) Settings {
	sf := settingFields(&s)
	for i, f := range overrideFields(&o) {
		if *f != nil {
			*sf[i] = **f
		}
	}
	return s
}

// Apply returns o with every set field of p on top.
func (o Overrides) Apply(p Overrides) Overrides {
	of := overrideFields(&o)
	for i, f := range overrideFields(&p) {
		if *f != nil {
			v := **f
			*of[i] = &v
		}
	}
	return o
}

func (o Overrides) Empty() bool {
	for _, f := range overrideFields(&o) {
		if *f != nil {
			return false
		}
	}
	return true
}

// PoolConfig is the backup setting of one pool, keyed by pool ID.
type PoolConfig struct {
	Enabled   bool      `json:"enabled"`
	Overrides Overrides `json:"overrides,omitzero"`
}

// DefaultRemotePath is the borg program on a Hetzner Storage Box for borg
// 1.4 (spike P17).
const DefaultRemotePath = "borg-1.4"

// Config is backup.json. An empty Target means `backup init` has not run.
// RemotePath is only used for ssh:// targets.
type Config struct {
	Target     string                `json:"target,omitempty"`
	SSHKey     string                `json:"ssh_key,omitempty"`
	RemotePath string                `json:"remote_path,omitempty"`
	Defaults   Settings              `json:"defaults"`
	Pools      map[string]PoolConfig `json:"pools"`
}

// LoadConfig reads path; a missing file yields an uninitialized config with
// the default settings. Unknown fields are an error (typos must not fall
// back to defaults silently).
func LoadConfig(path string) (Config, error) {
	c := Config{RemotePath: DefaultRemotePath, Defaults: DefaultSettings, Pools: map[string]PoolConfig{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return Config{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(&json.RawMessage{}); !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("%s: unexpected data after the JSON object", path)
	}
	if c.RemotePath == "" {
		c.RemotePath = DefaultRemotePath
	}
	if c.Pools == nil {
		c.Pools = map[string]PoolConfig{}
	}
	return c, nil
}

func (c Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(b, '\n'), 0o600)
}

func (c Config) Initialized() bool { return c.Target != "" }

func (c Config) Effective(poolID string) Settings {
	return c.Defaults.With(c.Pools[poolID].Overrides)
}
