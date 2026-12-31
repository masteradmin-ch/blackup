package notify

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func alarm(title, text string) model.AlarmCondition {
	return model.AlarmCondition{Severity: model.SeverityAlarm, Title: title, Text: text, PoolID: "abcd2345abcd2345"}
}

func openTest(t *testing.T, dir string, c *clock, out Sender) *Center {
	t.Helper()
	newID = seqIDs()
	t.Cleanup(func() { newID = randomID })
	ce, err := OpenCenter(filepath.Join(dir, "alarms.jsonl"), c.Now, out, quiet())
	if err != nil {
		t.Fatal(err)
	}
	return ce
}

func TestCenterRaisesOnceUpdatesAndResolves(t *testing.T) {
	c, out := newClock(), &sink{}
	ce := openTest(t, t.TempDir(), c, out)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("Backup of p is failing", "a")})
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("Backup of p is failing", "b")})
	act := ce.Active()
	if len(act) != 1 || act[0].ID != "aaaa0001" || act[0].Text != "b" || !act[0].Raised.Equal(c.Now()) {
		t.Fatalf("%+v", act)
	}
	ce.Sync("disk:", nil) // other prefix: untouched
	if len(ce.Active()) != 1 {
		t.Fatal("other prefix resolved it")
	}
	c.Advance(time.Hour)
	ce.Sync("backup:", nil)
	if len(ce.Active()) != 0 {
		t.Fatal("not resolved")
	}
	if got := out.titles(); !slices.Equal(got, []string{"alarm:Backup of p is failing", "recovery:Resolved: Backup of p is failing"}) {
		t.Fatalf("%q", got)
	}
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("Backup of p is failing", "c")})
	if a := ce.Active(); len(a) != 1 || a[0].ID != "aaaa0002" {
		t.Fatalf("recurrence must be a new alarm: %+v", a)
	}
}

func TestCenterHintResolvesSilently(t *testing.T) {
	c, out := newClock(), &sink{}
	ce := openTest(t, t.TempDir(), c, out)
	ce.Sync("stale:", map[string]model.AlarmCondition{"stale:X": {Severity: model.SeverityHint, Title: "lap not seen for 14 days"}})
	ce.Sync("stale:", nil)
	if got := out.titles(); !slices.Equal(got, []string{"hint:lap not seen for 14 days"}) {
		t.Fatalf("%q", got)
	}
}

func TestCenterAckKeepsAlarmVisible(t *testing.T) {
	c, out := newClock(), &sink{}
	ce := openTest(t, t.TempDir(), c, out)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", ""), "backup:q:failing": alarm("B", "")})
	if ok, err := ce.Ack("nope"); ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := ce.Ack("aaaa"); err == nil {
		t.Fatal("ambiguous prefix accepted")
	}
	if ok, err := ce.Ack("aaaa0001"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	act := ce.Active()
	if len(act) != 2 || act[0].Acked.IsZero() || !act[1].Acked.IsZero() {
		t.Fatalf("%+v", act)
	}
	if n, _ := ce.AckAll(); n != 1 {
		t.Fatalf("AckAll = %d", n)
	}
}

func TestCenterRemindsOnlyUnacked(t *testing.T) {
	c, out := newClock(), &sink{}
	ce := openTest(t, t.TempDir(), c, out)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", ""), "backup:q:failing": alarm("B", "")})
	c.Advance(48 * time.Hour)
	ce.Tick()
	if len(out.titles()) != 2 {
		t.Fatal("reminders are off by default")
	}
	ce.SetRemind(24 * time.Hour)
	ce.Ack("aaaa0001")
	ce.Tick()
	ce.Tick()
	if got := out.titles(); !slices.Equal(got[2:], []string{"alarm:Reminder: B"}) {
		t.Fatalf("%q", got)
	}
}

func TestCenterPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	c, out := newClock(), &sink{}
	ce := openTest(t, dir, c, out)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "x")})
	ce.Ack("aaaa0001")
	ce2 := openTest(t, dir, c, out)
	act := ce2.Active()
	if len(act) != 1 || act[0].Acked.IsZero() || act[0].Text != "x" {
		t.Fatalf("%+v", act)
	}
	ce2.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "x")})
	if len(out.titles()) != 1 {
		t.Fatal("a restart must not report again")
	}
}

