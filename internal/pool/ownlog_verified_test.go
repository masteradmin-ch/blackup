package pool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func ownLogVerified(t *testing.T, e *env, id string) bool {
	t.Helper()
	p, ok := e.store.Get(id)
	if !ok {
		t.Fatal("pool not in store")
	}
	return p.OwnLogVerified
}

// foreignMemberSynced makes self a member of a pool created by a (no own log
// yet) whose control folder is idle and in sync while a is connected.
func foreignMemberSynced(t *testing.T) (e *env, id, a string, secret []byte) {
	t.Helper()
	a = testDevice(1)
	e = newEnv(t, testDevice(2))
	id = "abcdabcdabcdabcd"
	secret = []byte("secret")
	memberOfForeignPool(t, e, id, a, secret)
	tick(t, e) // creates the Syncthing folders
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	return e, id, a, secret
}

// offerJoin lets joiner offer its join folder with a valid proof.
func offerJoin(t *testing.T, e *env, id, joiner string, secret []byte) {
	t.Helper()
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	e.fake.PendingFld[JoinFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{joiner: {Label: invite.JoinLabel(invite.Proof(secret, id, joiner))}}}
}

// Spec Phase 2 §7.2 H3: a hub that once synced with the creator admits a new
// device while the creator (the only other member) is offline.
func TestTickVerifiesOwnLogOnceThenAdmitsWithoutConnectedMember(t *testing.T) {
	e, id, a, secret := foreignMemberSynced(t)
	tick(t, e)
	if !ownLogVerified(t, e, id) {
		t.Fatal("gate held, but own log not marked verified")
	}
	e.fake.Conns[a] = syncthing.Connection{}
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing", NeedFiles: 1}
	joiner := testDevice(5)
	offerJoin(t, e, id, joiner, secret)
	tick(t, e)
	if !state(t, e, id).IsMember(joiner) {
		t.Fatal("verified member could not admit a joiner while nobody else is connected")
	}
	if got := ownSeqMark(t, e, id); got != 1 {
		t.Fatalf("mark = %d, want 1", got)
	}
}

func TestTickDoesNotVerifyOwnLogWhileGateFails(t *testing.T) {
	cases := map[string]func(e *env, id, a string){
		"not idle": func(e *env, id, _ string) { e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"} },
		"files needed": func(e *env, id, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle", NeedFiles: 1}
		},
		"items needed": func(e *env, id, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle", NeedTotalItems: 1}
		},
		"bytes needed": func(e *env, id, _ string) {
			e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle", NeedBytes: 1}
		},
		"nobody connected": func(e *env, _, a string) { e.fake.Conns[a] = syncthing.Connection{} },
		"status unknown":   func(e *env, id, _ string) { delete(e.fake.StatusM, CtlFolderID(id)) },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			e, id, a, secret := foreignMemberSynced(t)
			spoil(e, id, a)
			tick(t, e)
			if ownLogVerified(t, e, id) {
				t.Fatal("marked verified although the gate does not hold")
			}
			e.fake.Conns[a] = syncthing.Connection{}
			joiner := testDevice(5)
			offerJoin(t, e, id, joiner, secret)
			tick(t, e)
			if state(t, e, id).IsMember(joiner) {
				t.Fatal("admitted without a verified own log")
			}
		})
	}
}

func TestOwnLogVerifiedSurvivesRestart(t *testing.T) {
	e, id, a, _ := foreignMemberSynced(t)
	tick(t, e)
	e.reopen(t)
	if !ownLogVerified(t, e, id) {
		t.Fatal("flag lost across restart")
	}
	e.fake.Conns[a] = syncthing.Connection{}
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"}
	if err := e.m.ClosePool(context.Background(), "p"); err != nil {
		t.Fatalf("append after restart: %v", err)
	}
}

// The flag never bypasses the own-seq mark: a deleted own log stays behind.
func TestOwnLogVerifiedDoesNotBypassMark(t *testing.T) {
	e, id, _, _ := foreignMemberSynced(t)
	tick(t, e)
	noErr(t, e.m.ClosePool(context.Background(), "p"))
	noErr(t, os.Remove(filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName, e.m.d.Self+".jsonl")))
	if err := e.m.ClosePool(context.Background(), "p"); !errors.Is(err, ledger.ErrOwnLogBehind) {
		t.Fatalf("err = %v, want ErrOwnLogBehind", err)
	}
}

