package notify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigDefaultsRoundTripValidate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "notify.json")
	c, err := LoadConfig(p)
	if err != nil || c.Ntfy.URL != "https://ntfy.sh" || c.Mail.Port != 587 || c.Mail.TLS != "starttls" || c.Kuma.IntervalS != 600 ||
		c.AlarmAfterS != 21600 || c.DiskMinFreePct != 10 || c.RemindS != 0 || c.Stale == nil {
		t.Fatalf("%+v %v", c, err)
	}
	c.Ntfy = NtfyConfig{Enabled: true, URL: "https://ntfy.sh", TopicFile: "/t", Events: []Kind{KindAlarm}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatal("mode")
	}
	c2, _ := LoadConfig(p)
	if !c2.Ntfy.Enabled || c2.Ntfy.Events[0] != KindAlarm {
		t.Fatalf("%+v", c2.Ntfy)
	}
	for name, bad := range map[string]func(*Config){
		"ntfy without topic": func(c *Config) { c.Ntfy = NtfyConfig{Enabled: true, URL: "https://ntfy.sh"} },
		"ntfy bad url":       func(c *Config) { c.Ntfy = NtfyConfig{Enabled: true, URL: "ftp://x", TopicFile: "/t"} },
		"ntfy plain http":    func(c *Config) { c.Ntfy = NtfyConfig{Enabled: true, URL: "http://ntfy.example.org", TopicFile: "/t"} },
		"ntfy http lookalike": func(c *Config) {
			c.Ntfy = NtfyConfig{Enabled: true, URL: "http://localhost.example.org", TopicFile: "/t"}
		},
		"mail without to": func(c *Config) {
			c.Mail = MailConfig{Enabled: true, Host: "smtp.example.org", Port: 587, TLS: "starttls", From: "blackup@example.org"}
		},
		"mail bad tls": func(c *Config) {
			c.Mail = MailConfig{Enabled: true, Host: "h", Port: 587, TLS: "none", From: "a@example.org", To: []string{"b@example.org"}}
		},
		"kuma no url":    func(c *Config) { c.Kuma = KumaConfig{Enabled: true, IntervalS: 600} },
		"kuma too often": func(c *Config) { c.Kuma = KumaConfig{Enabled: true, PushURLFile: "/k", IntervalS: 5} },
		"disk 100":       func(c *Config) { c.DiskMinFreePct = 100 },
		"alarm after 0":  func(c *Config) { c.AlarmAfterS = 0 },
		"bad event":      func(c *Config) { c.Ntfy = NtfyConfig{TopicFile: "/t", URL: "https://ntfy.sh", Events: []Kind{"party"}} },
	} {
		c := DefaultConfig()
		bad(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// Plain http only to this machine (tests, a local ntfy): the topic and
// token must never cross the network in clear text (security review L1).
func TestNtfyHTTPOnlyOnLoopback(t *testing.T) {
	for _, u := range []string{"https://ntfy.example.org", "http://127.0.0.1:8080", "http://localhost", "http://[::1]:80", "http://127.0.0.2"} {
		c := DefaultConfig()
		c.Ntfy = NtfyConfig{Enabled: true, URL: u, TopicFile: "/t"}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	c := DefaultConfig()
	c.Ntfy.URL = "http://ntfy.example.org"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("%v", err)
	}
}

func TestParseKinds(t *testing.T) {
	ks, err := ParseKinds([]string{"alarm", "hint"})
	if err != nil || len(ks) != 2 {
		t.Fatal(ks, err)
	}
	if _, err := ParseKinds([]string{"test"}); err == nil {
		t.Fatal("test is no event kind to subscribe to")
	}
}

func TestValidateIgnoresDisabledChannels(t *testing.T) {
	c := DefaultConfig()
	c.Mail = MailConfig{}
	c.Kuma = KumaConfig{}
	if err := c.Validate(); err != nil {
		t.Fatalf("disabled sections must not be checked: %v", err)
	}
}
