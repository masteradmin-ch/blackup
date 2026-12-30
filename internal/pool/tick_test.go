package pool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func tick(t *testing.T, e *env) {
	t.Helper()
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustCreate(t *testing.T, e *env, name, dir string) model.CreateResult {
	t.Helper()
	res, err := e.m.CreatePool(context.Background(), name, dir)
	noErr(t, err)
	return res
}

// appendAs appends an event authored by dev to pool id's ledger, as if it had
// arrived through Syncthing, stamped with the test clock.
func appendAs(t *testing.T, e *env, id, dev string, typ ledger.Type, data any) ledger.Event {
	t.Helper()
	l := ledger.Open(CtlDir(e.paths.PoolsDir, id), dev)
	l.Now = e.clock.Now
	ev, err := l.Append(typ, data)
	noErr(t, err)
	return ev
}

// putPool registers a pool directly in the store (bypassing the use cases).
func putPool(t *testing.T, e *env, p store.Pool) {
	t.Helper()
	noErr(t, e.store.Put(p))
}

// captureLog routes the Manager's log into a buffer.
func captureLog(e *env) *bytes.Buffer {
	var buf bytes.Buffer
	e.m.d.Log = slog.New(slog.NewTextHandler(&buf, nil))
	return &buf
}

// breakLedger makes the pool's ledger unreadable (the log dir becomes a
// file) and returns a function that restores it.
func breakLedger(t *testing.T, e *env, id string) (restore func()) {
	t.Helper()
	dir := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName)
	noErr(t, os.MkdirAll(dir, 0o700))
	noErr(t, os.Rename(dir, dir+".bak"))
	noErr(t, os.WriteFile(dir, []byte("x"), 0o600))
	if _, err := ledger.Open(CtlDir(e.paths.PoolsDir, id), "x").State(); err == nil {
		t.Fatal("setup: ledger still readable")
	}
	return func() {
		noErr(t, os.Remove(dir))
		noErr(t, os.Rename(dir+".bak", dir))
	}
}

// reopen simulates a daemon restart: the store is reloaded from disk and a
// fresh Manager (empty guard and in-memory state) takes over. Syncthing
// (the fake) keeps its configuration, as the real one would.
func (e *env) reopen(t *testing.T) {
	t.Helper()
	st, err := store.Open(e.paths.StateFile)
	noErr(t, err)
	d := e.m.d
	d.Store = st
	d.Config = e.m.cfg
	e.store = st
	e.m = NewManager(d)
}

func TestTickCreatesFoldersForMemberPool(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	id := res.Pool.ID
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; !ok {
		t.Fatal("data folder missing")
	}
	if _, ok := e.fake.FoldersM[CtlFolderID(id)]; !ok {
		t.Fatal("ctl folder missing")
	}
	b, _ := os.ReadFile(filepath.Join(e.home, "p", ".stignore"))
	if len(b) == 0 {
		t.Fatal(".stignore not written before folder creation")
	}
}

// acceptFlow drives a member through: unknown device appears -> candidate ->
// offers join folder with label -> Tick decides.
func acceptFlow(t *testing.T, e *env, poolID, joiner, label string) {
	t.Helper()
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	if _, ok := e.fake.DevicesM[joiner]; !ok {
		t.Fatal("candidate not provisionally added")
	}
	for _, f := range e.fake.FoldersM {
		if sharedWithDev(f, joiner) {
			t.Fatalf("candidate got access to %s before proof", f.ID)
		}
	}
	e.fake.PendingFld[JoinFolderID(poolID)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{joiner: {Label: label}}}
	tick(t, e)
}

func TestTickAcceptsValidJoin(t *testing.T) {
	self, joiner := testDevice(1), testDevice(5)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	code, err := invite.Decode(res.Code)
	noErr(t, err)
	acceptFlow(t, e, res.Pool.ID, joiner, invite.JoinLabel(invite.Proof(code.Secret, res.Pool.ID, joiner)))
	st := state(t, e, res.Pool.ID)
	if !st.IsMember(joiner) || st.Members[joiner].Name != "lap" {
		t.Fatalf("joiner not member: %+v", st.Members)
	}
	delete(e.fake.PendingFld, JoinFolderID(res.Pool.ID))
	tick(t, e)
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(res.Pool.ID)], joiner) || !sharedWithDev(e.fake.FoldersM[CtlFolderID(res.Pool.ID)], joiner) {
		t.Fatal("folders not shared with new member")
	}
}

func TestTickRejectsBadProofAndClosedPool(t *testing.T) {
	self, joiner := testDevice(1), testDevice(5)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	acceptFlow(t, e, res.Pool.ID, joiner, invite.JoinLabel("forged"))
	if state(t, e, res.Pool.ID).IsMember(joiner) {
		t.Fatal("forged proof accepted")
	}
	tick(t, e)
	if _, ok := e.fake.DevicesM[joiner]; ok {
		t.Fatal("rejected candidate still configured")
	}

	other := testDevice(6)
	code, err := invite.Decode(res.Code)
	noErr(t, err)
	noErr(t, e.m.ClosePool(context.Background(), "p"))
	acceptFlow(t, e, res.Pool.ID, other, invite.JoinLabel(invite.Proof(code.Secret, res.Pool.ID, other)))
	if state(t, e, res.Pool.ID).IsMember(other) {
		t.Fatal("closed pool accepted a join")
	}
}

func TestTickDropsSilentCandidate(t *testing.T) {
	self, stranger := testDevice(1), testDevice(7)
	e := newEnv(t, self)
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	e.fake.PendingDev[stranger] = syncthing.PendingDevice{}
	tick(t, e)
	e.clock.Advance(2 * time.Minute)
	tick(t, e)
	tick(t, e)
	if _, ok := e.fake.DevicesM[stranger]; ok {
		t.Fatal("silent candidate kept")
	}
}

// E2E finding B1: right after `leave` the former member shows up as an
// unknown device that offers no join folder. It is dropped after the probe
// timeout without a ban, so a fresh `join` (with a valid proof) gets in
// after the short cooldown instead of join_ban_s.
func TestTickRejoinAfterLeaveNotBanned(t *testing.T) {
	self, former := testDevice(1), testDevice(5)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	id := res.Pool.ID
	appendAs(t, e, id, self, ledger.TypeJoined, ledger.JoinedData{Device: former, Name: "lap"})
	appendAs(t, e, id, former, ledger.TypeLeft, nil)
	if state(t, e, id).IsMember(former) {
		t.Fatal("setup: former member still a member")
	}

	e.fake.PendingDev[former] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	e.clock.Advance(e.m.cfg.JoinProbeTimeout() + time.Second)
	tick(t, e)
	if _, ok := e.fake.DevicesM[former]; ok {
		t.Fatal("idle candidate kept after the probe timeout")
	}
	if e.m.guard.Banned(former) {
		t.Fatal("idle candidate banned")
	}
	e.fake.PendingDev[former] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	if _, ok := e.fake.DevicesM[former]; ok {
		t.Fatal("idle-dropped device taken on again within the cooldown")
	}

	e.clock.Advance(e.m.cfg.JoinProbeTimeout())
	if e.m.cfg.JoinProbeTimeout() >= e.m.cfg.JoinBan() {
		t.Fatalf("setup: probe timeout %v not below ban %v", e.m.cfg.JoinProbeTimeout(), e.m.cfg.JoinBan())
	}
	code, err := invite.Decode(res.Code)
	noErr(t, err)
	acceptFlow(t, e, id, former, invite.JoinLabel(invite.Proof(code.Secret, id, former)))
	if !state(t, e, id).IsMember(former) {
		t.Fatal("re-joining former member not accepted before the ban time")
	}
}

