package backup

import (
	"testing"
	"time"
)

func TestDecide(t *testing.T) {
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	ok := Status{State: StateOK, LastSuccess: ago(time.Hour), EnabledAt: ago(48 * time.Hour)}
	set := DefaultSettings // quiet 1m, max 6h
	cases := []struct {
		name string
		in   Input
		want Decision
	}{
		{"not member", Input{Enabled: true, Member: false, Status: ok}, Decision{Action: ActPause, State: StateDisabled, Reason: "not a member of the pool"}},
		{"disabled", Input{Enabled: false, Member: true, Status: ok}, Decision{Action: ActPause, State: StateDisabled, Reason: "backup disabled"}},
		{"no change", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(2 * time.Hour), Status: ok}, Decision{Action: ActWait, State: StateOK}},
		{"first backup runs at once", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(10 * time.Minute), Status: Status{EnabledAt: ago(time.Minute)}}, Decision{Action: ActRun}},
		{"quiet and complete", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(2 * time.Minute), Status: ok}, Decision{Action: ActRun}},
		{"not quiet yet", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(20 * time.Second), Status: ok}, Decision{Action: ActWait, Next: now.Add(40 * time.Second), State: StatePending}},
		{"quiet 0 is instant", Input{Enabled: true, Member: true, Complete: true, LastChange: now, Status: ok, Settings: set.With(Overrides{QuietS: ip(0)})}, Decision{Action: ActRun}},
		{"incomplete waits", Input{Enabled: true, Member: true, Complete: false, LastChange: ago(5 * time.Minute), Status: ok}, Decision{Action: ActWait, Next: ok.LastSuccess.Add(6 * time.Hour), State: StatePending}},
		{"overdue runs partial", Input{Enabled: true, Member: true, Complete: false, LastChange: ago(5 * time.Minute), Status: Status{State: StateOK, LastSuccess: ago(7 * time.Hour)}}, Decision{Action: ActRun, Partial: true}},
		{"overdue, complete but not quiet is not partial", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(10 * time.Second), Status: Status{State: StateOK, LastSuccess: ago(7 * time.Hour)}}, Decision{Action: ActRun}},
		{"overdue but quiet+complete is not partial", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(5 * time.Minute), Status: Status{State: StateOK, LastSuccess: ago(7 * time.Hour)}}, Decision{Action: ActRun}},
		{"failing waits for backoff", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(time.Hour), Status: Status{State: StateFailing, LastSuccess: ago(3 * time.Hour), NextAttempt: now.Add(5 * time.Minute)}}, Decision{Action: ActWait, Next: now.Add(5 * time.Minute), State: StateFailing}},
		{"failing retries after backoff", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(time.Hour), Status: Status{State: StateFailing, LastSuccess: ago(3 * time.Hour), NextAttempt: ago(time.Second)}}, Decision{Action: ActRun}},
		{"config error waits", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(time.Hour), Status: Status{State: StateConfigError}}, Decision{Action: ActWait, State: StateConfigError}},
		{"suspicious retries when changed", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(time.Hour), Status: Status{State: StateSuspicious, Suspicious: "empty", LastSuccess: ago(3 * time.Hour)}}, Decision{Action: ActRun}},
		{"failing retries after backoff without change", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(4 * time.Hour), Status: Status{State: StateFailing, LastSuccess: ago(3 * time.Hour), NextAttempt: ago(time.Second)}}, Decision{Action: ActRun}},
		{"failing exactly at NextAttempt retries", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(time.Hour), Status: Status{State: StateFailing, LastSuccess: ago(3 * time.Hour), NextAttempt: now}}, Decision{Action: ActRun}},
		{"failing past backoff, not quiet, shows failing", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(20 * time.Second), Status: Status{State: StateFailing, LastSuccess: ago(3 * time.Hour), NextAttempt: ago(time.Second)}}, Decision{Action: ActWait, Next: now.Add(40 * time.Second), State: StateFailing}},
		{"failing past backoff, overdue, incomplete runs partial", Input{Enabled: true, Member: true, Complete: false, LastChange: ago(4 * time.Hour), Status: Status{State: StateFailing, LastSuccess: ago(7 * time.Hour), NextAttempt: ago(time.Second)}}, Decision{Action: ActRun, Partial: true}},
		{"suspicious (empty guard) waits until NextAttempt despite pending changes", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(2 * time.Hour), Status: Status{State: StateSuspicious, Suspicious: "empty", LastSuccess: ago(3 * time.Hour), NextAttempt: now.Add(40 * time.Minute)}}, Decision{Action: ActWait, Next: now.Add(40 * time.Minute), State: StateSuspicious}},
		{"suspicious (empty guard) checks again at NextAttempt", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(2 * time.Hour), Status: Status{State: StateSuspicious, Suspicious: "empty", LastSuccess: ago(3 * time.Hour), NextAttempt: now}}, Decision{Action: ActRun}},
		{"suspicious (shrink hold) has no wait", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(2 * time.Minute), Status: Status{State: StateSuspicious, ShrinkHold: true, LastSuccess: ago(3 * time.Hour)}}, Decision{Action: ActRun}},
		{"suspicious not quiet shows suspicious", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(20 * time.Second), Status: Status{State: StateSuspicious, Suspicious: "empty", LastSuccess: ago(3 * time.Hour)}}, Decision{Action: ActWait, Next: now.Add(40 * time.Second), State: StateSuspicious}},
		{"pending without change shows ok", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(2 * time.Hour), Status: Status{State: StatePending, LastSuccess: ago(time.Hour)}}, Decision{Action: ActWait, State: StateOK}},
		{"new without change shows new", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(2 * time.Hour), Status: Status{LastSuccess: ago(time.Hour)}}, Decision{Action: ActWait, State: StateNew}},
		{"exactly at quiet runs", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(time.Minute), Status: ok}, Decision{Action: ActRun}},
		{"one nanosecond before quiet waits", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(time.Minute - time.Nanosecond), Status: ok}, Decision{Action: ActWait, Next: now.Add(time.Nanosecond), State: StatePending}},
		{"exactly at upper bound runs partial", Input{Enabled: true, Member: true, Complete: false, LastChange: ago(5 * time.Minute), Status: Status{State: StateOK, LastSuccess: ago(6 * time.Hour)}}, Decision{Action: ActRun, Partial: true}},
		{"one nanosecond before upper bound waits", Input{Enabled: true, Member: true, Complete: false, LastChange: ago(5 * time.Minute), Status: Status{State: StateOK, LastSuccess: ago(6*time.Hour - time.Nanosecond)}}, Decision{Action: ActWait, Next: now.Add(time.Nanosecond), State: StatePending}},
		{"quiet after upper bound: next is upper bound", Input{Enabled: true, Member: true, Complete: true, LastChange: now, Status: Status{State: StateOK, LastSuccess: ago(6*time.Hour - time.Minute)}, Settings: set.With(Overrides{QuietS: ip(600)})}, Decision{Action: ActWait, Next: now.Add(time.Minute), State: StatePending}},
		{"never succeeded, enabled long ago, incomplete runs partial", Input{Enabled: true, Member: true, Complete: false, LastChange: ago(5 * time.Minute), Status: Status{EnabledAt: ago(7 * time.Hour)}}, Decision{Action: ActRun, Partial: true}},
		{"uninitialised status, incomplete waits full interval", Input{Enabled: true, Member: true, Complete: false, LastChange: ago(5 * time.Minute)}, Decision{Action: ActWait, Next: now.Add(6 * time.Hour), State: StatePending}},
		{"uninitialised status, complete runs", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(5 * time.Minute)}, Decision{Action: ActRun}},
		{"suspicious stays without change", Input{Enabled: true, Member: true, Complete: true, LastChange: ago(4 * time.Hour), Status: Status{State: StateSuspicious, Suspicious: "empty", LastSuccess: ago(3 * time.Hour)}}, Decision{Action: ActWait, State: StateSuspicious}},
	}
	for _, c := range cases {
		c.in.Now = now
		if c.in.Settings == (Settings{}) {
			c.in.Settings = set
		}
		if got := Decide(c.in); got.Action != c.want.Action || got.Partial != c.want.Partial || !got.Next.Equal(c.want.Next) ||
			got.State != c.want.State || (c.want.Reason != "" && got.Reason != c.want.Reason) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{1: 5 * time.Minute, 2: 15 * time.Minute, 3: time.Hour, 9: time.Hour} {
		if got := Backoff(n); got != want {
			t.Errorf("Backoff(%d) = %v", n, got)
		}
	}
}

