package ledger

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"github.com/masteradmin-ch/blackup/internal/peeraddr"
)

// Member is a device that belongs to the pool.
type Member struct {
	Device string
	Name   string
	// SelfNamed: Name was set by the device itself (its `created` or
	// `renamed` event), not recorded by the member that admitted it.
	SelfNamed bool
}

// PoolState is the merged view of all device logs of one pool.
type PoolState struct {
	Exists  bool
	Name    string
	Open    bool
	Secret  []byte
	Ignores []string
	Members map[string]Member
	Removed map[string]time.Time // removed by others -> time of the removal event
	// RemovedLamport holds the lamport of the removal event for each device
	// in Removed; JoinedLamport the lamport of the event that last made a
	// current member a member (created or joined). Together they tell a
	// removal notice that predates a re-join from a current one.
	RemovedLamport map[string]uint64
	JoinedLamport  map[string]uint64
	// Left holds the devices whose last membership ended with their own
	// `left` event -> its time (cleared by a re-join).
	Left map[string]time.Time
	// RemovalEvents holds, per device, the lamports of every `removed`
	// event naming it, including removals that never took effect (e.g. the
	// loser of two members removing each other).
	RemovalEvents map[string][]uint64
	// LastSeq holds the highest seq read from each device's log.
	LastSeq    map[string]uint64
	MaxLamport uint64
	// Addresses holds the fixed addresses each current member announced for
	// itself (last addresses_set wins; canonical, sorted). DroppedAddresses
	// holds the invalid entries of that same event, for a warning.
	Addresses        map[string][]string
	DroppedAddresses map[string][]string
}

// IsMember reports whether device currently belongs to the pool.
func (s PoolState) IsMember(device string) bool {
	_, ok := s.Members[device]
	return ok
}

// SortedMembers returns members ordered by name, then device ID.
func (s PoolState) SortedMembers() []Member {
	out := make([]Member, 0, len(s.Members))
	for _, m := range s.Members {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Member) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Device, b.Device))
	})
	return out
}

// State loads all device logs and merges them.
func (l *Ledger) State() (PoolState, error) {
	logs, err := LoadDir(l.dir)
	if err != nil {
		return PoolState{}, err
	}
	return Merge(logs), nil
}

// Reasons an event did not change the state, returned by Applied.Reason
// (see MergeTrace). An empty reason means the event was applied.
const (
	ReasonNoPool          = "before the pool was created"
	ReasonDuplicateCreate = "pool already created"
	ReasonNotMember       = "author was not a member at that time"
	ReasonInvalidData     = "invalid data"
	ReasonTargetNotMember = "device was not a member"
	ReasonUnknownType     = "unknown event type"
)

// Applied records, for one event of the merged log, whether it changed the
// pool state and why not if it did not (Reason == "" means it was applied).
type Applied struct {
	Event  Event
	Reason string
}

// Merge folds all events in the total order (lamport, device, seq).
// The result does not depend on map or slice order, and duplicates of a
// (device, seq) pair are resolved deterministically. Seq numbers per device
// need not be contiguous. Events above MaxSeq or MaxLamport are ignored.
func Merge(logs map[string][]Event) PoolState {
	s, _ := MergeTrace(logs)
	return s
}

// MergeTrace merges like Merge, and also reports, for every event that
// survived the per-device dedup/bounds filtering (duplicate seq, above
// MaxSeq/MaxLamport), whether it changed the state and why not if it did
// not. The trace is ordered like the merge itself: (lamport, device, seq).
func MergeTrace(logs map[string][]Event) (PoolState, []Applied) {
	var all []Event
	for dev, evs := range logs {
		own := slices.Clone(evs)
		slices.SortFunc(own, func(a, b Event) int {
			return cmp.Or(
				cmp.Compare(a.Seq, b.Seq),
				cmp.Compare(a.Lamport, b.Lamport),
				cmp.Compare(a.Type, b.Type),
				bytes.Compare(a.Data, b.Data),
			)
		})
		var last uint64
		for _, e := range own {
			if e.Device != dev || e.Seq == last || e.Seq > MaxSeq || e.Lamport > MaxLamport {
				continue
			}
			last = e.Seq
			all = append(all, e)
		}
	}
	slices.SortFunc(all, func(a, b Event) int {
		return cmp.Or(cmp.Compare(a.Lamport, b.Lamport), cmp.Compare(a.Device, b.Device), cmp.Compare(a.Seq, b.Seq))
	})
	s := PoolState{
		Members: map[string]Member{}, Removed: map[string]time.Time{},
		RemovedLamport: map[string]uint64{}, JoinedLamport: map[string]uint64{}, Left: map[string]time.Time{},
		RemovalEvents: map[string][]uint64{}, LastSeq: map[string]uint64{},
		Addresses: map[string][]string{}, DroppedAddresses: map[string][]string{},
	}
	trace := make([]Applied, 0, len(all))
	for _, e := range all {
		s.LastSeq[e.Device] = max(s.LastSeq[e.Device], e.Seq)
		s.MaxLamport = max(s.MaxLamport, e.Lamport)
		trace = append(trace, Applied{Event: e, Reason: s.apply(e)})
	}
	return s, trace
}