// R3: a dropped device leaves Syncthing in the same tick and its pending
// entries (device and folder offers) are dismissed.
func TestTickDroppedDeviceIsRemovedAndDismissed(t *testing.T) {
	self, joiner := testDevice(1), testDevice(5)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	acceptFlow(t, e, res.Pool.ID, joiner, invite.JoinLabel("forged"))
	if _, ok := e.fake.DevicesM[joiner]; ok {
		t.Fatal("dropped device still configured after the deciding tick")
	}
	if _, ok := e.fake.PendingFld[JoinFolderID(res.Pool.ID)]; ok {
		t.Fatalf("pending join offer not dismissed: %+v", e.fake.PendingFld)
	}
	if !slices.Contains(e.fake.Calls, "DismissPendingDevice") {
		t.Fatal("pending device not dismissed")
	}
	// While banned, a returning device is ignored and not re-added.
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	if _, ok := e.fake.DevicesM[joiner]; ok {
		t.Fatal("banned device re-added")
	}
}

// R3: a dropped device that another pool still needs stays configured.
func TestTickDroppedDeviceKeptWhenMemberOfOtherPool(t *testing.T) {
	self, joiner := testDevice(1), testDevice(5)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	res2 := mustCreate(t, e, "q", filepath.Join(e.home, "q"))
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e) // candidate
	appendAs(t, e, res2.Pool.ID, self, ledger.TypeJoined, ledger.JoinedData{Device: joiner, Name: "lap"})
	e.fake.PendingFld[JoinFolderID(res.Pool.ID)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{joiner: {Label: invite.JoinLabel("forged")}}}
	tick(t, e)
	if state(t, e, res.Pool.ID).IsMember(joiner) {
		t.Fatal("forged proof accepted")
	}
	if _, ok := e.fake.DevicesM[joiner]; !ok {
		t.Fatal("member of pool q was deleted from Syncthing")
	}
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(res2.Pool.ID)], joiner) || sharedWithDev(e.fake.FoldersM[DataFolderID(res.Pool.ID)], joiner) {
		t.Fatal("folder sharing wrong")
	}
}

// G6: a joining device that is already connected to us (member of another
// pool) is configured, so it is never pending and Syncthing reports no name
// for it. Its `joined` event takes the name another pool's ledger knows.
func TestTickAcceptNamesAlreadyConnectedDevice(t *testing.T) {
	self, joiner := testDevice(1), testDevice(5)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	res2 := mustCreate(t, e, "q", filepath.Join(e.home, "q"))
	appendAs(t, e, res2.Pool.ID, self, ledger.TypeJoined, ledger.JoinedData{Device: joiner, Name: "lap"})
	tick(t, e)
	if _, ok := e.fake.DevicesM[joiner]; !ok {
		t.Fatal("setup: member of q not configured")
	}
	code, err := invite.Decode(res.Code)
	noErr(t, err)
	e.fake.PendingFld[JoinFolderID(res.Pool.ID)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{
		joiner: {Label: invite.JoinLabel(invite.Proof(code.Secret, res.Pool.ID, joiner))}}}
	tick(t, e)
	st := state(t, e, res.Pool.ID)
	if !st.IsMember(joiner) || st.Members[joiner].Name != "lap" {
		t.Fatalf("joiner = %+v, want member named lap", st.Members[joiner])
	}
}

// G6 heal: a member whose own name in a pool's ledger is empty (accepted
// before the fix above) records its configured name with a `renamed` event,
// once, so every member shows it.
func TestTickHealsOwnEmptyName(t *testing.T) {
	a, self := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	appendAs(t, e, id, a, ledger.TypeCreated, ledger.CreatedData{Name: "p", Secret: []byte("s"), CreatorName: "A"})
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: self, Name: ""})
	noErr(t, os.MkdirAll(filepath.Join(e.home, "p"), 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
	buf := captureLog(e)
	tick(t, e) // own-log gate: no own log yet, control folder not known in sync
	tick(t, e)
	if n := strings.Count(buf.String(), "recording this device's name waits"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf)
	}
	if got := state(t, e, id).Members[self].Name; got != "" {
		t.Fatalf("renamed despite the gate: %q", got)
	}
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	tick(t, e)
	st := state(t, e, id)
	if got := st.Members[self].Name; got != e.m.cfg.DeviceName {
		t.Fatalf("own name = %q, want %q", got, e.m.cfg.DeviceName)
	}
	seq := st.LastSeq[self]
	tick(t, e)
	if got := state(t, e, id).LastSeq[self]; got != seq {
		t.Fatalf("second tick appended again (seq %d -> %d)", seq, got)
	}
}

// recordOwnName writes nothing for a member that has a name.
func TestTickRecordOwnNameKeepsExistingName(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := mustCreate(t, e, "p", filepath.Join(e.home, "p")).Pool.ID
	e.m.cfg.DeviceName = "other-name"
	seq := state(t, e, id).LastSeq[self]
	tick(t, e)
	tick(t, e)
	if got := state(t, e, id).LastSeq[self]; got != seq {
		t.Fatalf("tick appended (seq %d -> %d)", seq, got)
	}
}

// Without a configured name recordOwnName writes nothing (a `renamed` to ""
// would repeat on every Tick).
func TestTickRecordOwnNameNeedsConfiguredName(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := mustCreate(t, e, "p", filepath.Join(e.home, "p")).Pool.ID
	appendAs(t, e, id, self, ledger.TypeRenamed, ledger.RenamedData{Name: ""})
	e.m.cfg.DeviceName = ""
	seq := state(t, e, id).LastSeq[self]
	tick(t, e)
	tick(t, e)
	if got := state(t, e, id).LastSeq[self]; got != seq {
		t.Fatalf("tick appended (seq %d -> %d)", seq, got)
	}
}

// memberOfForeignPool sets up self as a member of pool id created by a (whose
// log arrived via Syncthing); self has no own log yet.
func memberOfForeignPool(t *testing.T, e *env, id, a string, secret []byte) {
	t.Helper()
	appendAs(t, e, id, a, ledger.TypeCreated, ledger.CreatedData{Name: "p", Secret: secret, CreatorName: "A"})
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: e.m.d.Self, Name: "B"})
	noErr(t, os.MkdirAll(filepath.Join(e.home, "p"), 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
}

// A `joined` append blocked by the own-log gate is retried on the next tick.
func TestTickAcceptRetriesWhenOwnLogGated(t *testing.T) {
	a, self, joiner := testDevice(1), testDevice(2), testDevice(5)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	secret := []byte("secret")
	memberOfForeignPool(t, e, id, a, secret)
	e.fake.PendingDev[joiner] = syncthing.PendingDevice{Name: "lap"}
	tick(t, e)
	e.fake.PendingFld[JoinFolderID(id)] = syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{joiner: {Label: invite.JoinLabel(invite.Proof(secret, id, joiner))}}}
	tick(t, e) // gate: no own log, ctl folder not known to be in sync
	if state(t, e, id).IsMember(joiner) {
		t.Fatal("appended although the own log is not safe yet")
	}
	if _, ok := e.fake.DevicesM[joiner]; !ok {
		t.Fatal("gated candidate must be kept for the retry")
	}
	e.fake.StatusM[CtlFolderID(id)] = syncthing.FolderStatus{State: "idle"}
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	tick(t, e)
	if !state(t, e, id).IsMember(joiner) {
		t.Fatal("join not recorded on retry")
	}
}

