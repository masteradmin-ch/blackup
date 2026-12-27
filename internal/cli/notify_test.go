package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestNotifyStatusAndStatusShowAlarms(t *testing.T) {
	_, out, _ := run(t, &fake{}, "notify", "status")
	for _, want := range []string{"ntfy", "mail", "kuma", "a1b2c3d4", "Backup of projects is failing", "blackup notify ack",
		"NEW", "2026-10-09 03:10", "2026-10-09 12:05", "ssh: connect to host timed out", "502 Bad Gateway", "lap", "14 days"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	_, out, _ = run(t, &fake{}, "status")
	if !strings.Contains(out, "Alarms") || !strings.Contains(out, "Backup of projects is failing") || !strings.Contains(out, "NEW") {
		t.Fatalf("status must list unresolved alarms:\n%s", out)
	}
}

func TestStatusWithoutAlarms(t *testing.T) {
	_, out, _ := run(t, &fake{noAlarms: true}, "status")
	if strings.Contains(out, "Alarms") {
		t.Fatalf("no alarm section without alarms:\n%s", out)
	}
	// an older daemon without the notify API: status works as before
	code, out, errOut := run(t, &fake{notifyStatusErr: model.Errorf(model.KindNotFound, "notifications are not available")}, "status")
	if code != 0 || strings.Contains(out, "Alarms") || errOut != "" {
		t.Fatalf("%d %q\n%s", code, errOut, out)
	}
	_, out, _ = run(t, &fake{}, "status", "--json")
	if strings.Contains(out, "alarm") {
		t.Fatalf("status --json is unchanged:\n%s", out)
	}
}

func TestNotifyStatusShowsConfigError(t *testing.T) {
	_, out, _ := run(t, &fake{configError: "notify.json is invalid: boom\x1b[2J"}, "notify", "status")
	if !strings.Contains(out, `"notify.json is invalid: boom\x1b[2J"`) {
		t.Fatalf("%s", out)
	}
	_, out, _ = run(t, &fake{noAlarms: true}, "notify", "status")
	if !strings.Contains(out, "No unresolved alarms.") {
		t.Fatalf("%s", out)
	}
}

func TestNotifyJSONListsAreNeverNull(t *testing.T) {
	for _, args := range [][]string{{"notify", "status", "--json"}, {"notify", "history", "--json"}, {"notify", "test", "--json"}} {
		_, out, _ := run(t, &fake{nilLists: true}, args...)
		if strings.Contains(out, "null") || out == "" {
			t.Errorf("%v:\n%s", args, out)
		}
	}
	_, out, _ := run(t, &fake{}, "notify", "status", "--json")
	var v model.NotifyStatusView
	if err := json.Unmarshal([]byte(out), &v); err != nil || len(v.Alarms) != 1 || v.Alarms[0].ID != "a1b2c3d4" {
		t.Fatalf("%v %s", err, out)
	}
}

func TestNotifySetFlags(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "notify", "set", "ntfy", "--generate-topic", "--events", "alarm,recovery")
	if code != 0 || f.calls[0] != "NotifySet:ntfy" || !strings.Contains(out, "blackup-xyz") || !strings.Contains(out, "Subscribe") {
		t.Fatalf("%d %v\n%s", code, f.calls, out)
	}
	if !strings.Contains(out, "server https://ntfy.sh)") || strings.Count(out, "blackup-xyz") != 1 {
		t.Fatalf("server hint, topic once:\n%s", out)
	}
	if r := f.lastSet; !r.GenerateTopic || strings.Join(r.Events, ",") != "alarm,recovery" || r.URL != nil || r.Port != nil || r.TLS != nil {
		t.Fatalf("%+v", r)
	}
	if code, _, _ := run(t, &fake{}, "notify", "set", "ntfy", "--generate-topic", "--topic-file", "/x"); code != 2 {
		t.Fatal("--generate-topic and --topic-file exclude each other")
	}
	f = &fake{}
	run(t, f, "notify", "set", "--alarm-after", "2h", "--disk-min-free", "15%", "--remind", "off")
	if f.calls[0] != "NotifySet:" || *f.lastSet.AlarmAfterS != 7200 || *f.lastSet.DiskMinFreePct != 15 || *f.lastSet.RemindS != 0 {
		t.Fatal(f.calls, f.lastSet)
	}
	f = &fake{}
	run(t, f, "notify", "set", "mail", "--host", "smtp.example.org", "--port", "465", "--tls", "tls", "--to", "alerts@example.org", "--to", "b@example.org")
	if r := f.lastSet; *r.Host != "smtp.example.org" || *r.Port != 465 || *r.TLS != "tls" || len(r.To) != 2 {
		t.Fatalf("%+v", r)
	}
	f = &fake{}
	run(t, f, "notify", "enable", "mail")
	if r := f.lastSet; r.Channel != "mail" || r.Enabled == nil || !*r.Enabled {
		t.Fatalf("%+v", r)
	}
	run(t, f, "notify", "stale", "lap", "14d")
	if r := f.lastSet; r.Device != "lap" || *r.StaleS != 14*86400 {
		t.Fatalf("%+v", r)
	}
	run(t, f, "notify", "stale", "lap", "off")
	if *f.lastSet.StaleS != 0 {
		t.Fatal(f.lastSet)
	}
	run(t, f, "notify", "disable", "kuma")
	if r := f.lastSet; r.Channel != "kuma" || *r.Enabled {
		t.Fatalf("%+v", r)
	}
	if f.calls[0] != "NotifySet:mail" || f.calls[1] != "NotifySet:stale" || f.calls[2] != "NotifySet:stale" || f.calls[3] != "NotifySet:kuma" {
		t.Fatal(f.calls)
	}
	for _, args := range [][]string{
		{"notify", "set", "ntfy"}, // nothing to set
		{"notify", "set", "--disk-min-free", "much"},
		{"notify", "set", "--alarm-after", "soon"},
		{"notify", "stale", "lap", "later"},
		{"notify", "enable"},
		{"notify", "enable", "stale"},
		{"notify", "disable", "pigeon"},
	} {
		f := &fake{}
		if code, _, _ := run(t, f, args...); code != 2 || len(f.calls) != 0 {
			t.Errorf("%v: %d %v", args, code, f.calls)
		}
	}
}

