// Package notify keeps the alarms of this device and sends them to ntfy,
// mail and Uptime Kuma (Phase-3 spec §6).
package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

type Kind string

const (
	KindAlarm    Kind = "alarm"
	KindRecovery Kind = "recovery"
	KindHint     Kind = "hint"
	KindTest     Kind = "test"
)

// EventKinds are the kinds a channel can subscribe to.
var EventKinds = []Kind{KindAlarm, KindRecovery, KindHint}

func ParseKinds(s []string) ([]Kind, error) {
	out := make([]Kind, 0, len(s))
	for _, v := range s {
		k := Kind(strings.TrimSpace(v))
		if !slices.Contains(EventKinds, k) {
			return nil, fmt.Errorf("unknown event %q (use alarm, recovery, hint)", v)
		}
		out = append(out, k)
	}
	return out, nil
}

type NtfyConfig struct {
	Enabled   bool   `json:"enabled"`
	URL       string `json:"url,omitempty"`
	TopicFile string `json:"topic_file,omitempty"`
	TokenFile string `json:"token_file,omitempty"`
	Events    []Kind `json:"events,omitempty"`
}

type MailConfig struct {
	Enabled      bool     `json:"enabled"`
	Host         string   `json:"host,omitempty"`
	Port         int      `json:"port,omitempty"`
	TLS          string   `json:"tls,omitempty"` // starttls | tls
	User         string   `json:"user,omitempty"`
	PasswordFile string   `json:"password_file,omitempty"`
	From         string   `json:"from,omitempty"`
	To           []string `json:"to,omitempty"`
	Events       []Kind   `json:"events,omitempty"`
}

type KumaConfig struct {
	Enabled     bool   `json:"enabled"`
	PushURLFile string `json:"push_url_file,omitempty"`
	IntervalS   int    `json:"interval_s"`
}

// Config is notify.json. Secrets live in the files it names, never in it.
type Config struct {
	Ntfy           NtfyConfig     `json:"ntfy"`
	Mail           MailConfig     `json:"mail"`
	Kuma           KumaConfig     `json:"kuma"`
	AlarmAfterS    int            `json:"alarm_after_s"`
	DiskMinFreePct int            `json:"disk_min_free_pct"`
	RemindS        int            `json:"remind_s"`
	Stale          map[string]int `json:"stale"` // device ID -> seconds
}

func DefaultConfig() Config {
	return Config{
		Ntfy: NtfyConfig{URL: "https://ntfy.sh"}, Mail: MailConfig{Port: 587, TLS: "starttls"}, Kuma: KumaConfig{IntervalS: 600},
		AlarmAfterS: 21600, DiskMinFreePct: 10, Stale: map[string]int{},
	}
}

func LoadConfig(path string) (Config, error) {
	c := DefaultConfig()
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
	if c.Stale == nil {
		c.Stale = map[string]int{}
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

func validKinds(ks []Kind) error {
	for _, k := range ks {
		if !slices.Contains(EventKinds, k) {
			return fmt.Errorf("unknown event %q", k)
		}
	}
	return nil
}

func (c Config) Validate() error {
	if c.Ntfy.URL != "" {
		u, err := url.Parse(c.Ntfy.URL)
		if err == nil {
			err = secureURL(u)
		} else {
			err = errInsecureURL
		}
		if err != nil {
			return fmt.Errorf("ntfy url %q %v", c.Ntfy.URL, err)
		}
	}
	if c.Ntfy.Enabled && (c.Ntfy.URL == "" || c.Ntfy.TopicFile == "") {
		return errors.New("ntfy needs a url and a topic (--generate-topic or --topic-file)")
	}
	if err := validKinds(c.Ntfy.Events); err != nil {
		return fmt.Errorf("ntfy: %w", err)
	}
	m := c.Mail
	if m.Enabled && m.TLS != "starttls" && m.TLS != "tls" {
		return fmt.Errorf("mail tls must be starttls or tls, got %q", m.TLS)
	}
	if m.Enabled && (m.Host == "" || m.Port < 1 || m.Port > 65535 || m.From == "" || len(m.To) == 0) {
		return errors.New("mail needs --host, --port, --from and at least one --to")
	}
	if m.Enabled && m.User != "" && m.PasswordFile == "" {
		return errors.New("mail with --user needs --password-file")
	}
	if err := validKinds(m.Events); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	if c.Kuma.Enabled && c.Kuma.PushURLFile == "" {
		return errors.New("kuma needs --push-url-file")
	}
	if c.Kuma.Enabled && c.Kuma.IntervalS < 30 {
		return errors.New("kuma interval must be at least 30s")
	}
	switch {
	case c.AlarmAfterS < 1:
		return errors.New("alarm-after must be at least 1s")
	case c.DiskMinFreePct < 0 || c.DiskMinFreePct > 99:
		return errors.New("disk-min-free must be between 0 (off) and 99 percent")
	case c.RemindS < 0:
		return errors.New("remind must not be negative")
	}
	for dev, s := range c.Stale {
		if s < 3600 {
			return fmt.Errorf("stale hint for %s must be at least 1h", dev)
		}
	}
	return nil
}
