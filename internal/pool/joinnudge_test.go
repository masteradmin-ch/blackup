package pool

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/syncthing/stfake"
)

// acceptedButSilent sets up a joiner whose inviting member a accepted it
// (a offers the data folder and is connected) while nothing of the control
// folder arrived: the state Syncthing 2.1.3 leaves a joiner in when the
// member restarted the control folder before accepting it.
func acceptedButSilent(t *testing.T) (*env, string, string, []byte) {
	t.Helper()
	e, id, a, secret := joinerEnv(t)
	tick(t, e)
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	e.fake.PendingFld[DataFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{a: {Label: "proj"}}}
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	return e, id, a, secret
}

func TestTickNudgesAcceptedJoinWhoseControlFolderStaysEmpty(t *testing.T) {
	e, id, a, _ := acceptedButSilent(t)
	buf := captureLog(e)
	tick(t, e) // acceptance seen
	e.clock.Advance(joinNudgeAfter - time.Second)
	from := len(e.fake.Calls)
	tick(t, e)
	if n := countCalls(e.fake.Calls[from:], "PutFolder"); n != 0 {
		t.Fatalf("nudged before joinNudgeAfter: %d PutFolder calls", n)
	}

	e.clock.Advance(time.Second)
	from = len(e.fake.Calls)
	tick(t, e)
	if n := countCalls(e.fake.Calls[from:], "PutFolder"); n != 2 {
		t.Fatalf("PutFolder calls = %d, want 2 (pause, resume of the control folder)", n)
	}
	ctl := e.fake.FoldersM[CtlFolderID(id)]
	if ctl.Paused || !sharedWithDev(ctl, a) {
		t.Fatalf("control folder after the nudge = %+v, want running and shared with %s", ctl, a)
	}

	// still stuck: nudged again after twice joinNudgeAfter, not before
	from = len(e.fake.Calls)
	tick(t, e)
	e.clock.Advance(2*joinNudgeAfter - time.Second)
	tick(t, e)
	if n := countCalls(e.fake.Calls[from:], "PutFolder"); n != 0 {
		t.Fatalf("nudged again too early: %d PutFolder calls", n)
	}
	e.clock.Advance(time.Second)
	from = len(e.fake.Calls)
	tick(t, e)
	if n := countCalls(e.fake.Calls[from:], "PutFolder"); n != 2 {
		t.Fatalf("second nudge: PutFolder calls = %d, want 2", n)
	}
	// one log line per stuck period, repeats at Debug (spec §12r)
	if n := strings.Count(buf.String(), joinNudgeMsg); n != 1 {
		t.Fatalf("nudge logged %d times, want 1:\n%s", n, buf)
	}

	// the member stops offering (signal gone): a later stuck period is
	// logged again
	delete(e.fake.PendingFld, DataFolderID(id))
	tick(t, e)
	e.fake.PendingFld[DataFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{a: {Label: "proj"}}}
	tick(t, e)
	e.clock.Advance(joinNudgeAfter) // back to the first wait
	tick(t, e)
	if n := strings.Count(buf.String(), joinNudgeMsg); n != 2 {
		t.Fatalf("nudge logged %d times after a new stuck period, want 2:\n%s", n, buf)
	}
}

