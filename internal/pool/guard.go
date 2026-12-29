package pool

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// maxCandidates bounds the candidate list (see Guard.Consider).
const maxCandidates = 32

// GuardConfig controls how long unknown devices may probe before being
// dropped, and how long a device with an invalid join proof is banned.
type GuardConfig struct {
	ProbeTimeout time.Duration
	BanTime      time.Duration
}

// cooldown is how long an idle-dropped device is not taken on again: the
// probe timeout, but never longer than a ban.
func (c GuardConfig) cooldown() time.Duration { return min(c.ProbeTimeout, c.BanTime) }

// Guard decides about unknown devices that want to join a pool. It is not
// safe for concurrent use; the Manager serializes access.
type Guard struct {
	cfg        GuardConfig
	now        func() time.Time
	candidates map[string]candidate
	bans       map[string]time.Time // device -> ban expiry (invalid join proof)
	cooldowns  map[string]time.Time // device -> end of the pause after an idle drop
	evicted    []string             // dropped by the cap, reported by the next Evaluate
	added      uint64               // candidates added so far (insertion order)
}

type candidate struct {
	name  string
	since time.Time
	order uint64 // tie-breaker for equal since
}

// JoinTarget describes a pool we are a member of and can decide join offers
// for.
type JoinTarget struct {
	PoolID   string
	Secret   []byte
	Open     bool
	IsMember func(device string) bool
}

// Acceptance is a joining device whose proof checked out.
type Acceptance struct {
	PoolID string
	Device string
	Name   string
}

// Verdict is the result of one Evaluate call. Dropped and banned devices
// are both to be removed from Syncthing.
type Verdict struct {
	Accept []Acceptance
	// Drop: candidates that offered no join folder within the probe
	// timeout, or were evicted by the candidate cap. Not banned, only
	// paused for GuardConfig.cooldown.
	Drop []string
	// Ban: candidates whose join offers were all invalid (wrong or old
	// proof, closed pool). Banned for BanTime.
	Ban []string
}

// NewGuard creates a Guard. now supplies the current time (time.Now in
// production, a fake clock in tests).
func NewGuard(cfg GuardConfig, now func() time.Time) *Guard {
	return &Guard{cfg: cfg, now: now, candidates: map[string]candidate{}, bans: map[string]time.Time{}, cooldowns: map[string]time.Time{}}
}

// Consider turns unknown pending devices into provisional candidates. It
// reports whether any candidate was added.
//
// At most maxCandidates are tracked, so that a peer generating fresh
// certificates cannot grow Syncthing's device list without bound: a new
// candidate beyond the cap drops the oldest one (paused like an expired
// probe, not banned; the next Evaluate reports it in Verdict.Drop).
// Banned and cooling-down devices are not taken on.
func (g *Guard) Consider(pending map[string]syncthing.PendingDevice) bool {
	ids := slices.SortedFunc(maps.Keys(pending), func(a, b string) int {
		return cmp.Or(pending[a].Time.Compare(pending[b].Time), cmp.Compare(a, b))
	})
	changed := false
	for _, id := range ids {
		if g.IsCandidate(id) || g.Banned(id) || g.coolingDown(id) {
			continue
		}
		if len(g.candidates) >= maxCandidates {
			oldest := g.oldestCandidate()
			g.dropIdle(oldest)
			g.evicted = append(g.evicted, oldest)
		}
		g.added++
		g.candidates[id] = candidate{name: pending[id].Name, since: g.now(), order: g.added}
		changed = true
	}
	return changed
}

func (g *Guard) oldestCandidate() string {
	var oldest string
	for id, c := range g.candidates {
		o, ok := g.candidates[oldest]
		if !ok || c.since.Before(o.since) || (c.since.Equal(o.since) && c.order < o.order) {
			oldest = id
		}
	}
	return oldest
}

// Candidates returns the current candidates as a device ID -> name map.
func (g *Guard) Candidates() map[string]string {
	out := make(map[string]string, len(g.candidates))
	for id, c := range g.candidates {
		out[id] = c.name
	}
	return out
}

// IsCandidate reports whether id is a currently tracked candidate.
func (g *Guard) IsCandidate(id string) bool {
	_, ok := g.candidates[id]
	return ok
}

// Restart gives every candidate its whole probe time again.
func (g *Guard) Restart() {
	for id, c := range g.candidates {
		c.since = g.now()
		g.candidates[id] = c
	}
}

// Banned reports whether id is currently banned; expired bans are cleared.
func (g *Guard) Banned(id string) bool {
	return g.active(g.bans, id)
}

// coolingDown reports whether id was dropped idle a short while ago.
func (g *Guard) coolingDown(id string) bool {
	return g.active(g.cooldowns, id)
}

