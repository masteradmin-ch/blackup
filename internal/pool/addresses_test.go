package pool

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
)

func poolState(t *testing.T, e *env, id string) ledger.PoolState {
	t.Helper()
	st, err := ledger.Open(CtlDir(e.paths.PoolsDir, id), e.m.d.Self).State()
	noErr(t, err)
	return st
}

func TestTickAnnouncesConfiguredAddresses(t *testing.T) {
	e := newEnv(t, testDevice(1))
	e.m.cfg.AnnounceAddresses = []string{"tcp://hub:22000"}
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	st := poolState(t, e, res.Pool.ID)
	if !slices.Equal(st.Addresses[e.m.d.Self], []string{"tcp://hub:22000"}) {
		t.Fatalf("addresses = %v", st.Addresses)
	}
	seq := st.LastSeq[e.m.d.Self]
	tick(t, e)
	if got := poolState(t, e, res.Pool.ID).LastSeq[e.m.d.Self]; got != seq {
		t.Fatalf("second tick appended again (seq %d -> %d)", seq, got)
	}
}

func TestTickAnnounceClearsWhenConfigEmptied(t *testing.T) {
	e := newEnv(t, testDevice(1))
	e.m.cfg.AnnounceAddresses = []string{"tcp://hub:22000"}
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	tick(t, e)
	e.m.cfg.AnnounceAddresses = nil
	tick(t, e)
	st := poolState(t, e, res.Pool.ID)
	if _, ok := st.Addresses[e.m.d.Self]; ok {
		t.Fatalf("addresses still set: %v", st.Addresses)
	}
	seq := st.LastSeq[e.m.d.Self]
	tick(t, e)
	if poolState(t, e, res.Pool.ID).LastSeq[e.m.d.Self] != seq {
		t.Fatal("empty list re-announced on every tick")
	}
}

func TestTickNoAnnounceWithoutConfig(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	seq := poolState(t, e, res.Pool.ID).LastSeq[e.m.d.Self]
	tick(t, e)
	if poolState(t, e, res.Pool.ID).LastSeq[e.m.d.Self] != seq {
		t.Fatal("appended addresses_set without configured addresses")
	}
}

func TestAnnounceReplacesOldAddresses(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x := testDevice(2)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	appendAs(t, e, res.Pool.ID, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	appendAs(t, e, res.Pool.ID, x, ledger.TypeAddressesSet, ledger.AddressesData{Addresses: []string{"tcp://old:22000"}})
	tick(t, e)
	if got := e.fake.DevicesM[x].Addresses; !slices.Equal(got, []string{"tcp://old:22000", "dynamic"}) {
		t.Fatalf("addresses = %v", got)
	}
	appendAs(t, e, res.Pool.ID, x, ledger.TypeAddressesSet, ledger.AddressesData{Addresses: []string{"tcp://new:22000"}})
	tick(t, e)
	if got := e.fake.DevicesM[x].Addresses; !slices.Equal(got, []string{"tcp://new:22000", "dynamic"}) {
		t.Fatalf("addresses = %v, want only the new one", got)
	}
}

func TestTickAnnounceWaitsForControlFolderAndLogsOnce(t *testing.T) {
	e := newEnv(t, testDevice(1))
	a := testDevice(2)
	id, err := invite.NewPoolID()
	noErr(t, err)
	appendAs(t, e, id, a, ledger.TypeCreated, ledger.CreatedData{Name: "p", Secret: []byte("s"), CreatorName: "A"})
	appendAs(t, e, id, a, ledger.TypeJoined, ledger.JoinedData{Device: e.m.d.Self, Name: "me"})
	dir := filepath.Join(e.home, "p")
	noErr(t, os.MkdirAll(dir, 0o755))
	putPool(t, e, store.Pool{ID: id, Name: "p", Path: dir, Status: store.StatusMember, JoinedAt: e.clock.Now()})
	e.m.cfg.AnnounceAddresses = []string{"tcp://me:1"}
	buf := captureLog(e)
	tick(t, e) // no own log yet, control folder not idle: the gate refuses
	tick(t, e)
	if n := strings.Count(buf.String(), "announcing addresses waits"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf)
	}
	if _, ok := poolState(t, e, id).Addresses[e.m.d.Self]; ok {
		t.Fatal("announced despite the gate")
	}
}

