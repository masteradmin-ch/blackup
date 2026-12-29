package backup

import "time"

// Action is what the manager does next for a pool.
type Action int

const (
	ActWait  Action = iota // check again at Decision.Next (zero: on the next change)
	ActRun                 // start a backup now (Decision.Partial: pool not complete)
	ActPause               // state DISABLED: nothing to check until membership or enabled changes
)

// Input is everything Decide looks at; LastChange is the newest change of
// the pool folder known to this device (daemon start and history gaps
// count as changes, spec §4.1), Complete whether Syncthing has everything.
type Input struct {
	Now        time.Time
	Enabled    bool
	Member     bool
	Complete   bool
	LastChange time.Time
	Status     Status
	Settings   Settings
	ResumedAt  time.Time // when the last pause of this device ended, zero: never
}

// Decision says what to do now. Next is when to look again (zero: on the
// next change); State is what `backup status` shows while nothing runs.
type Decision struct {
	Action  Action
	Partial bool
	Next    time.Time
	State   State
	Reason  string // short human-readable text, shown to the user (e.g. in `backup status`)
}

// Decide implements the rules of spec §4.1 and §5 (order: plan Task 53).
// A failed attempt (StateFailing) counts as pending work and is retried after
// its backoff even without a new change; a CONFIG ERROR waits for a config
// change or a manual run. A suspicious status waits for NextAttempt like a
// failing one: the runner sets it when the empty guard fires (no archive
// was made, so the pool would look "changed" on every tick); a shrink-hold
// status has no NextAttempt and is judged like a normal check.
//
// Decide must not be called while a run is active: Status.InRun and
// StateRunning are ignored here, the manager skips the pool during a run.
func Decide(in Input) Decision {
	st := in.Status
	switch {
	case !in.Member:
		return Decision{Action: ActPause, State: StateDisabled, Reason: "not a member of the pool"}
	case !in.Enabled:
		return Decision{Action: ActPause, State: StateDisabled, Reason: "backup disabled"}
	case st.State == StateConfigError:
		return Decision{Action: ActWait, State: StateConfigError, Reason: "configuration error"}
	case (st.State == StateFailing || st.State == StateSuspicious) && in.Now.Before(st.NextAttempt):
		return Decision{Action: ActWait, Next: st.NextAttempt, State: st.State, Reason: "waiting before the next attempt"}
	}
	idle := st.State
	if idle == StatePending || idle == StateRunning {
		idle = StateOK
	}
	base := st.LastSuccess
	if base.IsZero() {
		base = st.EnabledAt
	}
	if base.IsZero() {
		// Uninitialised status: count from now, so an incomplete pool
		// waits the full interval instead of getting a partial run at once.
		base = in.Now
	}
	// A pause is not time the pool was left without a backup: one still
	// catching up after it gets no partial archive at once.
	if in.ResumedAt.After(base) && !in.ResumedAt.After(in.Now) { // later: the clock was set back
		base = in.ResumedAt
	}
	changed := st.LastSuccess.IsZero() || st.State == StateFailing || in.LastChange.After(st.LastSuccess)
	if !changed {
		return Decision{Action: ActWait, State: idle}
	}
	quietAt := in.LastChange.Add(in.Settings.Quiet())
	if !in.Now.Before(quietAt) && in.Complete {
		return Decision{Action: ActRun}
	}
	overdueAt := base.Add(in.Settings.MaxInterval())
	if !in.Now.Before(overdueAt) {
		// Only an incomplete pool makes the archive partial; a complete
		// one that merely never got quiet is backed up as it is.
		return Decision{Action: ActRun, Partial: !in.Complete}
	}
	// Without a complete pool the quiet time alone triggers nothing, so
	// only the upper bound is a reason to look again.
	next := overdueAt
	if in.Complete && quietAt.Before(next) {
		next = quietAt
	}
	shown := StatePending
	if st.State == StateFailing || st.State == StateSuspicious {
		shown = st.State
	}
	return Decision{Action: ActWait, Next: next, State: shown, Reason: "waiting for quiet and complete sync"}
}

// Backoff is the wait after the n-th failure in a row (spec §5).
func Backoff(n int) time.Duration {
	switch {
	case n <= 1:
		return 5 * time.Minute
	case n == 2:
		return 15 * time.Minute
	}
	return time.Hour
}