// active reports whether id's entry in until has not expired yet; an
// expired entry is cleared.
func (g *Guard) active(until map[string]time.Time, id string) bool {
	end, ok := until[id]
	if ok && !g.now().Before(end) {
		delete(until, id)
		return false
	}
	return ok
}

// Forget removes a device from the candidate list (e.g. once it is a member)
// without banning it, and ends a cooldown from an earlier idle drop.
func (g *Guard) Forget(id string) {
	delete(g.candidates, id)
	delete(g.cooldowns, id)
}

// ban drops a candidate that presented only invalid join offers.
func (g *Guard) ban(id string) {
	delete(g.candidates, id)
	g.bans[id] = g.now().Add(g.cfg.BanTime)
}

// dropIdle drops a candidate that offered nothing (or was evicted by the
// cap). It is not banned: a former member seen right after its `leave` looks
// exactly like this, and must be able to re-join at once. The short
// cooldown only stops two such devices from taking each other on again and
// again, each re-dialing the other while it still has it as a candidate.
func (g *Guard) dropIdle(id string) {
	delete(g.candidates, id)
	g.cooldowns[id] = g.now().Add(g.cfg.cooldown())
}

// isMember evaluates a JoinTarget's membership test defensively: a nil test
// fails closed, i.e. the device is treated as already a member (so it is
// simply skipped rather than ever accepted or banned by mistake).
func isMember(test func(device string) bool, dev string) bool {
	if test == nil {
		return true
	}
	return test(dev)
}

// expireBans drops every expired ban and cooldown so the maps do not grow
// without bound as devices come and go.
func (g *Guard) expireBans() {
	now := g.now()
	for _, m := range []map[string]time.Time{g.bans, g.cooldowns} {
		maps.DeleteFunc(m, func(_ string, until time.Time) bool { return !now.Before(until) })
	}
}

// deviceOffers accumulates the outcome of every offer a single device made
// across all pending pools, so the verdict for that device can be decided
// once all of its offers are known instead of depending on folder order.
type deviceOffers struct {
	valid  bool
	accept []Acceptance
}

// Evaluate checks all pending join offers against targets and expires idle
// candidates. A device may offer to several pools at once (one offer per
// pending join folder); its offers are all collected first, then decided
// together: every pool for which it presented a valid proof is accepted,
// and it is only banned if none of its offers were valid. A candidate that
// offers nothing is dropped after ProbeTimeout without a ban. This
// keeps the outcome independent of folder iteration order. Offers for pools
// we are not a member of, and offers from devices that are already members
// of the target pool, are ignored.
func (g *Guard) Evaluate(pending map[string]syncthing.PendingFolder, targets map[string]JoinTarget, nameOf func(string) string) Verdict {
	g.expireBans()
	var v Verdict
	v.Drop, g.evicted = g.evicted, nil

	states := map[string]*deviceOffers{}
	for _, folderID := range slices.Sorted(maps.Keys(pending)) {
		poolID, ok := ParseJoinFolderID(folderID)
		if !ok {
			continue
		}
		t, ok := targets[poolID]
		if !ok {
			continue // not a member of this pool here; another member may answer
		}
		offers := pending[folderID].OfferedBy
		for _, dev := range slices.Sorted(maps.Keys(offers)) {
			if isMember(t.IsMember, dev) {
				continue
			}
			st := states[dev]
			if st == nil {
				st = &deviceOffers{}
				states[dev] = st
			}
			proof, ok := invite.ProofFromLabel(offers[dev].Label)
			if ok && t.Open && invite.VerifyProof(t.Secret, poolID, dev, proof) {
				st.valid = true
				st.accept = append(st.accept, Acceptance{PoolID: poolID, Device: dev, Name: nameOf(dev)})
			}
		}
	}

	accepted := map[string]bool{}
	for _, dev := range slices.Sorted(maps.Keys(states)) {
		st := states[dev]
		if st.valid {
			v.Accept = append(v.Accept, st.accept...)
			accepted[dev] = true
			continue
		}
		if g.IsCandidate(dev) {
			g.ban(dev)
			v.Ban = append(v.Ban, dev)
		}
	}

	for _, id := range slices.Sorted(maps.Keys(g.candidates)) {
		if accepted[id] {
			continue
		}
		if g.now().Sub(g.candidates[id].since) > g.cfg.ProbeTimeout {
			g.dropIdle(id)
			v.Drop = append(v.Drop, id)
		}
	}
	// an evicted device that proved itself in the same round is accepted
	v.Drop = slices.DeleteFunc(v.Drop, func(id string) bool { return accepted[id] })
	return v
}