// TestTickWarnsAboutDroppedAddressesOnce covers warnDroppedAddresses: a
// member's invalid announced address is dropped by the ledger (Task 31) and
// warned about once per pool, member and content, mirroring
// TestTickWarnsAboutIncludeOnce for #include lines.
func TestTickWarnsAboutDroppedAddressesOnce(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	log := captureLog(e)
	appendAs(t, e, id, peer, ledger.TypeAddressesSet, ledger.AddressesData{Addresses: []string{"http://x:1", "tcp://ok:1"}})
	tick(t, e)
	tick(t, e)
	if n := strings.Count(log.String(), "ignoring invalid addresses"); n != 1 {
		t.Fatalf("warnings = %d, want 1:\n%s", n, log)
	}
}

func TestSetDeviceAddressesSavesConfigAndReports(t *testing.T) {
	e := newEnv(t, testDevice(1))
	mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	v, err := e.m.SetDeviceAddresses(context.Background(), []string{" TCP://hub:22000 ", "quic://hub:22000"})
	noErr(t, err)
	want := []string{"quic://hub:22000", "tcp://hub:22000"}
	if !slices.Equal(v.Addresses, want) || len(v.Pools) != 1 || v.Pools[0].Announced {
		t.Fatalf("view = %+v", v)
	}
	cfg, err := config.Load(e.paths.ConfigFile)
	noErr(t, err)
	if !slices.Equal(cfg.AnnounceAddresses, want) {
		t.Fatalf("saved = %v", cfg.AnnounceAddresses)
	}
	tick(t, e)
	v, err = e.m.DeviceAddresses(context.Background())
	noErr(t, err)
	if !v.Pools[0].Announced {
		t.Fatalf("after tick: %+v", v)
	}
}

func TestSetDeviceAddressesRejectsInvalid(t *testing.T) {
	e := newEnv(t, testDevice(1))
	_, err := e.m.SetDeviceAddresses(context.Background(), []string{"tcp://ok:1", "http://bad:1"})
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "http://bad:1") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(e.paths.ConfigFile); !os.IsNotExist(err) {
		t.Fatal("config written despite invalid input")
	}
}

func TestClearDeviceAddresses(t *testing.T) {
	e := newEnv(t, testDevice(1))
	_, err := e.m.SetDeviceAddresses(context.Background(), []string{"tcp://h:1"})
	noErr(t, err)
	v, err := e.m.SetDeviceAddresses(context.Background(), nil)
	noErr(t, err)
	if v.Addresses == nil || len(v.Addresses) != 0 || v.Pools == nil {
		t.Fatalf("view = %#v", v)
	}
}

// TestSetDeviceAddressesAnnouncesNormalizedOnce covers the orchestrator's
// binding note on Task 34's review: SetDeviceAddresses must store the
// peeraddr.Normalize'd (deduped, sorted) list, both in config.json and in
// the live m.cfg, so unsorted/duplicate input still only produces one
// addresses_set append across ticks (like TestTickAnnouncesConfiguredAddresses).
func TestSetDeviceAddressesAnnouncesNormalizedOnce(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	_, err := e.m.SetDeviceAddresses(context.Background(), []string{"tcp://b:1", "tcp://a:1", "tcp://a:1"})
	noErr(t, err)
	tick(t, e)
	st := poolState(t, e, res.Pool.ID)
	if !slices.Equal(st.Addresses[e.m.d.Self], []string{"tcp://a:1", "tcp://b:1"}) {
		t.Fatalf("addresses = %v", st.Addresses)
	}
	seq := st.LastSeq[e.m.d.Self]
	tick(t, e)
	if got := poolState(t, e, res.Pool.ID).LastSeq[e.m.d.Self]; got != seq {
		t.Fatalf("second tick appended again (seq %d -> %d)", seq, got)
	}
}

// TestSetDeviceAddressesClearAnnouncesEmptyOnNextTick covers the same review
// note: clearing must take effect on the live manager immediately (not just
// on next daemon restart), so the very next Tick appends one addresses_set
// with an empty list, and no further tick repeats it.
func TestSetDeviceAddressesClearAnnouncesEmptyOnNextTick(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	_, err := e.m.SetDeviceAddresses(context.Background(), []string{"tcp://h:1"})
	noErr(t, err)
	tick(t, e)
	_, err = e.m.SetDeviceAddresses(context.Background(), nil)
	noErr(t, err)
	tick(t, e)
	st := poolState(t, e, res.Pool.ID)
	if _, ok := st.Addresses[e.m.d.Self]; ok {
		t.Fatalf("addresses still set: %v", st.Addresses)
	}
	seq := st.LastSeq[e.m.d.Self]
	tick(t, e)
	if poolState(t, e, res.Pool.ID).LastSeq[e.m.d.Self] != seq {
		t.Fatal("empty list re-announced on every tick")
	}
}