// joinerEnv returns a device B that ran JoinPool with a code from A.
func joinerEnv(t *testing.T) (*env, string, string, []byte) {
	a, b := testDevice(1), testDevice(2)
	e := newEnv(t, b)
	secret, err := invite.NewSecret()
	noErr(t, err)
	id, err := invite.NewPoolID()
	noErr(t, err)
	if _, err := e.m.JoinPool(context.Background(), issueCode(t, id, secret, a), filepath.Join(e.home, "j"), ""); err != nil {
		t.Fatal(err)
	}
	return e, id, a, secret
}

// acceptedBy writes the creator's log into the joiner's ctl folder, as if A
// had accepted the joiner and Syncthing delivered A's log.
func acceptedBy(t *testing.T, e *env, id, a string, secret []byte) {
	t.Helper()
	appendAs(t, e, id, a, ledger.TypeCreated, ledger.CreatedData{Name: "projects", Secret: secret, Ignores: []string{"(?d)node_modules"}, CreatorName: "A"})
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: e.m.d.Self, Name: "B"})
}

func TestTickJoinerOffersProofThenBecomesMember(t *testing.T) {
	e, id, a, secret := joinerEnv(t)
	b := e.m.d.Self
	tick(t, e)
	join := e.fake.FoldersM[JoinFolderID(id)]
	if join.Label != invite.JoinLabel(invite.Proof(secret, id, b)) || !sharedWithDev(join, a) {
		t.Fatalf("join folder = %+v", join)
	}
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; ok {
		t.Fatal("data folder before acceptance")
	}
	acceptedBy(t, e, id, a, secret)
	tick(t, e)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusMember || p.Invite != "" {
		t.Fatalf("store = %+v", p)
	}
	if _, ok := e.fake.FoldersM[JoinFolderID(id)]; ok {
		t.Fatal("join folder kept after acceptance")
	}
	data, ok := e.fake.FoldersM[DataFolderID(id)]
	if !ok || !sharedWithDev(data, a) {
		t.Fatalf("data folder = %+v", data)
	}
	ign, _ := os.ReadFile(filepath.Join(e.home, "j", ".stignore"))
	if string(ign) != "(?d)node_modules\n" {
		t.Fatalf(".stignore = %q", ign)
	}
}

func TestTickResumesJoinAfterRestart(t *testing.T) {
	e, id, a, secret := joinerEnv(t)
	before, _ := e.store.Get(id)
	e.clock.Advance(time.Hour)
	e.reopen(t)
	p, ok := e.store.Get(id)
	if !ok || p.Status != store.StatusJoining || !p.JoinedAt.Equal(before.JoinedAt) || p.Invite != before.Invite {
		t.Fatalf("pool after restart = %+v, before = %+v", p, before)
	}
	tick(t, e)
	join, ok := e.fake.FoldersM[JoinFolderID(id)]
	if !ok {
		t.Fatal("join not resumed after restart")
	}
	if join.Label != invite.JoinLabel(invite.Proof(secret, id, e.m.d.Self)) {
		t.Fatalf("join label = %q", join.Label)
	}
	code, err := invite.Decode(before.Invite)
	noErr(t, err)
	for _, dev := range code.Devices {
		if !sharedWithDev(join, dev) {
			t.Fatalf("join folder not offered to %s: %+v", dev, join.Devices)
		}
	}
	if !slices.Equal(code.Devices, []string{a}) {
		t.Fatalf("setup: code devices = %v", code.Devices)
	}
}

// Acceptance arrived while the daemon was down: the pool comes up as member.
func TestTickResumesAcceptedJoinAfterRestartAsMember(t *testing.T) {
	e, id, a, secret := joinerEnv(t)
	tick(t, e)
	acceptedBy(t, e, id, a, secret)
	e.reopen(t)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusMember {
		t.Fatalf("status = %s", p.Status)
	}
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(id)], a) {
		t.Fatal("data folder not shared after restart")
	}
	if _, ok := e.fake.FoldersM[JoinFolderID(id)]; ok {
		t.Fatal("join folder kept")
	}
}

func TestTickMarksRejectedAfterContactWithoutAcceptance(t *testing.T) {
	e, id, a, _ := joinerEnv(t)
	tick(t, e)
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	tick(t, e) // first contact
	e.clock.Advance(3 * time.Minute)
	tick(t, e)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusRejected {
		t.Fatalf("status = %s", p.Status)
	}
	if _, ok := e.fake.FoldersM[JoinFolderID(id)]; !ok {
		t.Fatal("rejected pool must keep offering (pool may be reopened)")
	}
	list, err := e.m.ListPools(context.Background())
	noErr(t, err)
	if len(list) != 1 || list[0].State != "rejected" || !strings.Contains(list[0].Error, "none accepted this device") ||
		!strings.Contains(list[0].Error, "still offered") {
		t.Fatalf("rejected pool summary lacks the explanation: %+v", list)
	}
}

// A rejected join still offers its proof; once the pool is reopened and a
// member accepts, the device becomes a member.
func TestTickRejectedBecomesMemberWhenPoolReopened(t *testing.T) {
	e, id, a, secret := joinerEnv(t)
	tick(t, e)
	e.fake.Conns[a] = syncthing.Connection{Connected: true}
	tick(t, e)
	e.clock.Advance(3 * time.Minute)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusRejected {
		t.Fatalf("setup: status = %s", p.Status)
	}
	acceptedBy(t, e, id, a, secret)
	tick(t, e)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusMember || p.Invite != "" {
		t.Fatalf("store = %+v", p)
	}
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(id)], a) {
		t.Fatal("data folder not shared")
	}
}

// A path conflict is detected in the same tick that turns joining into member.
func TestTickPathConflictOnBecomingMember(t *testing.T) {
	e, id, a, secret := joinerEnv(t)
	tick(t, e)
	// another pool appeared inside the join target (store bypassed)
	inner := store.Pool{ID: "abcdabcdabcdabcd", Name: "inner", Path: filepath.Join(e.home, "j", "i"), Status: store.StatusMember}
	noErr(t, os.MkdirAll(inner.Path, 0o755))
	putPool(t, e, inner)
	appendAs(t, e, inner.ID, e.m.d.Self, ledger.TypeCreated, ledger.CreatedData{Name: "inner", Secret: []byte("s")})
	acceptedBy(t, e, id, a, secret)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusMember {
		t.Fatalf("status = %s", p.Status)
	}
	if f, ok := e.fake.FoldersM[DataFolderID(id)]; !ok || !f.Paused {
		t.Fatalf("new member pool with path conflict must start paused: %+v", f)
	}
}

func TestTickRejectedDetectedViaLastSeen(t *testing.T) {
	e, id, a, _ := joinerEnv(t)
	tick(t, e)
	// the connection was too short to be seen as "connected" by any Tick
	e.fake.Stats[a] = syncthing.DeviceStat{LastSeen: e.clock.Now().Add(time.Second)}
	tick(t, e)
	e.clock.Advance(3 * time.Minute)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusRejected {
		t.Fatalf("status = %s", p.Status)
	}
}

