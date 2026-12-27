package pool

import (
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func newTestGuard() (*Guard, *fakeClock) {
	c := newClock()
	return NewGuard(GuardConfig{ProbeTimeout: time.Minute, BanTime: 10 * time.Minute}, c.Now), c
}

func offer(poolID, dev, label string) map[string]syncthing.PendingFolder {
	return map[string]syncthing.PendingFolder{JoinFolderID(poolID): {OfferedBy: map[string]syncthing.PendingFolderOffer{dev: {Label: label}}}}
}

func target(poolID string, secret []byte, open bool, members ...string) map[string]JoinTarget {
	return map[string]JoinTarget{poolID: {PoolID: poolID, Secret: secret, Open: open, IsMember: func(d string) bool { return slices.Contains(members, d) }}}
}

// mergeFolders combines several pending-folder maps (e.g. several offer()
// calls for different pools) into one, as Syncthing would report them
// together.
func mergeFolders(ms ...map[string]syncthing.PendingFolder) map[string]syncthing.PendingFolder {
	out := map[string]syncthing.PendingFolder{}
	for _, m := range ms {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// targets combines several JoinTarget entries into the map Evaluate expects.
func targets(entries ...JoinTarget) map[string]JoinTarget {
	out := map[string]JoinTarget{}
	for _, e := range entries {
		out[e.PoolID] = e
	}
	return out
}

func name(string) string { return "lap" }

func noOneIsMember(string) bool { return false }

func TestGuardAcceptsValidProof(t *testing.T) {
	g, _ := newTestGuard()
	joiner := testDevice(5)
	secret := []byte("0123456789abcdef0123456789abcdef")
	g.Consider(map[string]syncthing.PendingDevice{joiner: {Name: "lap"}})
	if !g.IsCandidate(joiner) || g.Candidates()[joiner] != "lap" {
		t.Fatal("pending device not a candidate")
	}
	label := invite.JoinLabel(invite.Proof(secret, "pid", joiner))
	v := g.Evaluate(offer("pid", joiner, label), target("pid", secret, true), name)
	if len(v.Accept) != 1 || v.Accept[0] != (Acceptance{PoolID: "pid", Device: joiner, Name: "lap"}) || len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("verdict = %+v", v)
	}
}

func TestGuardDropsAndBansBadProof(t *testing.T) {
	g, clock := newTestGuard()
	joiner := testDevice(5)
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	v := g.Evaluate(offer("pid", joiner, invite.JoinLabel("wrong")), target("pid", []byte("s"), true), name)
	if len(v.Accept) != 0 || !slices.Equal(v.Ban, []string{joiner}) || g.IsCandidate(joiner) || !g.Banned(joiner) {
		t.Fatalf("verdict = %+v banned=%v", v, g.Banned(joiner))
	}
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	if g.IsCandidate(joiner) {
		t.Fatal("banned device became candidate again")
	}
	clock.Advance(11 * time.Minute)
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	if !g.IsCandidate(joiner) {
		t.Fatal("ban did not expire")
	}
}

func TestGuardRejectsClosedPool(t *testing.T) {
	g, _ := newTestGuard()
	joiner := testDevice(5)
	secret := []byte("s")
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	v := g.Evaluate(offer("pid", joiner, invite.JoinLabel(invite.Proof(secret, "pid", joiner))), target("pid", secret, false), name)
	if len(v.Accept) != 0 || !slices.Equal(v.Ban, []string{joiner}) || !g.Banned(joiner) {
		t.Fatalf("closed pool accepted: %+v banned=%v", v, g.Banned(joiner))
	}
}

func TestGuardIgnoresForeignPoolsAndKnownDevices(t *testing.T) {
	g, _ := newTestGuard()
	known := testDevice(6) // member of another pool, not a candidate
	v := g.Evaluate(offer("pid", known, invite.JoinLabel("bad")), target("pid", []byte("s"), true), name)
	if len(v.Accept) != 0 || len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("known device must not be dropped: %+v", v)
	}
	v = g.Evaluate(offer("other", known, "x"), target("pid", []byte("s"), true), name)
	if len(v.Accept)+len(v.Drop)+len(v.Ban) != 0 {
		t.Fatalf("offer for unknown pool handled: %+v", v)
	}
}

func TestGuardSkipsExistingMembers(t *testing.T) {
	g, _ := newTestGuard()
	m := testDevice(5)
	secret := []byte("s")
	v := g.Evaluate(offer("pid", m, invite.JoinLabel(invite.Proof(secret, "pid", m))), target("pid", secret, true, m), name)
	if len(v.Accept) != 0 || len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("existing member accepted or dropped: %+v", v)
	}
}