func TestCenterDropsOldResolvedAlarms(t *testing.T) {
	dir := t.TempDir()
	c, out := newClock(), &sink{}
	ce := openTest(t, dir, c, out)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("old", "")})
	ce.Sync("backup:", nil)
	c.Advance(400 * 24 * time.Hour)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("new", "")})
	ce2 := openTest(t, dir, c, out)
	if h := ce2.History(time.Time{}); len(h) != 1 || h[0].Title != "new" {
		t.Fatalf("%+v", h)
	}
	p := filepath.Join(dir, "alarms.jsonl")
	b, _ := os.ReadFile(p)
	if !strings.HasPrefix(string(b), `{"op":"snapshot"`) || strings.Contains(string(b), `"op":"raise"`) || strings.Contains(string(b), "old") {
		t.Fatalf("file was not compacted into snapshots:\n%s", b)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

func TestCenterOldest(t *testing.T) {
	c, out := newClock(), &sink{}
	ce := openTest(t, t.TempDir(), c, out)
	if _, ok := ce.Oldest(); ok {
		t.Fatal("none")
	}
	ce.Sync("stale:", map[string]model.AlarmCondition{"stale:x": {Severity: model.SeverityHint, Title: "h"}})
	c.Advance(time.Minute)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	if a, ok := ce.Oldest(); !ok || a.Title != "A" {
		t.Fatalf("hints never count: %+v", a)
	}
}

func TestCenterWriteErrorKeepsMemoryStateAndSkipsGarbage(t *testing.T) {
	dir := t.TempDir()
	c, out := newClock(), &sink{}
	newID = seqIDs()
	t.Cleanup(func() { newID = randomID })
	// The path's parent does not exist: every write fails, the state stays valid.
	ce, err := OpenCenter(filepath.Join(dir, "missing", "alarms.jsonl"), c.Now, out, quiet())
	if err != nil {
		t.Fatal(err)
	}
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	if len(ce.Active()) != 1 || len(out.titles()) != 1 {
		t.Fatalf("%+v %q", ce.Active(), out.titles())
	}
	// Unreadable lines are skipped on replay.
	p := filepath.Join(dir, "alarms.jsonl")
	if err := os.WriteFile(p, []byte("garbage\n{\"op\":\"raise\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ce2, err := OpenCenter(p, c.Now, out, quiet())
	if err != nil || len(ce2.History(time.Time{})) != 0 {
		t.Fatalf("err=%v history=%+v", err, ce2.History(time.Time{}))
	}
}

func TestCenterRemindPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	c, out := newClock(), &sink{}
	ce := openTest(t, dir, c, out)
	ce.SetRemind(24 * time.Hour)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	c.Advance(25 * time.Hour)
	ce.Tick()
	ce2 := openTest(t, dir, c, out)
	ce2.SetRemind(24 * time.Hour)
	ce2.Tick()
	if len(out.titles()) != 2 {
		t.Fatalf("reminder repeated after restart: %q", out.titles())
	}
}

func TestCenterFileModeAfterAppends(t *testing.T) {
	dir := t.TempDir()
	c := newClock()
	ce := openTest(t, dir, c, &sink{})
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	if fi, err := os.Stat(filepath.Join(dir, "alarms.jsonl")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi, err)
	}
}

func TestCenterAckOfResolvedAlarmIsFalse(t *testing.T) {
	c := newClock()
	ce := openTest(t, t.TempDir(), c, &sink{})
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	ce.Sync("backup:", nil)
	if ok, err := ce.Ack("aaaa0001"); ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestCenterResolvesInKeyOrderAndNormalizesSeverity(t *testing.T) {
	c, out := newClock(), &sink{}
	ce := openTest(t, t.TempDir(), c, out)
	odd := model.AlarmCondition{Severity: "weird", Title: "Z"}
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:c": alarm("C", ""), "backup:a": alarm("A", ""), "backup:b": odd})
	ce.Sync("backup:", nil)
	want := []string{"alarm:A", "alarm:Z", "alarm:C", "recovery:Resolved: A", "recovery:Resolved: Z", "recovery:Resolved: C"}
	if got := out.titles(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	if a := ce.History(time.Time{}); a[0].Severity != model.SeverityAlarm {
		t.Fatalf("severity not normalized: %+v", a)
	}
}

func TestCenterAppendsAfterPartialLastLine(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "alarms.jsonl")
	if err := os.WriteFile(p, []byte(`{"op":"raise","alar`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, out := newClock(), &sink{}
	ce := openTest(t, dir, c, out)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	ce2 := openTest(t, dir, c, out)
	if len(ce2.Active()) != 1 {
		t.Fatalf("record glued to the partial line was lost: %+v", ce2.Active())
	}
}

func TestCenterCompactionFailureIsNotFatal(t *testing.T) {
	dir := t.TempDir()
	c, out := newClock(), &sink{}
	ce := openTest(t, dir, c, out)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("old", "")})
	ce.Sync("backup:", nil)
	c.Advance(400 * 24 * time.Hour)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil { // running as root: cannot provoke the failure
		f.Close()
		t.Skip("directory is writable despite chmod")
	}
	ce2, err := OpenCenter(filepath.Join(dir, "alarms.jsonl"), c.Now, out, quiet())
	if err != nil || ce2 == nil {
		t.Fatalf("compaction failure must not stop the start: %v", err)
	}
}

// wire returns a Center plus a real Outbox with one channel, wired as the service does.
func wire(t *testing.T, dir string, c *clock, ch *sink) (*Center, *Outbox) {
	t.Helper()
	ob := NewOutbox(c.Now, quiet())
	ob.SetRoutes([]Route{{Channel: ch}})
	ce := openTest(t, dir, c, ob)
	ob.SetOnDelivered(ce.Notified)
	ce.Resend(ob)
	return ce, ob
}

func TestCenterRestartResendsUndeliveredExactlyOnce(t *testing.T) {
	dir := t.TempDir()
	c, mail := newClock(), &sink{name: "mail", fail: true}
	ce, ob := wire(t, dir, c, mail)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "x")})
	ob.Flush(context.Background()) // mail is down: nothing delivered
	mail.fail = false

	_, ob2 := wire(t, dir, c, mail) // restart
	ob2.Flush(context.Background())
	if got := mail.titles(); !slices.Equal(got, []string{"alarm:A"}) {
		t.Fatalf("pending message must be re-sent once: %q", got)
	}
	_, ob3 := wire(t, dir, c, mail) // restart after delivery
	ob3.Flush(context.Background())
	if got := mail.titles(); len(got) != 1 {
		t.Fatalf("delivered message was repeated: %q", got)
	}
}