// F10: the server hint must not assume ntfy is the first channel listed.
func TestNotifySetTopicWithoutNtfyChannel(t *testing.T) {
	code, out, _ := run(t, &fake{noChannels: true}, "notify", "set", "ntfy", "--generate-topic")
	if code != 0 || !strings.Contains(out, "ntfy topic: blackup-xyz") || strings.Contains(out, "server") {
		t.Fatalf("%d\n%s", code, out)
	}
}

func TestNotifySetChecksSecretFiles(t *testing.T) {
	dir := t.TempDir()
	open, closed := filepath.Join(dir, "open"), filepath.Join(dir, "closed")
	os.WriteFile(open, []byte("x"), 0o640)
	os.WriteFile(closed, []byte("x"), 0o600)
	for _, flag := range []string{"--password-file", "--token-file", "--push-url-file", "--topic-file"} {
		ch := map[string]string{"--password-file": "mail", "--token-file": "ntfy", "--push-url-file": "kuma", "--topic-file": "ntfy"}[flag]
		f := &fake{}
		code, _, errOut := run(t, f, "notify", "set", ch, flag, open)
		if code != 2 || len(f.calls) != 0 || !strings.Contains(errOut, "chmod 600") {
			t.Errorf("%s: %d %v %s", flag, code, f.calls, errOut)
		}
		f = &fake{}
		if code, _, _ := run(t, f, "notify", "set", ch, flag, filepath.Join(dir, "missing")); code != 2 || len(f.calls) != 0 {
			t.Errorf("%s missing: %d", flag, code)
		}
	}
	// a relative path is made absolute: the daemon runs elsewhere
	wd, _ := os.Getwd()
	t.Chdir(dir)
	defer os.Chdir(wd)
	f := &fake{}
	if code, _, errOut := run(t, f, "notify", "set", "mail", "--password-file", "closed"); code != 0 || *f.lastSet.PasswordFile != closed {
		t.Fatalf("%d %s %+v", code, errOut, f.lastSet)
	}
}

