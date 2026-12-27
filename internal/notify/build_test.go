package notify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSecretRefusesOpenFiles(t *testing.T) {
	dir := t.TempDir()
	ok, open, empty := filepath.Join(dir, "ok"), filepath.Join(dir, "open"), filepath.Join(dir, "empty")
	os.WriteFile(ok, []byte(" s3cret \n"), 0o600)
	os.WriteFile(open, []byte("x"), 0o644)
	os.WriteFile(empty, []byte("\n"), 0o600)
	if b, err := ReadSecret(ok); err != nil || string(b) != "s3cret" {
		t.Fatal(string(b), err)
	}
	if _, err := ReadSecret(open); err == nil {
		t.Fatal("0644 accepted")
	}
	if _, err := ReadSecret(empty); err == nil {
		t.Fatal("empty accepted")
	}
	// only regular files of sane size (security review Info I5)
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o700)
	if _, err := ReadSecret(sub); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("directory: %v", err)
	}
	big := filepath.Join(dir, "big")
	os.WriteFile(big, make([]byte, maxSecret+1), 0o600)
	if _, err := ReadSecret(big); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("big: %v", err)
	}
}

func TestBuildSkipsBrokenChannels(t *testing.T) {
	dir := t.TempDir()
	topic := filepath.Join(dir, "topic")
	os.WriteFile(topic, []byte("blackup-abc"), 0o600)
	c := DefaultConfig()
	c.Ntfy = NtfyConfig{Enabled: true, URL: "https://ntfy.sh", TopicFile: topic, Events: []Kind{KindAlarm}}
	c.Mail = MailConfig{Enabled: true, Host: "smtp.example.org", Port: 587, TLS: "starttls", User: "u", PasswordFile: filepath.Join(dir, "missing"),
		From: "blackup@example.org", To: []string{"alerts@example.org"}}
	c.Kuma = KumaConfig{Enabled: false, PushURLFile: "/nope", IntervalS: 600}
	routes, kuma, problems := Build(c, ReadSecret, nil, nil)
	if len(routes) != 1 || routes[0].Channel.Name() != "ntfy" || routes[0].Channel.(*Ntfy).Topic != "blackup-abc" || kuma != nil {
		t.Fatalf("%+v %v", routes, kuma)
	}
	if problems["mail"] == "" || len(problems) != 1 {
		t.Fatalf("%v", problems)
	}
}

func TestBuildAllChannelsAndBrokenOnes(t *testing.T) {
	dir := t.TempDir()
	w := func(name, s string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(s+"\n"), 0o600)
		return p
	}
	c := DefaultConfig()
	c.Ntfy = NtfyConfig{Enabled: true, URL: "https://ntfy.example.org", TopicFile: w("topic", "tp"), TokenFile: w("token", "tk"), Events: []Kind{KindAlarm}}
	c.Mail = MailConfig{Enabled: true, Host: "smtp.example.org", Port: 465, TLS: "tls", User: "u", PasswordFile: w("pw", "pass"),
		From: "blackup@example.org", To: []string{"alerts@example.org"}, Events: []Kind{KindRecovery}}
	c.Kuma = KumaConfig{Enabled: true, PushURLFile: w("kuma", "https://kuma.example.org/api/push/TOKEN"), IntervalS: 600}
	routes, kuma, problems := Build(c, ReadSecret, nil, nil)
	if len(problems) != 0 || len(routes) != 2 || kuma == nil || kuma.PushURL != "https://kuma.example.org/api/push/TOKEN" {
		t.Fatalf("%+v %v %v", routes, kuma, problems)
	}
	n := routes[0].Channel.(*Ntfy)
	m := routes[1].Channel.(*Mail)
	if n.Token != "tk" || n.URL != "https://ntfy.example.org" || routes[0].Kinds[0] != KindAlarm ||
		m.Password != "pass" || m.Port != 465 || m.TLS != "tls" || routes[1].Kinds[0] != KindRecovery {
		t.Fatalf("%+v %+v", n, m)
	}
	// a push URL over plain http (not to this machine) is refused, without
	// naming it (security review L1)
	c.Kuma.PushURLFile = w("kuma-http", "http://kuma.example.org/api/push/TOKEN")
	_, kuma, problems = Build(c, ReadSecret, nil, nil)
	if kuma != nil || !strings.Contains(problems["kuma"], "https") || strings.Contains(problems["kuma"], "TOKEN") {
		t.Fatalf("%v %v", kuma, problems)
	}
	// unreadable token and Kuma file: those channels are missing, with a reason
	c.Ntfy.TokenFile = filepath.Join(dir, "missing")
	c.Kuma.PushURLFile = filepath.Join(dir, "missing")
	routes, kuma, problems = Build(c, ReadSecret, nil, nil)
	if len(routes) != 1 || routes[0].Channel.Name() != "mail" || kuma != nil || problems["ntfy"] == "" || problems["kuma"] == "" {
		t.Fatalf("%+v %v %v", routes, kuma, problems)
	}
}