func TestCenterRestartResendsRecoveryAndSkipsOldAndOtherChannels(t *testing.T) {
	dir := t.TempDir()
	c, mail := newClock(), &sink{name: "mail"}
	ce, ob := wire(t, dir, c, mail)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	ob.Flush(context.Background()) // raise delivered
	mail.fail = true
	ce.Sync("backup:", nil)
	ob.Flush(context.Background()) // recovery fails
	mail.fail = false

	_, ob2 := wire(t, dir, c, mail)
	ob2.Flush(context.Background())
	if got := mail.titles(); !slices.Equal(got, []string{"alarm:A", "recovery:Resolved: A"}) {
		t.Fatalf("%q", got)
	}

	// A message older than 24h is not re-sent.
	dir2 := t.TempDir()
	ce, _ = wire(t, dir2, c, &sink{name: "mail", fail: true})
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	c.Advance(25 * time.Hour)
	fresh := &sink{name: "mail"}
	_, ob2 = wire(t, dir2, c, fresh)
	ob2.Flush(context.Background())
	if len(fresh.titles()) != 0 {
		t.Fatalf("stale message re-sent: %q", fresh.titles())
	}

	// A channel that did get the message is not sent it again, another one still is.
	dir3 := t.TempDir()
	ntfy, mail2 := &sink{name: "ntfy"}, &sink{name: "mail", fail: true}
	ob = NewOutbox(c.Now, quiet())
	ob.SetRoutes([]Route{{Channel: ntfy}, {Channel: mail2}})
	ce = openTest(t, dir3, c, ob)
	ob.SetOnDelivered(ce.Notified)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "")})
	ob.Flush(context.Background())
	mail2.fail = false
	ob2 = NewOutbox(c.Now, quiet())
	ob2.SetRoutes([]Route{{Channel: ntfy}, {Channel: mail2}})
	ce2 := openTest(t, dir3, c, ob2)
	ob2.SetOnDelivered(ce2.Notified)
	ce2.Resend(ob2)
	ob2.Flush(context.Background())
	if len(ntfy.titles()) != 1 || len(mail2.titles()) != 1 {
		t.Fatalf("ntfy %q mail %q", ntfy.titles(), mail2.titles())
	}
}