// A candidate that never offers a join folder is dropped after the probe
// timeout, but not banned (E2E finding B1: after `leave` the former member
// shows up as such a candidate, and its re-join must not be blocked for
// join_ban_s). It only rests for a short cooldown.
func TestGuardCandidateTimeoutDropsWithoutBan(t *testing.T) {
	g, clock := newTestGuard()
	d := testDevice(5)
	g.Consider(map[string]syncthing.PendingDevice{d: {}})
	clock.Advance(30 * time.Second)
	if v := g.Evaluate(nil, nil, name); len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("dropped too early: %+v", v)
	}
	clock.Advance(31 * time.Second)
	v := g.Evaluate(nil, nil, name)
	if !slices.Equal(v.Drop, []string{d}) || len(v.Ban) != 0 || g.Banned(d) || g.IsCandidate(d) {
		t.Fatalf("idle candidate: verdict %+v banned=%v candidate=%v", v, g.Banned(d), g.IsCandidate(d))
	}
}

// The cooldown after an idle drop keeps two devices that each hold the other
// as a candidate (both sides right after a leave) from re-adding each other
// forever; it lasts the probe timeout, never longer than a ban.
func TestGuardIdleDropCooldown(t *testing.T) {
	g, clock := newTestGuard()
	d := testDevice(5)
	g.Consider(map[string]syncthing.PendingDevice{d: {}})
	clock.Advance(61 * time.Second)
	g.Evaluate(nil, nil, name)
	if g.Consider(map[string]syncthing.PendingDevice{d: {}}) || g.IsCandidate(d) {
		t.Fatal("idle-dropped device came straight back")
	}
	clock.Advance(time.Minute)
	if !g.Consider(map[string]syncthing.PendingDevice{d: {}}) {
		t.Fatal("device still blocked after the cooldown")
	}
	secret := []byte("s")
	v := g.Evaluate(offer("pid", d, invite.JoinLabel(invite.Proof(secret, "pid", d))), target("pid", secret, true), name)
	if len(v.Accept) != 1 || len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("re-joining device not accepted: %+v", v)
	}

	short := NewGuard(GuardConfig{ProbeTimeout: time.Minute, BanTime: 5 * time.Second}, clock.Now)
	short.Consider(map[string]syncthing.PendingDevice{d: {}})
	clock.Advance(61 * time.Second)
	short.Evaluate(nil, nil, name)
	clock.Advance(5 * time.Second)
	if !short.Consider(map[string]syncthing.PendingDevice{d: {}}) {
		t.Fatal("cooldown outlasted the ban time")
	}
}

func TestGuardRejectsMissingProof(t *testing.T) {
	g, _ := newTestGuard()
	joiner := testDevice(5)
	secret := []byte("s")
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	v := g.Evaluate(offer("pid", joiner, ""), target("pid", secret, true), name)
	if len(v.Accept) != 0 || !slices.Equal(v.Ban, []string{joiner}) || !g.Banned(joiner) {
		t.Fatalf("missing proof accepted: %+v", v)
	}
}