// apply folds one event into s and reports the reason it did not change the
// state, or "" if it did.
func (s *PoolState) apply(e Event) string {
	if e.Type == TypeRemoved {
		var d RemovedData
		if json.Unmarshal(e.Data, &d) == nil && d.Device != "" {
			s.RemovalEvents[d.Device] = append(s.RemovalEvents[d.Device], e.Lamport)
		}
	}
	if e.Type == TypeCreated {
		var d CreatedData
		if s.Exists {
			return ReasonDuplicateCreate
		}
		if json.Unmarshal(e.Data, &d) != nil || len(d.Secret) == 0 {
			return ReasonInvalidData
		}
		s.Exists, s.Open = true, true
		s.Name, s.Secret, s.Ignores = d.Name, d.Secret, d.Ignores
		s.Members[e.Device] = Member{Device: e.Device, Name: d.CreatorName, SelfNamed: true}
		s.JoinedLamport[e.Device] = e.Lamport
		return ""
	}
	if !s.Exists {
		return ReasonNoPool
	}
	if !s.IsMember(e.Device) {
		return ReasonNotMember
	}
	switch e.Type {
	case TypeJoined:
		var d JoinedData
		if json.Unmarshal(e.Data, &d) != nil || d.Device == "" {
			return ReasonInvalidData
		}
		s.Members[d.Device] = Member{Device: d.Device, Name: d.Name, SelfNamed: d.Device == e.Device}
		s.JoinedLamport[d.Device] = e.Lamport
		delete(s.Removed, d.Device)
		delete(s.RemovedLamport, d.Device)
		delete(s.Left, d.Device)
	case TypeRenamed:
		var d RenamedData
		if json.Unmarshal(e.Data, &d) != nil {
			return ReasonInvalidData
		}
		m := s.Members[e.Device]
		m.Name, m.SelfNamed = d.Name, true
		s.Members[e.Device] = m
	case TypeLeft:
		delete(s.Members, e.Device)
		delete(s.JoinedLamport, e.Device)
		s.Left[e.Device] = e.At
		delete(s.Addresses, e.Device)
		delete(s.DroppedAddresses, e.Device)
	case TypeRemoved:
		var d RemovedData
		if json.Unmarshal(e.Data, &d) != nil || d.Device == "" {
			return ReasonInvalidData
		}
		if !s.IsMember(d.Device) {
			return ReasonTargetNotMember
		}
		delete(s.Members, d.Device)
		delete(s.JoinedLamport, d.Device)
		delete(s.Addresses, d.Device)
		delete(s.DroppedAddresses, d.Device)
		if d.Device != e.Device {
			s.Removed[d.Device] = e.At
			s.RemovedLamport[d.Device] = e.Lamport
		}
	case TypeSecretRotated:
		var d SecretData
		if json.Unmarshal(e.Data, &d) != nil || len(d.Secret) == 0 {
			return ReasonInvalidData
		}
		s.Secret = d.Secret
	case TypeOpened:
		s.Open = true
	case TypeClosed:
		s.Open = false
	case TypeIgnoresSet:
		var d IgnoresData
		if json.Unmarshal(e.Data, &d) != nil {
			return ReasonInvalidData
		}
		s.Ignores = slices.Clone(d.Patterns)
	case TypeAddressesSet:
		var d AddressesData
		if json.Unmarshal(e.Data, &d) != nil {
			return ReasonInvalidData
		}
		valid, dropped := peeraddr.Filter(d.Addresses)
		delete(s.DroppedAddresses, e.Device)
		if len(dropped) > 0 {
			s.DroppedAddresses[e.Device] = dropped
		}
		if len(valid) == 0 {
			delete(s.Addresses, e.Device)
		} else {
			s.Addresses[e.Device] = valid
		}
	default:
		return ReasonUnknownType
	}
	return ""
}