func TestNotifyHistory(t *testing.T) {
	f := &fake{}
	code, out, _ := run(t, f, "notify", "history", "--since", "2026-10-01T00:00:00Z")
	if code != 0 || f.calls[0] != "NotifyHistory:2026-10-01T00:00:00Z" || !strings.Contains(out, "2026-10-09 04:00") || !strings.Contains(out, "Backup of projects is failing") {
		t.Fatalf("%d %v\n%s", code, f.calls, out)
	}
	f = &fake{}
	run(t, f, "notify", "history", "--since", "30d")
	since, _ := time.Parse(time.RFC3339, strings.TrimPrefix(f.calls[0], "NotifyHistory:"))
	if d := time.Since(since); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatal(f.calls)
	}
	f = &fake{}
	run(t, f, "notify", "history")
	if f.calls[0] != "NotifyHistory:0001-01-01T00:00:00Z" {
		t.Fatal(f.calls)
	}
	if code, _, _ := run(t, &fake{}, "notify", "history", "--since", "whenever"); code != 2 {
		t.Fatal(code)
	}
}

func TestNotifyAckAndTest(t *testing.T) {
	f := &fake{}
	run(t, f, "notify", "ack", "a1b2")
	_, out, _ := run(t, f, "notify", "ack", "--all")
	if f.calls[0] != "NotifyAck:a1b2:false" || f.calls[1] != "NotifyAck::true" || !strings.Contains(out, "2 alarm(s) marked as read") {
		t.Fatal(f.calls, out)
	}
	if code, _, _ := run(t, &fake{}, "notify", "ack"); code != 2 {
		t.Fatal("ack needs an id or --all")
	}
	if code, _, _ := run(t, &fake{}, "notify", "ack", "a1b2", "--all"); code != 2 {
		t.Fatal("not both")
	}
	code, out, errOut := run(t, &fake{}, "notify", "test")
	if code != 1 || !strings.Contains(out, "ntfy: ok") || !strings.Contains(out, "mail: FAILED (dial tcp: timeout)") || !strings.Contains(errOut, "some channels failed") {
		t.Fatalf("%d\n%s", code, out)
	}
	f = &fake{testResults: []model.ChannelTestResult{{Channel: "kuma", OK: true}}}
	if code, out, _ := run(t, f, "notify", "test", "kuma"); code != 0 || f.calls[0] != "NotifyTest:kuma" || !strings.Contains(out, "kuma: ok") {
		t.Fatalf("%d %v\n%s", code, f.calls, out)
	}
	if _, out, _ := run(t, &fake{testResults: []model.ChannelTestResult{}}, "notify", "test"); !strings.Contains(out, "No channel is enabled.") {
		t.Fatal(out)
	}
}

func TestNotifyStatusShowsWaitingAndDropped(t *testing.T) {
	var buf strings.Builder
	printNotifyStatus(&buf, model.NotifyStatusView{Channels: []model.ChannelView{{Name: "mail", Enabled: true, Target: "t", Pending: 2, Dropped: 3}}})
	if !strings.Contains(buf.String(), "(2 waiting, 3 dropped)") {
		t.Fatal(buf.String())
	}
}

// G13: the start of a problem is shown in local time before the text.
func TestPrintAlarmsShowsSinceInLocalTime(t *testing.T) {
	since := time.Date(2026, 10, 14, 15, 1, 9, 0, time.UTC)
	var buf strings.Builder
	printAlarms(&buf, []model.AlarmView{
		{ID: "a1", Severity: model.SeverityAlarm, Title: "Backup of p is failing", Text: "borg: connection closed", Raised: since, Since: &since},
		{ID: "b2", Severity: model.SeverityAlarm, Title: "Low disk", Text: "5% free", Raised: since},
		{ID: "c3", Severity: model.SeverityAlarm, Title: "No text", Raised: since, Since: &since},
	})
	out := buf.String()
	for _, want := range []string{"  a1: since " + localMinute(since) + ": borg: connection closed\n", "  b2: 5% free\n", "  c3: since " + localMinute(since) + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
}