// An append that passes the gate records that too, and the append's own
// store update (raising the mark) keeps the flag.
func TestGatedAppendRecordsOwnLogVerified(t *testing.T) {
	e, id, ctl, _ := ownLogEnv(t)
	noErr(t, os.MkdirAll(filepath.Join(e.home, "p"), 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
	noErr(t, e.m.ClosePool(context.Background(), "p"))
	if len(ownLog(t, ctl, e.m.d.Self)) != 1 || !ownLogVerified(t, e, id) {
		t.Fatalf("flag = %v after a gated append", ownLogVerified(t, e, id))
	}
}

func TestCreatedPoolIsOwnLogVerified(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	if !ownLogVerified(t, e, res.Pool.ID) {
		t.Fatal("created pool not marked verified")
	}
}

// Removal ends the membership: the flag is cleared, and a re-join (a fresh
// store entry) faces the gate again until it is verified anew.
func TestOwnLogVerifiedResetOnRemovalAndRejoin(t *testing.T) {
	e, id, a, secret := joinerEnv(t)
	acceptedBy(t, e, id, a, secret)
	tick(t, e) // member
	tick(t, e) // folders exist
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	tick(t, e)
	if !ownLogVerified(t, e, id) {
		t.Fatal("not verified")
	}
	appendAs(t, e, id, a, ledger.TypeRemoved, ledger.RemovedData{Device: e.m.d.Self})
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusRemoved || p.OwnLogVerified {
		t.Fatalf("after removal: %+v", p)
	}

	if _, err := e.m.LeavePool(context.Background(), "projects"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.JoinPool(context.Background(), issueCode(t, id, secret, a), filepath.Join(e.home, "j"), ""); err != nil {
		t.Fatal(err)
	}
	acceptedBy(t, e, id, a, secret)
	e.fake.Conns[a] = syncthing.Connection{}
	tick(t, e)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusMember || p.OwnLogVerified {
		t.Fatalf("after re-join: %+v", p)
	}
	if err := e.m.ClosePool(context.Background(), "projects"); model.KindOf(err) != model.KindConflict {
		t.Fatalf("err = %v, want the gate's conflict after re-join", err)
	}
}

// Tick only checks the gate (FolderStatus is expensive in Syncthing) for a
// member without own log and without the flag; with a mark it neither asks
// nor sets the flag.
func TestTickSkipsOwnLogCheckWithOwnSeq(t *testing.T) {
	for _, withOwnLog := range []bool{false, true} {
		e, id, _, _ := foreignMemberSynced(t)
		e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "syncing"} // keep an unverified pool unverified
		if withOwnLog {
			appendAs(t, e, id, e.m.d.Self, ledger.TypeRenamed, ledger.RenamedData{Name: "b1"})
		}
		tick(t, e)
		tick(t, e) // settle one-off checks (e.g. rescanRecovered)
		e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
		e.fake.Calls = nil
		tick(t, e)
		got := countCalls(e.fake.Calls, "FolderStatus")
		if withOwnLog && (got != 0 || ownLogVerified(t, e, id)) {
			t.Fatalf("with own log: %d FolderStatus calls, flag %v; want none, false", got, ownLogVerified(t, e, id))
		}
		if !withOwnLog && (got == 0 || !ownLogVerified(t, e, id)) {
			t.Fatalf("without own log: %d FolderStatus calls, flag %v; want checked and set", got, ownLogVerified(t, e, id))
		}
	}
}

// A provisional removal (another member's notice) clears the flag, and it
// stays cleared when the ledger refutes the notice: the gate applies again.
func TestOwnLogVerifiedStaysClearedAfterRefutedRemoval(t *testing.T) {
	e, id, _, _, bRemovesA := mutualRemovalEnv(t)
	if p, _ := e.store.Get(id); p.Status != store.StatusRemoved || p.OwnLogVerified {
		t.Fatalf("after notice: %+v", p)
	}
	appendRaw(t, e, id, bRemovesA)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusMember || p.OwnLogVerified {
		t.Fatalf("after refutation: %+v, want member without flag", p)
	}
}