func TestDecideAfterResume(t *testing.T) {
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	in := Input{Now: now, Enabled: true, Member: true, LastChange: ago(5 * time.Minute), Settings: DefaultSettings, // max 6h
		Status: Status{State: StateOK, LastSuccess: ago(30 * time.Hour), EnabledAt: ago(90 * time.Hour)}}
	for _, tc := range []struct {
		name    string
		resumed time.Time
		status  Status
		want    Action
		next    time.Time
	}{
		{"never paused", time.Time{}, in.Status, ActRun, time.Time{}},
		{"resumed in the future (clock set back)", now.Add(24 * time.Hour), in.Status, ActRun, time.Time{}},
		{"just resumed, still catching up", ago(time.Minute), in.Status, ActWait, now.Add(6*time.Hour - time.Minute)},
		{"resumed long ago", ago(6 * time.Hour), in.Status, ActRun, time.Time{}},
		{"success after the resume", ago(8 * time.Hour), Status{State: StateOK, LastSuccess: ago(time.Hour)}, ActWait, ago(time.Hour).Add(6 * time.Hour)},
		{"never succeeded", ago(time.Minute), Status{EnabledAt: ago(90 * time.Hour)}, ActWait, now.Add(6*time.Hour - time.Minute)},
	} {
		i := in
		i.ResumedAt, i.Status = tc.resumed, tc.status
		if i.Status.LastSuccess.After(i.LastChange) {
			i.LastChange = now.Add(-30 * time.Minute)
		}
		if d := Decide(i); d.Action != tc.want || !d.Next.Equal(tc.next) || d.Partial != (tc.want == ActRun) {
			t.Errorf("%s: %+v", tc.name, d)
		}
	}
	// a complete and quiet pool does not wait for the upper bound
	in.Complete, in.ResumedAt = true, ago(time.Minute)
	if d := Decide(in); d.Action != ActRun || d.Partial {
		t.Errorf("complete: %+v", d)
	}
}