func TestCenterCompactionKeepsDeliveryRecords(t *testing.T) {
	dir := t.TempDir()
	c, mail := newClock(), &sink{name: "mail"}
	ce, ob := wire(t, dir, c, mail)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("old", "")})
	ce.Sync("backup:", nil)
	ob.Flush(context.Background())
	c.Advance(400 * 24 * time.Hour)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:q:failing": alarm("new", "")})
	ob.Flush(context.Background())
	n := len(mail.titles())
	_, ob2 := wire(t, dir, c, mail) // compacts on open
	ob2.Flush(context.Background())
	if len(mail.titles()) != n {
		t.Fatalf("compaction lost the delivery record: %q", mail.titles())
	}
}

func TestCenterLastCheck(t *testing.T) {
	c := newClock()
	ce := openTest(t, t.TempDir(), c, &sink{})
	if !ce.LastCheck("backup:p:failing").IsZero() {
		t.Fatal("never checked")
	}
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": alarm("A", "x")})
	c.Advance(time.Minute)
	ce.Sync("disk:", nil)
	if got := ce.LastCheck("backup:p:failing"); !got.Equal(c.Now().Add(-time.Minute)) {
		t.Fatal(got)
	}
	if got := ce.LastCheck("disk:fs"); !got.Equal(c.Now()) {
		t.Fatal(got)
	}
}

// G13: the start of a problem is kept apart from the text, survives a
// restart, and a changed start updates the alarm without a new report.
func TestCenterKeepsSince(t *testing.T) {
	dir := t.TempDir()
	c, out := newClock(), &sink{}
	ce := openTest(t, dir, c, out)
	since := time.Date(2026, 10, 9, 10, 30, 0, 0, time.UTC)
	cond := alarm("Backup of p is failing", "borg: connection closed")
	cond.Since = since
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": cond})
	if a := ce.Active(); len(a) != 1 || !a[0].Since.Equal(since) || a[0].Text != "borg: connection closed" {
		t.Fatalf("%+v", a)
	}
	cond.Since = since.Add(-time.Hour)
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": cond})
	ce2 := openTest(t, dir, c, out)
	if a := ce2.Active(); len(a) != 1 || a[0].ID != "aaaa0001" || !a[0].Since.Equal(since.Add(-time.Hour)) {
		t.Fatalf("%+v", a)
	}
	if len(out.titles()) != 1 {
		t.Fatalf("a new start must not report again: %q", out.titles())
	}
}