func TestTickDetectsRemoval(t *testing.T) {
	a, self := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	memberOfForeignPool(t, e, id, a, []byte("s"))
	tick(t, e)
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; !ok {
		t.Fatal("setup: data folder missing")
	}
	appendAs(t, e, id, a, ledger.TypeRemoved, ledger.RemovedData{Device: self})
	tick(t, e)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusRemoved {
		t.Fatalf("status = %s", p.Status)
	}
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; ok {
		t.Fatal("removed device keeps syncing")
	}
}

func noticeOffer(label string, from ...string) syncthing.PendingFolder {
	pf := syncthing.PendingFolder{OfferedBy: map[string]syncthing.PendingFolderOffer{}}
	for _, f := range from {
		pf.OfferedBy[f] = syncthing.PendingFolderOffer{Label: label}
	}
	return pf
}

func TestTickRemovalNoticeMarksRemoved(t *testing.T) {
	a, self := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := "abcdabcdabcdabcd"
	memberOfForeignPool(t, e, id, a, []byte("s"))
	tick(t, e)
	// A removed us (lamport after our join); we never got the ledger update,
	// only A's notice offer
	joinedAt := state(t, e, id).JoinedLamport[self]
	e.fake.PendingFld[RemovedFolderID(id)] = noticeOffer(invite.RemovedLabel(map[string]uint64{self: joinedAt + 1}), a)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusRemoved {
		t.Fatalf("status = %s", p.Status)
	}
	if _, ok := e.fake.PendingFld[RemovedFolderID(id)]; ok {
		t.Fatal("notice offer not dismissed after acting on it")
	}
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; ok {
		t.Fatal("removed device keeps syncing")
	}

	// a notice from a non-member must be ignored
	e2 := newEnv(t, self)
	memberOfForeignPool(t, e2, id, a, []byte("s"))
	e2.fake.PendingFld[RemovedFolderID(id)] = noticeOffer(invite.RemovedLabel(map[string]uint64{self: 99}), testDevice(9))
	tick(t, e2)
	if p, _ := e2.store.Get(id); p.Status != store.StatusMember {
		t.Fatalf("stranger's notice accepted: %s", p.Status)
	}
}

// Finding 1: created(A), joined(C), joined(X), removed(X) by C, joined(X)
// again by A; a notice from C lagging behind must not flip X to removed.
func TestTickIgnoresStaleRemovalNoticeAfterRejoin(t *testing.T) {
	a, c, x := testDevice(1), testDevice(3), testDevice(2)
	e := newEnv(t, x)
	id := "abcdabcdabcdabcd"
	appendAs(t, e, id, a, ledger.TypeCreated, ledger.CreatedData{Name: "p", Secret: []byte("s"), CreatorName: "A"})
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: c, Name: "C"})
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "X"})
	removed := appendAs(t, e, id, c, ledger.TypeRemoved, ledger.RemovedData{Device: x})
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "X"})
	noErr(t, os.MkdirAll(filepath.Join(e.home, "p"), 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: filepath.Join(e.home, "p"), Status: store.StatusMember})
	if !state(t, e, id).IsMember(x) {
		t.Fatal("setup: X must be a member again")
	}
	e.fake.PendingFld[RemovedFolderID(id)] = noticeOffer(invite.RemovedLabel(map[string]uint64{x: removed.Lamport}), c)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusMember {
		t.Fatalf("stale notice flipped the re-joined device to %s", p.Status)
	}
	if _, ok := e.fake.PendingFld[RemovedFolderID(id)]; ok {
		t.Fatal("stale notice offer not dismissed")
	}
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(id)], c) {
		t.Fatal("data folder not synced")
	}
}

func TestTickIgnoresUnreadableRemovalNotice(t *testing.T) {
	a, self := testDevice(1), testDevice(2)
	for _, label := range []string{"blackup-removed:v1", invite.RemovedLabel(map[string]uint64{testDevice(7): 99}), "garbage"} {
		e := newEnv(t, self)
		id := "abcdabcdabcdabcd"
		memberOfForeignPool(t, e, id, a, []byte("s"))
		e.fake.PendingFld[RemovedFolderID(id)] = noticeOffer(label, a)
		tick(t, e)
		if p, _ := e.store.Get(id); p.Status != store.StatusMember {
			t.Fatalf("label %q: status = %s", label, p.Status)
		}
		if _, ok := e.fake.PendingFld[RemovedFolderID(id)]; ok {
			t.Fatalf("label %q: offer not dismissed", label)
		}
	}
}

func TestTickRemoverOffersNotice(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	noErr(t, e.m.RemoveMember(context.Background(), "p", "peer"))
	tick(t, e)
	f, ok := e.fake.FoldersM[RemovedFolderID(id)]
	if !ok || !sharedWithDev(f, peer) || sharedWithDev(e.fake.FoldersM[DataFolderID(id)], peer) || sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], peer) {
		t.Fatalf("notice=%+v data/ctl still shared?", f)
	}
	if l, ok := invite.RemovalLamport(f.Label, peer); !ok || l != state(t, e, id).RemovedLamport[peer] {
		t.Fatalf("notice label %q lacks the removal lamport", f.Label)
	}
}

// removedByOtherEnv: self created pool "p" with members X and C; X is shared.
// Then C's log (synced in) removes X.
func removedByOtherEnv(t *testing.T) (e *env, id, x string) {
	t.Helper()
	self, x, c := testDevice(1), testDevice(2), testDevice(3)
	e = newEnv(t, self)
	id = createWithPeer(t, e, self, x)
	appendAs(t, e, id, self, ledger.TypeJoined, ledger.JoinedData{Device: c, Name: "C"})
	tick(t, e)
	if !sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], x) {
		t.Fatal("setup: X not on ctl folder")
	}
	appendAs(t, e, id, c, ledger.TypeRemoved, ledger.RemovedData{Device: x})
	return e, id, x
}

// R2: the first tick that sees `removed` takes X off ctl and data and offers
// it the removal notice instead.
func TestTickRemovalByOtherMemberAppliesInSameTick(t *testing.T) {
	e, id, x := removedByOtherEnv(t)
	e.fake.Calls = nil
	tick(t, e)
	for _, fid := range []string{CtlFolderID(id), DataFolderID(id)} {
		if sharedWithDev(e.fake.FoldersM[fid], x) {
			t.Fatalf("removed device still on %s after the first tick", fid)
		}
	}
	if slices.Contains(e.fake.Calls, "DeleteDevice") {
		t.Fatal("removed device deleted while it still needs the removal notice")
	}
	f, ok := e.fake.FoldersM[RemovedFolderID(id)]
	if !ok || !sharedWithDev(f, x) || len(f.Devices) != 2 { // x + self
		t.Fatalf("removal notice folder = %+v", f)
	}
	if _, ok := e.fake.DevicesM[x]; !ok {
		t.Fatal("removed device dropped during the notice period")
	}
	e.clock.Advance(e.m.cfg.RemovalNotice() + time.Second)
	tick(t, e)
	if _, ok := e.fake.FoldersM[RemovedFolderID(id)]; ok {
		t.Fatal("removal notice kept after the notice period")
	}
	if _, ok := e.fake.DevicesM[x]; ok {
		t.Fatal("removed device kept although no pool needs it")
	}
}