func TestGuardRejectsProofForDifferentPool(t *testing.T) {
	g, _ := newTestGuard()
	joiner := testDevice(5)
	secret := []byte("s")
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	// Proof is valid for pool "other", not for the pool it is offered to ("pid").
	label := invite.JoinLabel(invite.Proof(secret, "other", joiner))
	v := g.Evaluate(offer("pid", joiner, label), target("pid", secret, true), name)
	if len(v.Accept) != 0 || !slices.Equal(v.Ban, []string{joiner}) || !g.Banned(joiner) {
		t.Fatalf("cross-pool proof accepted: %+v", v)
	}
}

// TestGuardAcceptsDeviceWithOneValidAndOneInvalidOffer checks that a device
// offering to several pools at once is accepted for every pool where its
// proof is valid, and is NOT dropped/banned just because one of its other
// offers is bad. The bad pool ("aaa") sorts before the good pool ("zzz"),
// so a folder-order-dependent implementation would process the bad offer
// first.
func TestGuardAcceptsDeviceWithOneValidAndOneInvalidOffer(t *testing.T) {
	g, _ := newTestGuard()
	d := testDevice(5)
	goodSecret := []byte("good-secret")
	g.Consider(map[string]syncthing.PendingDevice{d: {Name: "lap"}})

	pending := mergeFolders(
		offer("aaa", d, invite.JoinLabel("garbled")),
		offer("zzz", d, invite.JoinLabel(invite.Proof(goodSecret, "zzz", d))),
	)
	ts := targets(
		JoinTarget{PoolID: "aaa", Secret: []byte("aaa-secret"), Open: true, IsMember: noOneIsMember},
		JoinTarget{PoolID: "zzz", Secret: goodSecret, Open: true, IsMember: noOneIsMember},
	)
	v := g.Evaluate(pending, ts, name)
	if len(v.Accept) != 1 || v.Accept[0] != (Acceptance{PoolID: "zzz", Device: d, Name: "lap"}) || len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("verdict = %+v", v)
	}
	if g.Banned(d) || !g.IsCandidate(d) {
		t.Fatalf("device with a valid offer must not be banned: banned=%v candidate=%v", g.Banned(d), g.IsCandidate(d))
	}
}

// TestGuardAcceptsDeviceWithOneValidAndOneInvalidOfferReverseOrder is the
// same scenario with the good pool ("aaa") sorting before the bad pool
// ("zzz"), to make sure the outcome does not depend on which offer is
// processed first.
func TestGuardAcceptsDeviceWithOneValidAndOneInvalidOfferReverseOrder(t *testing.T) {
	g, _ := newTestGuard()
	d := testDevice(5)
	goodSecret := []byte("good-secret")
	g.Consider(map[string]syncthing.PendingDevice{d: {Name: "lap"}})

	pending := mergeFolders(
		offer("aaa", d, invite.JoinLabel(invite.Proof(goodSecret, "aaa", d))),
		offer("zzz", d, invite.JoinLabel("garbled")),
	)
	ts := targets(
		JoinTarget{PoolID: "aaa", Secret: goodSecret, Open: true, IsMember: noOneIsMember},
		JoinTarget{PoolID: "zzz", Secret: []byte("zzz-secret"), Open: true, IsMember: noOneIsMember},
	)
	v := g.Evaluate(pending, ts, name)
	if len(v.Accept) != 1 || v.Accept[0] != (Acceptance{PoolID: "aaa", Device: d, Name: "lap"}) || len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("verdict = %+v", v)
	}
	if g.Banned(d) || !g.IsCandidate(d) {
		t.Fatalf("device with a valid offer must not be banned: banned=%v candidate=%v", g.Banned(d), g.IsCandidate(d))
	}
}

// TestGuardRejectsReplayedProofFromDifferentDevice checks that a proof
// computed for device A cannot be replayed by device B: Proof binds the
// device ID into the HMAC, so presenting it under a different offering
// device must fail and get that device banned.
func TestGuardRejectsReplayedProofFromDifferentDevice(t *testing.T) {
	g, _ := newTestGuard()
	deviceA := testDevice(5)
	deviceB := testDevice(7)
	secret := []byte("s")
	g.Consider(map[string]syncthing.PendingDevice{deviceB: {}})
	label := invite.JoinLabel(invite.Proof(secret, "pid", deviceA))
	v := g.Evaluate(offer("pid", deviceB, label), target("pid", secret, true), name)
	if len(v.Accept) != 0 || !slices.Equal(v.Ban, []string{deviceB}) || !g.Banned(deviceB) {
		t.Fatalf("replayed proof accepted: %+v", v)
	}
}