func TestTickDoesNotNudgeJoinWhenNotStuck(t *testing.T) {
	for name, setup := range map[string]func(e *env, id, a string){
		"control folder arriving": func(e *env, id, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing", GlobalFiles: 2, NeedFiles: 2}
		},
		"member not connected": func(e *env, _, a string) {
			e.fake.Conns[a] = syncthing.Connection{}
		},
		"data folder not offered (not accepted yet)": func(e *env, id, _ string) {
			delete(e.fake.PendingFld, DataFolderID(id))
		},
		"data folder offered by a non-inviting device": func(e *env, id, _ string) {
			other := testDevice(9)
			e.fake.Conns[other] = syncthing.Connection{Connected: true}
			e.fake.PendingFld[DataFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{other: {Label: "proj"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, id, a, _ := acceptedButSilent(t)
			setup(e, id, a)
			tick(t, e)
			e.clock.Advance(2 * joinNudgeAfter)
			from := len(e.fake.Calls)
			tick(t, e)
			if n := countCalls(e.fake.Calls[from:], "PutFolder"); n != 0 {
				t.Fatalf("PutFolder calls = %d, want none", n)
			}
		})
	}
}

// Once the pool log arrives the joiner becomes a member and the nudge state
// is gone.
func TestTickJoinNudgeStateClearedOnMembership(t *testing.T) {
	e, id, a, secret := acceptedButSilent(t)
	tick(t, e)
	if _, ok := e.m.joinNudges[id]; !ok {
		t.Fatal("acceptance not tracked")
	}
	acceptedBy(t, e, id, a, secret)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusMember {
		t.Fatalf("status = %s", p.Status)
	}
	if _, ok := e.m.joinNudges[id]; ok {
		t.Fatal("nudge state kept after joining")
	}
}

// nudgeTimes ticks once a second for d and returns the offsets (from the
// start) of the ticks that nudged.
func nudgeTimes(t *testing.T, e *env, d time.Duration) []time.Duration {
	t.Helper()
	var out []time.Duration
	for at := time.Duration(0); at <= d; at += time.Second {
		from := len(e.fake.Calls)
		tick(t, e)
		if countCalls(e.fake.Calls[from:], "PutFolder") > 0 {
			out = append(out, at)
		}
		e.clock.Advance(time.Second)
	}
	return out
}

// Repeated nudges back off (10 s, 20 s, 40 s, ... up to joinNudgeMaxWait),
// and the backoff starts over once the stuck signal ends.
func TestTickJoinNudgeBacksOff(t *testing.T) {
	e, id, a, _ := acceptedButSilent(t)
	got := nudgeTimes(t, e, 50*time.Minute)
	want := []time.Duration{10 * time.Second}
	for wait := 2 * joinNudgeAfter; want[len(want)-1]+min(wait, joinNudgeMaxWait) <= 50*time.Minute; wait *= 2 {
		want = append(want, want[len(want)-1]+min(wait, joinNudgeMaxWait))
	}
	if len(got) != len(want) {
		t.Fatalf("nudged at %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("nudged at %v, want %v", got, want)
		}
	}
	if gap := got[len(got)-1] - got[len(got)-2]; gap != joinNudgeMaxWait {
		t.Fatalf("last gap = %v, want the cap %v", gap, joinNudgeMaxWait)
	}

	delete(e.fake.PendingFld, DataFolderID(id))
	tick(t, e)
	e.fake.PendingFld[DataFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{a: {Label: "proj"}}}
	if got := nudgeTimes(t, e, 30*time.Second); len(got) != 2 || got[0] != joinNudgeAfter || got[1] != 3*joinNudgeAfter {
		t.Fatalf("after the signal came back nudged at %v, want [10s 30s]", got)
	}
}

func TestTickDoesNotNudgeJoinWithoutControlFolderStatus(t *testing.T) {
	e, id, _, _ := acceptedButSilent(t)
	tick(t, e)
	e.clock.Advance(joinNudgeAfter)
	e.fake.Fail["FolderStatus"] = errors.New("boom")
	from := len(e.fake.Calls)
	tick(t, e)
	if n := countCalls(e.fake.Calls[from:], "PutFolder"); n != 0 {
		t.Fatalf("PutFolder calls = %d, want none", n)
	}
	if ctl := e.fake.FoldersM[CtlFolderID(id)]; ctl.Paused {
		t.Fatal("control folder paused")
	}
}

func TestNudgeJoinIgnoresOfferFromSelf(t *testing.T) {
	e, id, _, _ := acceptedButSilent(t)
	self := e.m.d.Self
	p, _ := e.store.Get(id)
	pending := map[string]syncthing.PendingFolder{DataFolderID(id): {OfferedBy: map[string]syncthing.PendingFolderOffer{self: {Label: "proj"}}}}
	conns := map[string]syncthing.Connection{self: {Connected: true}}
	from := len(e.fake.Calls)
	for range 3 {
		e.m.nudgeJoin(context.Background(), p, []string{self}, pending, conns, e.clock.Now())
		e.clock.Advance(joinNudgeAfter)
	}
	if n := countCalls(e.fake.Calls[from:], "PutFolder"); n != 0 {
		t.Fatalf("PutFolder calls = %d, want none", n)
	}
}

// failResume fails the resume step of a nudge once: the control folder is
// left paused by nudgeJoin.
type failResume struct {
	*stfake.Fake
	folder string
	armed  bool
}

func (f *failResume) PutFolder(ctx context.Context, fl syncthing.Folder) error {
	if f.armed && fl.ID == f.folder && !fl.Paused {
		f.armed = false
		return errors.New("boom")
	}
	return f.Fake.PutFolder(ctx, fl)
}

// A nudge that fails half-way logs one warning, and Reconcile resumes the
// control folder in the same Tick.
func TestTickFailedJoinNudgeLeavesControlFolderRunning(t *testing.T) {
	e, id, _, _ := acceptedButSilent(t)
	buf := captureLog(e)
	e.m.d.API = &failResume{Fake: e.fake, folder: CtlFolderID(id), armed: true}
	tick(t, e)
	e.clock.Advance(joinNudgeAfter)
	tick(t, e)
	if n := strings.Count(buf.String(), "cannot announce the join again"); n != 1 {
		t.Fatalf("warning logged %d times:\n%s", n, buf)
	}
	if ctl := e.fake.FoldersM[CtlFolderID(id)]; ctl.Paused {
		t.Fatal("control folder left paused after the Tick")
	}
}