// TestTickAnnounceRetriesAfterLogLimitAndLogsOnce covers the orchestrator's
// binding addition (F13): an append that fails for a reason other than the
// sync gate (here: the pool log's lamport ceiling, ledger.ErrLogLimit) must
// also leave nothing appended, retry on a later Tick, and log the problem
// once (repeats at Debug, invisible to captureLog).
func TestTickAnnounceRetriesAfterLogLimitAndLogsOnce(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	writeCeilingLine(t, e, id, peer)
	e.m.cfg.AnnounceAddresses = []string{"tcp://hub:22000"}
	buf := captureLog(e)
	tick(t, e)
	tick(t, e)
	if n := strings.Count(buf.String(), "cannot announce addresses"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf)
	}
	if _, ok := poolState(t, e, id).Addresses[self]; ok {
		t.Fatal("announced despite the log limit")
	}
}

// P2-34c: after a failing announcement is lifted and succeeds, a later
// failure is logged again (the once-key is reset by the success).
func TestTickAnnounceLogsAgainAfterSuccess(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	writeCeilingLine(t, e, id, peer)
	e.m.cfg.AnnounceAddresses = []string{"tcp://hub:22000"}
	buf := captureLog(e)
	tick(t, e)
	tick(t, e)
	if n := strings.Count(buf.String(), "cannot announce addresses"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf)
	}
	ceiling := filepath.Join(CtlDir(e.paths.PoolsDir, id), ledger.LogDirName, peer+".jsonl")
	noErr(t, os.Remove(ceiling))
	tick(t, e)
	if got := poolState(t, e, id).Addresses[self]; !slices.Equal(got, []string{"tcp://hub:22000"}) {
		t.Fatalf("not announced after lifting the failure: %v", got)
	}
	writeCeilingLine(t, e, id, peer)
	e.m.cfg.AnnounceAddresses = []string{"tcp://other:22000"}
	tick(t, e)
	if n := strings.Count(buf.String(), "cannot announce addresses"); n != 2 {
		t.Fatalf("second failure logged %d times in total, want 2:\n%s", n, buf)
	}
}

// P2-34a: a failure whose cause went away without an append (the wanted
// list now equals the ledger) must not mute the next failure.
func TestTickAnnounceForgetsOnceWhenAlreadyInSync(t *testing.T) {
	self, peer := testDevice(1), testDevice(2)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, peer)
	tick(t, e)
	writeCeilingLine(t, e, id, peer)
	e.m.cfg.AnnounceAddresses = []string{"tcp://hub:22000"}
	buf := captureLog(e)
	tick(t, e)
	e.m.cfg.AnnounceAddresses = nil // equals the (empty) ledger entry
	tick(t, e)
	e.m.cfg.AnnounceAddresses = []string{"tcp://hub:22000"}
	tick(t, e)
	if n := strings.Count(buf.String(), "cannot announce addresses"); n != 2 {
		t.Fatalf("logged %d times, want 2:\n%s", n, buf)
	}
}

// P2-35: an unreadable ledger is logged, not silently shown as "pending".
func TestDeviceAddressesLogsLedgerError(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	e.m.cfg.AnnounceAddresses = []string{"tcp://me:1"}
	breakLedger(t, e, res.Pool.ID)
	buf := captureLog(e)
	v, err := e.m.DeviceAddresses(context.Background())
	noErr(t, err)
	if len(v.Pools) != 1 || v.Pools[0].Announced {
		t.Fatalf("view = %+v", v)
	}
	if !strings.Contains(buf.String(), "cannot read the pool ledger") {
		t.Fatalf("no warning logged:\n%s", buf)
	}
}

// A ledger error is warned about again after the ledger was readable in between.
func TestDeviceAddressesWarnsAgainAfterRecovery(t *testing.T) {
	e := newEnv(t, testDevice(1))
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	buf := captureLog(e)
	restore := breakLedger(t, e, res.Pool.ID)
	_, _ = e.m.DeviceAddresses(context.Background())
	_, _ = e.m.DeviceAddresses(context.Background())
	restore()
	_, _ = e.m.DeviceAddresses(context.Background())
	breakLedger(t, e, res.Pool.ID)
	_, _ = e.m.DeviceAddresses(context.Background())
	if n := strings.Count(buf.String(), "level=WARN msg=\"cannot read the pool ledger to report"); n != 2 {
		t.Fatalf("warned %d times, want 2:\n%s", n, buf)
	}
}