// TestGuardRejectsProofFromRotatedSecret checks that a proof made with a
// superseded pool secret is rejected once the secret has rotated.
func TestGuardRejectsProofFromRotatedSecret(t *testing.T) {
	g, _ := newTestGuard()
	joiner := testDevice(5)
	oldSecret := []byte("old-secret-bytes")
	newSecret := []byte("new-secret-bytes")
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	label := invite.JoinLabel(invite.Proof(oldSecret, "pid", joiner))
	v := g.Evaluate(offer("pid", joiner, label), target("pid", newSecret, true), name)
	if len(v.Accept) != 0 || !slices.Equal(v.Ban, []string{joiner}) || !g.Banned(joiner) {
		t.Fatalf("proof made with rotated-out secret accepted: %+v", v)
	}
}

// TestGuardRejectsEmptySecret checks that a pool target with an empty
// (misconfigured) secret never accepts any proof.
func TestGuardRejectsEmptySecret(t *testing.T) {
	g, _ := newTestGuard()
	joiner := testDevice(5)
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	label := invite.JoinLabel(invite.Proof([]byte("whatever"), "pid", joiner))
	v := g.Evaluate(offer("pid", joiner, label), target("pid", nil, true), name)
	if len(v.Accept) != 0 || !slices.Equal(v.Ban, []string{joiner}) || !g.Banned(joiner) {
		t.Fatalf("empty pool secret accepted a proof: %+v", v)
	}
}

// TestGuardNilIsMemberFailsClosed checks that a JoinTarget with a nil
// IsMember func is treated as "everyone is a member" (fail closed) instead
// of panicking, so an offer is simply skipped rather than ever accepted.
func TestGuardNilIsMemberFailsClosed(t *testing.T) {
	g, _ := newTestGuard()
	joiner := testDevice(5)
	secret := []byte("s")
	g.Consider(map[string]syncthing.PendingDevice{joiner: {}})
	label := invite.JoinLabel(invite.Proof(secret, "pid", joiner))
	ts := map[string]JoinTarget{"pid": {PoolID: "pid", Secret: secret, Open: true, IsMember: nil}}
	v := g.Evaluate(offer("pid", joiner, label), ts, name)
	if len(v.Accept) != 0 || len(v.Drop) != 0 || len(v.Ban) != 0 {
		t.Fatalf("nil IsMember was not treated as fail-closed: %+v", v)
	}
	if !g.IsCandidate(joiner) || g.Banned(joiner) {
		t.Fatal("nil IsMember must not ban a candidate")
	}
}

// A device let back in after its cooldown is judged afresh: an invalid
// proof then bans it like any other candidate.
func TestGuardBansInvalidProofAfterCooldown(t *testing.T) {
	g, clock := newTestGuard()
	d := testDevice(5)
	g.Consider(map[string]syncthing.PendingDevice{d: {}})
	clock.Advance(61 * time.Second)
	if v := g.Evaluate(nil, nil, name); !slices.Equal(v.Drop, []string{d}) || len(v.Ban) != 0 {
		t.Fatalf("setup: idle drop = %+v", v)
	}
	clock.Advance(time.Minute)
	if !g.Consider(map[string]syncthing.PendingDevice{d: {}}) {
		t.Fatal("setup: device not taken on after the cooldown")
	}
	v := g.Evaluate(offer("pid", d, invite.JoinLabel("forged")), target("pid", []byte("s"), true), name)
	if len(v.Accept) != 0 || len(v.Drop) != 0 || !slices.Equal(v.Ban, []string{d}) || !g.Banned(d) {
		t.Fatalf("forged proof after cooldown: verdict %+v banned=%v", v, g.Banned(d))
	}
}