// R2: after the notice period the device stays if another pool still has it.
func TestTickRemovedDeviceKeptForOtherPool(t *testing.T) {
	e, id, x := removedByOtherEnv(t)
	res2 := mustCreate(t, e, "q", filepath.Join(e.home, "q"))
	appendAs(t, e, res2.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "X"})
	e.clock.Advance(e.m.cfg.RemovalNotice() + time.Second)
	tick(t, e)
	if _, ok := e.fake.DevicesM[x]; !ok {
		t.Fatal("device deleted although pool q still has it")
	}
	if sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], x) || !sharedWithDev(e.fake.FoldersM[CtlFolderID(res2.Pool.ID)], x) {
		t.Fatal("ctl sharing wrong")
	}
}

func TestTickLeaveFinalizesAfterPeerReceivedIt(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	mustLeave(t, e, "p")
	tick(t, e)
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; ok {
		t.Fatal("data folder kept while leaving")
	}
	if _, ok := e.fake.FoldersM[CtlFolderID(id)]; !ok {
		t.Fatal("ctl folder dropped before peers were notified")
	}
	// the peer already dropped us (not connected), but its completion is known
	e.fake.CompletionM[CtlFolderID(id)+"/"+peer] = syncthing.Completion{Completion: 100}
	tick(t, e) // too early (< 5s since leave)
	if _, ok := e.store.Get(id); !ok {
		t.Fatal("finalized before settle time")
	}
	e.clock.Advance(6 * time.Second)
	tick(t, e)
	if _, ok := e.store.Get(id); ok {
		t.Fatal("leave not finalized")
	}
	if _, err := os.Stat(CtlDir(e.paths.PoolsDir, id)); !os.IsNotExist(err) {
		t.Fatal("ctl dir not removed")
	}
	if _, err := os.Stat(filepath.Join(e.home, "p")); err != nil {
		t.Fatal("pool folder must stay")
	}
}

func TestTickLeaveFinalizesAfterTimeout(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	mustLeave(t, e, "p")
	tick(t, e)
	if _, ok := e.store.Get(id); !ok {
		t.Fatal("finalized without any acknowledgement")
	}
	e.clock.Advance(e.m.cfg.LeaveNotifyTimeout())
	tick(t, e)
	if _, ok := e.store.Get(id); ok {
		t.Fatal("leave not finalized after the notify timeout")
	}
}

// A leaving pool whose ledger cannot be read keeps its ctl folder (we cannot
// tell who got the `left` event) until the notify timeout, then is forgotten.
func TestTickLeavingWithUnreadableLedger(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	mustLeave(t, e, "p")
	tick(t, e)
	breakLedger(t, e, id)
	tick(t, e)
	if _, ok := e.store.Get(id); !ok {
		t.Fatal("forgotten before the notify timeout")
	}
	if !sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], peer) {
		t.Fatal("ctl folder must be held while the ledger is unreadable")
	}
	e.clock.Advance(e.m.cfg.LeaveNotifyTimeout())
	tick(t, e)
	if _, ok := e.store.Get(id); ok {
		t.Fatal("not forgotten after the notify timeout")
	}
	if _, ok := e.fake.FoldersM[CtlFolderID(id)]; ok {
		t.Fatal("ctl folder kept after forgetting")
	}
}

// R4: the last member has nobody to notify and is forgotten on the next tick.
func TestTickLastMemberLeavesImmediately(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, "")
	tick(t, e)
	mustLeave(t, e, "p")
	tick(t, e)
	if _, ok := e.store.Get(id); ok {
		t.Fatal("last member must be forgotten without waiting")
	}
	if _, ok := e.fake.FoldersM[CtlFolderID(id)]; ok {
		t.Fatal("ctl folder kept")
	}
	if _, err := os.Stat(filepath.Join(e.home, "p")); err != nil {
		t.Fatal("pool folder must stay")
	}
}

// Finding 3: a failing forget is logged and the other pools still reconcile.
func TestTickForgetFailureDoesNotAbortTick(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	// without logs a leaving pool is forgotten once the notify timeout passed
	putPool(t, e, store.Pool{ID: "BAD-ID", Name: "bad", Path: filepath.Join(e.home, "b"), Status: store.StatusLeaving, LeftAt: e.clock.Now().Add(-e.m.cfg.LeaveNotifyTimeout())})
	log := captureLog(e)
	tick(t, e)
	if _, ok := e.fake.FoldersM[DataFolderID(res.Pool.ID)]; !ok {
		t.Fatal("other pool not reconciled")
	}
	if _, ok := e.store.Get("BAD-ID"); !ok {
		t.Fatal("pool with invalid ID must not be deleted")
	}
	if !strings.Contains(log.String(), "cannot forget pool") {
		t.Fatalf("forget failure not logged: %s", log)
	}
}

// Finding 2: a pool whose ledger cannot be read keeps its Syncthing folders
// and devices untouched; it recovers once the ledger is readable again.
func TestTickHoldsFoldersOfPoolWithUnreadableLedger(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	other := mustCreate(t, e, "q", filepath.Join(e.home, "q"))
	tick(t, e)
	data, ctl := e.fake.FoldersM[DataFolderID(id)], e.fake.FoldersM[CtlFolderID(id)]
	e.fake.IgnoresM[DataFolderID(id)] = []string{"(?d)kept"}
	restore := breakLedger(t, e, id)
	log := captureLog(e)
	e.fake.Calls = nil
	tick(t, e)
	for _, want := range []syncthing.Folder{data, ctl} {
		got, ok := e.fake.FoldersM[want.ID]
		if !ok || !folderEqual(got, want, self) {
			t.Fatalf("held folder %s changed: %+v", want.ID, got)
		}
	}
	if _, ok := e.fake.DevicesM[peer]; !ok {
		t.Fatal("device of held pool deleted")
	}
	if slices.Contains(e.fake.Calls, "DeleteFolder") {
		t.Fatalf("calls = %v", e.fake.Calls)
	}
	if got := e.fake.IgnoresM[DataFolderID(id)]; !slices.Equal(got, []string{"(?d)kept"}) {
		t.Fatalf("ignores of held folder changed: %q", got)
	}
	if _, ok := e.fake.FoldersM[DataFolderID(other.Pool.ID)]; !ok {
		t.Fatal("other pool not reconciled")
	}
	if !strings.Contains(log.String(), "cannot read pool ledger") {
		t.Fatalf("not logged: %s", log)
	}
	restore()
	appendAs(t, e, id, self, ledger.TypeClosed, nil)
	tick(t, e)
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(id)], peer) {
		t.Fatal("pool not managed again after recovery")
	}
}

// Finding 2: an over-long log line is skipped, the pool keeps working.
func TestTickSurvivesOverlongLedgerLine(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	prev := slog.Default() // the ledger warns via the default logger
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	f, err := os.OpenFile(filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName, peer+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	noErr(t, err)
	_, err = f.WriteString(strings.Repeat("x", 2<<20) + "\n")
	noErr(t, err)
	noErr(t, f.Close())
	tick(t, e)
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(id)], peer) || !sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], peer) {
		t.Fatal("pool broken by an over-long log line")
	}
}