// An alarm written before G13 has the start in its text and no Since; the
// next check moves it into the field (one update, no new report).
func TestCenterUpgradesAlarmFromBeforeSince(t *testing.T) {
	dir := t.TempDir()
	old := `{"op":"raise","alarm":{"id":"aaaa0001","key":"backup:p:failing","severity":"alarm","title":"Backup of p is failing","text":"since 2026-10-09T10:30:00Z: borg: connection closed","pool_id":"abcd2345abcd2345","raised":"2026-10-09T11:00:00Z"}}` + "\n" +
		`{"op":"update","id":"aaaa0001","text":"since 2026-10-09T10:30:00Z: borg: connection closed!"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "alarms.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, out := newClock(), &sink{}
	ce := openTest(t, dir, c, out)
	if a := ce.Active(); len(a) != 1 || !a[0].Since.IsZero() || !strings.HasSuffix(a[0].Text, "closed!") {
		t.Fatalf("%+v", a)
	}
	since := time.Date(2026, 10, 9, 10, 30, 0, 0, time.UTC)
	cond := alarm("Backup of p is failing", "borg: connection closed")
	cond.Since = since
	ce.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": cond})
	ce2 := openTest(t, dir, c, out)
	if a := ce2.Active(); len(a) != 1 || a[0].ID != "aaaa0001" || !a[0].Since.Equal(since) || a[0].Text != "borg: connection closed" {
		t.Fatalf("%+v", a)
	}
	if len(out.titles()) != 0 {
		t.Fatalf("the upgrade must not report: %q", out.titles())
	}
	// exactly one update: the same check again writes nothing
	lines := func() int {
		b, err := os.ReadFile(filepath.Join(dir, "alarms.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}
	if n := lines(); n != 3 {
		t.Fatalf("%d lines, want the 2 old ones and 1 update", n)
	}
	ce2.Sync("backup:", map[string]model.AlarmCondition{"backup:p:failing": cond})
	if n := lines(); n != 3 {
		t.Fatalf("a second identical check wrote %d lines", n-3)
	}
}

// G13: mail (the only channel that sends Text) names the start in UTC with
// the zone spelled out, whatever the daemon's time zone; ntfy keeps title
// and time only.
func TestMessageNamesSinceInUTC(t *testing.T) {
	zurich := time.FixedZone("CEST", 2*60*60)
	a := &Alarm{ID: "aaaa0001", Severity: model.SeverityAlarm, Title: "Backup of p is failing", Text: "borg: connection closed",
		Since: time.Date(2026, 10, 14, 17, 1, 9, 0, zurich), Raised: time.Date(2026, 10, 14, 21, 2, 0, 0, time.UTC)}
	for _, ev := range []string{eventRaised, eventReminded, eventResolved} {
		m, ok := message(a, ev)
		if !ok || m.Text != "since 2026-10-14 15:01 UTC: borg: connection closed" {
			t.Fatalf("%s: %+v", ev, m)
		}
	}
	a.Since = time.Time{}
	if m, _ := message(a, eventRaised); m.Text != "borg: connection closed" {
		t.Fatalf("without a start the text stays as it is: %+v", m)
	}
	a.Text, a.Since = "", time.Date(2026, 10, 14, 15, 1, 0, 0, time.UTC)
	if m, _ := message(a, eventRaised); m.Text != "since 2026-10-14 15:01 UTC" {
		t.Fatalf("%+v", m)
	}
}

// The condition an alarm stands for, as a checker that keeps it reports it.
func TestAlarmCondition(t *testing.T) {
	since := time.Date(2026, 10, 9, 10, 30, 0, 0, time.UTC)
	a := Alarm{ID: "x", Key: "disk:fs", Severity: model.SeverityHint, Title: "T", Text: "x", PoolID: "p", Since: since, Raised: since.Add(time.Hour), Code: "c", Args: map[string]string{"a": "b"}}
	if c := a.Condition(); !reflect.DeepEqual(c, model.AlarmCondition{Severity: model.SeverityHint, Title: "T", Text: "x", PoolID: "p", Since: since, Code: "c", Args: map[string]string{"a": "b"}}) {
		t.Fatalf("%+v", c)
	}
}