// Forget clears a pending cooldown too, so a device the Manager forgets is
// not held back by an earlier idle drop.
func TestGuardForgetClearsCooldown(t *testing.T) {
	g, clock := newTestGuard()
	d := testDevice(5)
	g.Consider(map[string]syncthing.PendingDevice{d: {}})
	clock.Advance(61 * time.Second)
	g.Evaluate(nil, nil, name)
	g.Forget(d)
	if !g.Consider(map[string]syncthing.PendingDevice{d: {}}) || !g.IsCandidate(d) {
		t.Fatal("Forget left the cooldown in place")
	}
}

// TestGuardBansDoNotAccumulate checks that expired bans are purged eagerly
// (at the start of Evaluate) instead of only being cleaned up lazily by
// Banned, so the ban map does not grow without bound.
func TestGuardBansDoNotAccumulate(t *testing.T) {
	g, clock := newTestGuard()
	for n := byte(1); n <= 3; n++ {
		d := testDevice(n)
		g.Consider(map[string]syncthing.PendingDevice{d: {}})
		g.Evaluate(offer("pid", d, invite.JoinLabel("bad")), target("pid", []byte("s"), true), name)
	}
	if len(g.bans) != 3 {
		t.Fatalf("expected 3 bans, got %d", len(g.bans))
	}
	clock.Advance(11 * time.Minute)
	g.Evaluate(nil, nil, name)
	if len(g.bans) != 0 {
		t.Fatalf("expired bans not purged from the map: %d remain", len(g.bans))
	}
}

func TestGuardForget(t *testing.T) {
	g, _ := newTestGuard()
	d := testDevice(5)
	g.Consider(map[string]syncthing.PendingDevice{d: {}})
	g.Forget(d)
	if g.IsCandidate(d) || g.Banned(d) {
		t.Fatal("Forget must clear candidate state without banning")
	}
}

// Review minor 17: a peer generating fresh certificates cannot grow the
// candidate list (and Syncthing's device list) without bound: past
// maxCandidates the oldest candidate is dropped (not banned: it offered
// nothing invalid; it rests like an expired probe and is reported in the
// next verdict).
func TestGuardCapsCandidates(t *testing.T) {
	g, clock := newTestGuard()
	var first []string
	for n := 0; n < maxCandidates; n++ {
		d := testDevice(byte(n + 1))
		first = append(first, d)
		g.Consider(map[string]syncthing.PendingDevice{d: {}})
		clock.Advance(time.Second)
	}
	newer := map[string]syncthing.PendingDevice{testDevice(200): {}, testDevice(201): {}}
	g.Consider(newer)
	if got := len(g.Candidates()); got != maxCandidates {
		t.Fatalf("%d candidates, want the cap %d", got, maxCandidates)
	}
	for d := range newer {
		if !g.IsCandidate(d) {
			t.Fatal("newest pending device not a candidate")
		}
	}
	if g.IsCandidate(first[0]) || g.IsCandidate(first[1]) || !g.IsCandidate(first[2]) {
		t.Fatal("not the two oldest candidates evicted")
	}
	g.Consider(map[string]syncthing.PendingDevice{first[0]: {}})
	if g.IsCandidate(first[0]) {
		t.Fatal("evicted device came straight back")
	}
	v := g.Evaluate(nil, nil, name)
	if !slices.Contains(v.Drop, first[0]) || !slices.Contains(v.Drop, first[1]) {
		t.Fatalf("evicted devices not reported for dismissal: %v", v.Drop)
	}
	if len(v.Ban) != 0 || g.Banned(first[0]) {
		t.Fatalf("evicted device banned: %v", v.Ban)
	}
	if v := g.Evaluate(nil, nil, name); len(v.Drop) != 0 {
		t.Fatalf("evictions reported twice: %v", v.Drop)
	}
}