// R5: #include lines from the (shared) ledger never reach Syncthing.
func TestTickDropsIncludeFromLedgerIgnores(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	appendAs(t, e, id, peer, ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: []string{"(?d)a", "#include /etc/secret", "  #include x", "#escape=\\"}})
	tick(t, e)
	ign, _ := os.ReadFile(filepath.Join(e.home, "p", ".stignore"))
	if string(ign) != "(?d)a\n#escape=\\\n" {
		t.Fatalf(".stignore = %q", ign)
	}
	appendAs(t, e, id, peer, ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: []string{"#include /etc/other", "(?d)b"}})
	tick(t, e)
	if got := e.fake.IgnoresM[DataFolderID(id)]; !slices.Equal(got, []string{"(?d)b"}) {
		t.Fatalf("ignores = %q", got)
	}
}

// Finding 7: the #include warning is logged once per pool and line.
func TestTickWarnsAboutIncludeOnce(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	log := captureLog(e)
	appendAs(t, e, id, peer, ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: []string{"#include /a"}})
	tick(t, e)
	tick(t, e)
	if n := strings.Count(log.String(), "ignoring #include"); n != 1 {
		t.Fatalf("warnings = %d, want 1:\n%s", n, log)
	}
	appendAs(t, e, id, peer, ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: []string{"#include /a", "#include /b"}})
	tick(t, e)
	tick(t, e)
	if n := strings.Count(log.String(), "ignoring #include"); n != 2 {
		t.Fatalf("warnings = %d, want 2 (one per distinct line):\n%s", n, log)
	}
}

// R6: a device's name comes from the pool with the smallest ID, whatever the
// pools' local names are.
func TestTickDeviceNameFromPoolsInIDOrder(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	for _, p := range []struct{ id, name, peerName string }{
		{"bbbbbbbbbbbbbbbb", "a-first-by-name", "from-b"},
		{"aaaaaaaaaaaaaaaa", "z-last-by-name", "from-a"},
	} {
		appendAs(t, e, p.id, self, ledger.TypeCreated, ledger.CreatedData{Name: p.name, Secret: []byte("s")})
		appendAs(t, e, p.id, self, ledger.TypeJoined, ledger.JoinedData{Device: peer, Name: p.peerName})
		putPool(t, e, store.Pool{ID: p.id, Name: p.name, Path: filepath.Join(e.home, p.name), Status: store.StatusMember})
	}
	tick(t, e)
	if got := e.fake.DevicesM[peer].Name; got != "from-a" {
		t.Fatalf("peer name = %q, want the one from the pool with the smallest ID", got)
	}
}

func TestTickPausesPoolsWithPathConflict(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	res := mustCreate(t, e, "outer", filepath.Join(e.home, "o"))
	// bypass the checks, as if a symlink changed after creation
	inner := store.Pool{ID: "abcdabcdabcdabcd", Name: "inner", Path: filepath.Join(e.home, "o", "i"), Status: store.StatusMember}
	noErr(t, os.MkdirAll(inner.Path, 0o755))
	putPool(t, e, inner)
	appendAs(t, e, inner.ID, self, ledger.TypeCreated, ledger.CreatedData{Name: "inner", Secret: []byte("s")})
	tick(t, e)
	if !e.fake.FoldersM[DataFolderID(res.Pool.ID)].Paused || !e.fake.FoldersM[DataFolderID(inner.ID)].Paused {
		t.Fatal("nested pools must both be paused")
	}
}

func TestTickPausesPoolWhosePathResolvesElsewhere(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	target := filepath.Join(e.home, "elsewhere")
	noErr(t, os.MkdirAll(target, 0o755))
	noErr(t, os.RemoveAll(filepath.Join(e.home, "p")))
	noErr(t, os.Symlink(target, filepath.Join(e.home, "p")))
	tick(t, e)
	if !e.fake.FoldersM[DataFolderID(res.Pool.ID)].Paused {
		t.Fatal("pool whose folder became a symlink must be paused")
	}
}

func TestTickHoldsPoolWithUnreadableInvite(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	bad := store.Pool{ID: "abcdabcdabcdabcd", Name: "bad", Path: filepath.Join(e.home, "b"), Status: store.StatusJoining, Invite: "garbage"}
	putPool(t, e, bad)
	existing := syncthing.Folder{ID: JoinFolderID(bad.ID), Path: JoinDir(e.paths.PoolsDir, bad.ID), Type: "sendreceive"}
	e.fake.FoldersM[existing.ID] = existing
	tick(t, e)
	if _, ok := e.fake.FoldersM[DataFolderID(res.Pool.ID)]; !ok {
		t.Fatal("a broken pool must not block the others")
	}
	if _, ok := e.fake.FoldersM[existing.ID]; !ok {
		t.Fatal("folders of a pool with unreadable invite must be held, not deleted")
	}
}

func TestTickReportsSyncthingErrors(t *testing.T) {
	e := newEnv(t, testDevice(1))
	e.fake.Fail["PendingDevices"] = os.ErrClosed
	if err := e.m.Tick(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

// recoveredEnv returns a member pool whose data folder Syncthing knows,
// the folder's path and data folder ID.
func recoveredEnv(t *testing.T) (e *env, dir, id string) {
	t.Helper()
	e = newEnv(t, testDevice(1))
	dir = filepath.Join(e.home, "p")
	id = DataFolderID(mustCreate(t, e, "p", dir).Pool.ID)
	return e, dir, id
}

func setMarker(t *testing.T, dir string, present bool) {
	t.Helper()
	marker := filepath.Join(dir, ".stfolder")
	if present {
		noErr(t, os.MkdirAll(marker, 0o755))
	} else {
		noErr(t, os.RemoveAll(marker))
	}
}

func countOf(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}

// Syncthing leaves a folder whose marker vanished (unplugged disk) in
// "error" until its next scan: once the marker is back, Tick scans once.
func TestTickRescansFolderWhenMarkerReturns(t *testing.T) {
	e, dir, id := recoveredEnv(t)
	setMarker(t, dir, false)
	e.fake.StatusM[id] = syncthing.FolderStatus{State: "error", Error: "folder marker missing"}
	tick(t, e)
	tick(t, e)
	if len(e.fake.Scans) != 0 {
		t.Fatalf("scanned while the marker is missing: %v", e.fake.Scans)
	}
	setMarker(t, dir, true)
	tick(t, e)
	tick(t, e)
	if got := countOf(e.fake.Scans, id); got != 1 {
		t.Fatalf("data folder scanned %d times after the marker returned, want 1 (scans %v)", got, e.fake.Scans)
	}
}

// An error with the marker present (e.g. minDiskFree) is only looked at on
// the first Tick after start, not on every Tick; FolderStatus is not asked
// again either, as it is expensive in Syncthing.
func TestTickRescansErrorFolderOnlyOnce(t *testing.T) {
	e, dir, id := recoveredEnv(t)
	setMarker(t, dir, true)
	e.fake.StatusM[id] = syncthing.FolderStatus{State: "error", Error: "insufficient space"}
	tick(t, e)
	e.fake.Calls = nil
	tick(t, e)
	tick(t, e)
	if got := countOf(e.fake.Scans, id); got != 1 {
		t.Fatalf("data folder scanned %d times, want 1 (scans %v)", got, e.fake.Scans)
	}
	if n := countOf(e.fake.Calls, "FolderStatus"); n != 0 {
		t.Fatalf("FolderStatus asked %d times on later Ticks, want 0", n)
	}
}

func TestTickSkipsRescanOfHealthyFolder(t *testing.T) {
	e, dir, id := recoveredEnv(t)
	setMarker(t, dir, true)
	e.fake.StatusM[id] = syncthing.FolderStatus{State: "idle"}
	tick(t, e)
	if len(e.fake.Scans) != 0 {
		t.Fatalf("healthy folder scanned: %v", e.fake.Scans)
	}
}

// A failed Scan is logged, does not fail the Tick, and is retried next Tick.
func TestTickRescanFailureIsLoggedAndRetried(t *testing.T) {
	e, dir, id := recoveredEnv(t)
	logBuf := captureLog(e)
	setMarker(t, dir, true)
	e.fake.StatusM[id] = syncthing.FolderStatus{State: "error"}
	tick(t, e) // creates the folders; the pool is checked for the first time
	e.fake.Scans = nil
	e.m.markerSeen = map[string]bool{} // as after a daemon restart
	e.fake.Fail["Scan"] = errors.New("boom")
	tick(t, e)
	if !strings.Contains(logBuf.String(), "rescan of recovered pool folder failed") {
		t.Fatalf("failure not logged:\n%s", logBuf)
	}
	tick(t, e)
	if got := countOf(e.fake.Scans, id); got != 1 {
		t.Fatalf("scans after the failed one: %d, want 1 retry (scans %v)", got, e.fake.Scans)
	}
}

// Review finding 2: a member pool whose logs are gone (deleted locally) is
// held like one with an unreadable ledger, instead of being reconciled with
// no members and no ignores.
func TestTickHoldsMemberPoolWithEmptyLedger(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	data, ctl := e.fake.FoldersM[DataFolderID(id)], e.fake.FoldersM[CtlFolderID(id)]
	e.fake.IgnoresM[DataFolderID(id)] = []string{"(?d)kept"}
	logDir := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName)
	noErr(t, os.Rename(logDir, logDir+".bak"))
	log := captureLog(e)
	tick(t, e)
	for _, want := range []syncthing.Folder{data, ctl} {
		if got, ok := e.fake.FoldersM[want.ID]; !ok || !folderEqual(got, want, self) {
			t.Fatalf("folder %s of a pool without logs changed: %+v", want.ID, got)
		}
	}
	if got := e.fake.IgnoresM[DataFolderID(id)]; !slices.Equal(got, []string{"(?d)kept"}) {
		t.Fatalf("ignores changed: %q", got)
	}
	if !strings.Contains(log.String(), "no pool log") {
		t.Fatalf("not logged: %s", log)
	}
	noErr(t, os.Rename(logDir+".bak", logDir))
	tick(t, e)
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(id)], peer) {
		t.Fatal("pool not managed again once its logs are back")
	}
}

// Review finding 3: the daemon died between appending `left` and saving
// status leaving. The next Tick must finish the leave, not report a removal.
func TestTickCrashAfterLeftAppendResumesLeaving(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	e.clock.Advance(time.Minute)
	left := appendAs(t, e, id, self, ledger.TypeLeft, nil) // store still says member
	e.clock.Advance(time.Minute)
	log := captureLog(e)
	tick(t, e)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusLeaving || !p.LeftAt.Equal(left.At) {
		t.Fatalf("status %s left_at %v, want leaving at %v", p.Status, p.LeftAt, left.At)
	}
	if strings.Contains(log.String(), "was removed from the pool") {
		t.Fatalf("leave reported as removal: %s", log)
	}
	if !sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], peer) {
		t.Fatal("ctl folder must stay shared until a peer has the `left` event")
	}
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; ok {
		t.Fatal("data folder kept while leaving")
	}
}

// appendRaw writes ev into its author's log as if it had arrived through
// Syncthing; unlike appendAs it keeps ev's lamport, so tests can build
// concurrent events.
func appendRaw(t *testing.T, e *env, id string, ev ledger.Event) {
	t.Helper()
	ev.V = ledger.FormatVersion
	line, err := json.Marshal(ev)
	noErr(t, err)
	dir := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName)
	noErr(t, os.MkdirAll(dir, 0o700))
	f, err := os.OpenFile(filepath.Join(dir, ev.Device+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	noErr(t, err)
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	noErr(t, err)
}

// mutualRemovalEnv is device A of the review's finding 1: pool with A, B, C;
// A and B, partitioned, remove each other at the same lamport, and A's
// removal of B sorts first, so A stays. C first learned only B's removal of
// A and offers A the notice for it.
func mutualRemovalEnv(t *testing.T) (e *env, id string, b, c string, bRemovesA ledger.Event) {
	t.Helper()
	a := testDevice(1)
	b, c = testDevice(2), testDevice(3)
	e = newEnv(t, a)
	id = createWithPeer(t, e, a, b)
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: c, Name: "C"})
	tick(t, e)
	noErr(t, e.m.RemoveMember(context.Background(), "p", b[:7]))
	aRemovesB := state(t, e, id).RemovedLamport[b]
	bRemovesA = ledger.Event{Seq: 1, Lamport: aRemovesB, Device: b, At: e.clock.Now(), Type: ledger.TypeRemoved,
		Data: []byte(`{"device":"` + a + `"}`)}
	tick(t, e)
	e.fake.PendingFld[RemovedFolderID(id)] = noticeOffer(invite.RemovedLabel(map[string]uint64{a: bRemovesA.Lamport}), c)
	tick(t, e)
	return e, id, b, c, bRemovesA
}

// Review finding 1, the exact sequence: A acts on C's notice (provisional
// removal), then B's log arrives and shows that B's removal of A lost. A
// must become a member again, sharing ctl and data with C.
func TestTickNoticeRemovalRevertedWhenItLostInLedger(t *testing.T) {
	e, id, _, c, bRemovesA := mutualRemovalEnv(t)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusRemoved || p.RemovedNotice != bRemovesA.Lamport {
		t.Fatalf("after notice: status %s notice %d", p.Status, p.RemovedNotice)
	}
	if _, ok := e.fake.FoldersM[DataFolderID(id)]; ok {
		t.Fatal("data folder kept after the notice")
	}
	if !sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], c) {
		t.Fatal("ctl folder dropped on a notice-only removal")
	}
	tick(t, e) // nothing new in the ledger: stays provisional
	if p, _ := e.store.Get(id); p.Status != store.StatusRemoved {
		t.Fatalf("status = %s", p.Status)
	}

	appendRaw(t, e, id, bRemovesA) // B's log arrives via C
	log := captureLog(e)
	tick(t, e)
	p, _ = e.store.Get(id)
	if p.Status != store.StatusMember || p.RemovedNotice != 0 {
		t.Fatalf("status %s notice %d, want member again", p.Status, p.RemovedNotice)
	}
	if !sharedWithDev(e.fake.FoldersM[DataFolderID(id)], c) || !sharedWithDev(e.fake.FoldersM[CtlFolderID(id)], c) {
		t.Fatal("pool not synced with C again")
	}
	if !strings.Contains(log.String(), "removal did not take effect") {
		t.Fatalf("return to member not logged: %s", log)
	}
	// C, lagging, offers the same notice again: dismissed, no flip back
	e.fake.PendingFld[RemovedFolderID(id)] = noticeOffer(invite.RemovedLabel(map[string]uint64{e.m.d.Self: bRemovesA.Lamport}), c)
	tick(t, e)
	if p, _ := e.store.Get(id); p.Status != store.StatusMember {
		t.Fatalf("a lost removal's notice flipped the device again: %s", p.Status)
	}
	if _, ok := e.fake.PendingFld[RemovedFolderID(id)]; ok {
		t.Fatal("notice of a lost removal not dismissed")
	}
}

// Review finding 1: when the ledger confirms the removal, it becomes final
// and the control folder goes too.
func TestTickNoticeRemovalConfirmedByLedger(t *testing.T) {
	e, id, _, c, _ := mutualRemovalEnv(t)
	appendAs(t, e, id, c, ledger.TypeRemoved, ledger.RemovedData{Device: e.m.d.Self}) // C really removes A
	tick(t, e)
	p, _ := e.store.Get(id)
	if p.Status != store.StatusRemoved || p.RemovedNotice != 0 {
		t.Fatalf("status %s notice %d, want final removal", p.Status, p.RemovedNotice)
	}
	if _, ok := e.fake.FoldersM[CtlFolderID(id)]; ok {
		t.Fatal("ctl folder kept after a confirmed removal")
	}
}

// Review finding 4: a Tick that changes nothing logs nothing at Info.
func TestTickSilentInSteadyState(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	log := captureLog(e)
	tick(t, e)
	if !strings.Contains(log.String(), "configured folder") || !strings.Contains(log.String(), DataFolderID(id)) {
		t.Fatalf("first tick did not log its changes:\n%s", log)
	}
	e.fake.IgnoresM[DataFolderID(id)] = state(t, e, id).Ignores // as Syncthing reads .stignore back
	log.Reset()
	tick(t, e)
	tick(t, e)
	if log.Len() != 0 {
		t.Fatalf("steady-state ticks logged:\n%s", log)
	}
}

// Review minor 14: a path-conflict pause is logged once when it starts and
// once when it ends, and `status` shows why the pool is paused.
func TestTickPathConflictLoggedOnceAndShown(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	res := mustCreate(t, e, "outer", filepath.Join(e.home, "o"))
	inner := store.Pool{ID: "abcdabcdabcdabcd", Name: "inner", Path: filepath.Join(e.home, "o", "i"), Status: store.StatusMember}
	noErr(t, os.MkdirAll(inner.Path, 0o755))
	putPool(t, e, inner)
	appendAs(t, e, inner.ID, self, ledger.TypeCreated, ledger.CreatedData{Name: "inner", Secret: []byte("s")})
	log := captureLog(e)
	tick(t, e)
	tick(t, e)
	tick(t, e)
	if n := strings.Count(log.String(), "overlaps another pool"); n != 2 { // one line per pool
		t.Fatalf("pause logged %d times, want once per pool:\n%s", n, log)
	}
	list, err := e.m.ListPools(context.Background())
	noErr(t, err)
	for _, s := range list {
		if !strings.Contains(s.Error, "overlaps another pool") {
			t.Fatalf("status of %s does not say why it is paused: %+v", s.Name, s)
		}
	}
	mustLeave(t, e, "inner")
	log.Reset()
	tick(t, e)
	tick(t, e)
	if n := strings.Count(log.String(), "pool problem resolved"); n != 1 {
		t.Fatalf("resolution logged %d times:\n%s", n, log)
	}
	if e.fake.FoldersM[DataFolderID(res.Pool.ID)].Paused {
		t.Fatal("outer pool still paused")
	}
	list, _ = e.m.ListPools(context.Background())
	if list[0].Error != "" {
		t.Fatalf("resolved problem still shown: %+v", list[0])
	}
}

// Review finding 4: status transitions of use cases are logged at Info.
func TestUseCasesLogStatusTransitions(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	log := captureLog(e)
	id := createWithPeer(t, e, self, peer)
	mustLeave(t, e, "p")
	for _, want := range []string{"created pool", "leaving pool", id} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
}

// Review follow-up M2: a provisional removal that the ledger neither confirms
// nor refutes within removal_notice_s (counted from when it became
// provisional, persisted across restarts) becomes final.
func TestTickProvisionalRemovalExpires(t *testing.T) {
	e, id, _, c, _ := mutualRemovalEnv(t)
	p, _ := e.store.Get(id)
	if !p.RemovedNoticeAt.Equal(e.clock.Now()) {
		t.Fatalf("RemovedNoticeAt = %v, want %v", p.RemovedNoticeAt, e.clock.Now())
	}
	e.clock.Advance(e.m.cfg.RemovalNotice() - time.Second)
	e.reopen(t)
	tick(t, e)
	if p, _ := e.store.Get(id); p.RemovedNotice == 0 {
		t.Fatal("provisional removal ended early")
	}
	e.clock.Advance(time.Second)
	log := captureLog(e)
	tick(t, e)
	p, _ = e.store.Get(id)
	if p.Status != store.StatusRemoved || p.RemovedNotice != 0 || !p.RemovedNoticeAt.IsZero() {
		t.Fatalf("status %s notice %d at %v, want final removal", p.Status, p.RemovedNotice, p.RemovedNoticeAt)
	}
	if _, ok := e.fake.FoldersM[CtlFolderID(id)]; ok {
		t.Fatal("ctl folder kept after the provisional removal expired")
	}
	if _, ok := e.fake.DevicesM[c]; ok {
		t.Fatal("member device kept although no pool needs it")
	}
	if !strings.Contains(log.String(), "treating the removal as final") {
		t.Fatalf("not logged: %s", log)
	}
}

// Follow-up M3: end to end, the user's .stignore lands in the state dir.
func TestTickBacksUpUserIgnoreFileIntoStateDir(t *testing.T) {
	e := newEnv(t, testDevice(1))
	dir := filepath.Join(e.home, "p")
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, ".stignore"), []byte("mine\n"), 0o644))
	res := mustCreate(t, e, "p", dir)
	tick(t, e)
	b, err := os.ReadFile(filepath.Join(e.paths.StateDir(), "ignore-backups", res.Pool.ID+".stignore"))
	if err != nil || string(b) != "mine\n" {
		t.Fatalf("backup = %q, %v", b, err)
	}
}

func mustLeave(t *testing.T, e *env, ref string) {
	t.Helper()
	_, err := e.m.LeavePool(context.Background(), ref)
	noErr(t, err)
}

// A missing marker means a missing disk only after Syncthing has made it once.
func TestMarkerPending(t *testing.T) {
	e, dir, id := recoveredEnv(t)
	pending := func() bool {
		t.Helper()
		ps, err := e.m.BackupPools(context.Background())
		noErr(t, err)
		return ps[0].MarkerPending
	}
	tick(t, e)
	if !pending() {
		t.Fatal("Syncthing has not made it yet")
	}
	setMarker(t, dir, true)
	tick(t, e)
	if pending() {
		t.Fatal("it is there")
	}
	setMarker(t, dir, false)
	tick(t, e)
	if pending() {
		t.Fatal("the folder is gone, not new")
	}
	p, ok := e.m.d.Store.Get(strings.TrimPrefix(id, "bk-"))
	if s, err := store.Open(e.paths.StateFile); !ok || err != nil || s.Pools()[0].MarkerPending || p.MarkerPending {
		t.Fatalf("not stored: %+v %v", p, err)
	}
}
