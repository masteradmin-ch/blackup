package ledger

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"
)

const devC = "AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA"

func ev(dev string, seq, lamport uint64, typ Type, data any) Event {
	var raw json.RawMessage
	if data != nil {
		raw, _ = json.Marshal(data)
	}
	return Event{V: 1, Seq: seq, Lamport: lamport, Device: dev, Type: typ, Data: raw}
}

func created(dev string) Event {
	return ev(dev, 1, 1, TypeCreated, CreatedData{Name: "p", Secret: []byte("s1"), Ignores: []string{"(?d)x"}, CreatorName: "A"})
}

func TestMergeCreateAndJoin(t *testing.T) {
	s := Merge(map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "B"})},
	})
	if !s.Exists || !s.Open || s.Name != "p" || string(s.Secret) != "s1" {
		t.Fatalf("state = %+v", s)
	}
	if !s.IsMember(devA) || !s.IsMember(devB) || s.Members[devB].Name != "B" {
		t.Fatalf("members = %+v", s.Members)
	}
}

// A name the device set itself (created, renamed) is marked as such; the
// name in a joined event is recorded by the admitting member.
func TestMergeMarksSelfSetNames(t *testing.T) {
	s := Merge(map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "B"}), ev(devA, 3, 3, TypeJoined, JoinedData{Device: devC, Name: "C"})},
		devC: {ev(devC, 1, 4, TypeRenamed, RenamedData{Name: "mine"})},
	})
	if !s.Members[devA].SelfNamed || s.Members[devB].SelfNamed || !s.Members[devC].SelfNamed || s.Members[devC].Name != "mine" {
		t.Fatalf("members = %+v", s.Members)
	}
}

func TestMergeIgnoresEventsOfNonMembers(t *testing.T) {
	s := Merge(map[string][]Event{
		devA: {created(devA)},
		devB: {ev(devB, 1, 2, TypeClosed, nil), ev(devB, 2, 3, TypeJoined, JoinedData{Device: devC})},
	})
	if !s.Open || s.IsMember(devC) || s.IsMember(devB) {
		t.Fatalf("non-member events applied: %+v", s)
	}
}

func TestMergeNothingBeforeCreated(t *testing.T) {
	s := Merge(map[string][]Event{devA: {ev(devA, 1, 1, TypeOpened, nil)}})
	if s.Exists {
		t.Fatal("pool must not exist without created")
	}
}

func TestMergeTracksRemovedDevices(t *testing.T) {
	at := time.Date(2026, 9, 27, 13, 0, 0, 0, time.UTC)
	rm := ev(devA, 3, 3, TypeRemoved, RemovedData{Device: devB})
	rm.At = at
	logs := map[string][]Event{devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB}), rm}}
	s := Merge(logs)
	if !s.Removed[devB].Equal(at) {
		t.Fatalf("Removed = %v", s.Removed)
	}
	logs[devA] = append(logs[devA], ev(devA, 4, 4, TypeJoined, JoinedData{Device: devB}))
	if s := Merge(logs); len(s.Removed) != 0 || !s.IsMember(devB) {
		t.Fatalf("rejoin must clear Removed: %+v", s)
	}
}

func TestMergeConcurrentMutualRemoval(t *testing.T) {
	base := []Event{created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "B"})}
	// both remove each other at lamport 3; order is (lamport, device): devA < devB
	logs := map[string][]Event{
		devA: append(base, ev(devA, 3, 3, TypeRemoved, RemovedData{Device: devB})),
		devB: {ev(devB, 1, 3, TypeRemoved, RemovedData{Device: devA})},
	}
	s := Merge(logs)
	if !s.IsMember(devA) || s.IsMember(devB) {
		t.Fatalf("members = %+v, want only A", s.Members)
	}
}

func TestMergeCloseOpenLastWriterWins(t *testing.T) {
	logs := map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB}), ev(devA, 3, 5, TypeClosed, nil)},
		devB: {ev(devB, 1, 5, TypeOpened, nil)},
	}
	if s := Merge(logs); !s.Open { // (5, devB) comes after (5, devA)
		t.Fatal("want open")
	}
}

func TestMergeLeaveAndRejoin(t *testing.T) {
	logs := map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB}), ev(devA, 3, 4, TypeJoined, JoinedData{Device: devB, Name: "B2"})},
		devB: {ev(devB, 1, 3, TypeLeft, nil)},
	}
	s := Merge(logs)
	if !s.IsMember(devB) || s.Members[devB].Name != "B2" {
		t.Fatalf("rejoin failed: %+v", s.Members)
	}
}

func TestMergeSecretIgnoresRename(t *testing.T) {
	logs := map[string][]Event{devA: {
		created(devA),
		ev(devA, 2, 2, TypeSecretRotated, SecretData{Secret: []byte("s2")}),
		ev(devA, 3, 3, TypeIgnoresSet, IgnoresData{Patterns: []string{"(?d)y"}}),
		ev(devA, 4, 4, TypeRenamed, RenamedData{Name: "A-neu"}),
		ev(devA, 5, 5, TypeSecretRotated, SecretData{}), // empty secret ignored
	}}
	s := Merge(logs)
	if string(s.Secret) != "s2" || !reflect.DeepEqual(s.Ignores, []string{"(?d)y"}) || s.Members[devA].Name != "A-neu" || s.MaxLamport != 5 {
		t.Fatalf("state = %+v", s)
	}
}

func TestMergeSecondCreatedIgnored(t *testing.T) {
	logs := map[string][]Event{
		devA: {created(devA)},
		devB: {ev(devB, 1, 2, TypeCreated, CreatedData{Name: "evil", Secret: []byte("x")})},
	}
	if s := Merge(logs); s.Name != "p" || s.IsMember(devB) {
		t.Fatalf("second created applied: %+v", s)
	}
}

func TestMergeAddressesLastWriterWinsOwnOnly(t *testing.T) {
	logs := map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "B"}),
			ev(devA, 3, 3, TypeAddressesSet, AddressesData{Addresses: []string{"tcp://a:1"}})},
		devB: {ev(devB, 1, 4, TypeAddressesSet, AddressesData{Addresses: []string{"tcp://b:1", "quic://b:1"}}),
			ev(devB, 2, 6, TypeAddressesSet, AddressesData{Addresses: []string{"tcp://b2:1"}})},
	}
	s := Merge(logs)
	if !slices.Equal(s.Addresses[devA], []string{"tcp://a:1"}) || !slices.Equal(s.Addresses[devB], []string{"tcp://b2:1"}) {
		t.Fatalf("addresses = %v", s.Addresses)
	}
}

func TestMergeAddressesNonMemberIgnoredAndClearedOnLeave(t *testing.T) {
	logs := map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB}),
			ev(devA, 3, 9, TypeRemoved, RemovedData{Device: devB})},
		devB: {ev(devB, 1, 3, TypeAddressesSet, AddressesData{Addresses: []string{"tcp://b:1"}})},
		devC: {ev(devC, 1, 4, TypeAddressesSet, AddressesData{Addresses: []string{"tcp://c:1"}})},
	}
	s := Merge(logs)
	if _, ok := s.Addresses[devB]; ok {
		t.Fatalf("removed member keeps addresses: %v", s.Addresses)
	}
	if _, ok := s.Addresses[devC]; ok {
		t.Fatalf("non-member set addresses: %v", s.Addresses)
	}
	logs[devA] = logs[devA][:2]
	logs[devB] = append(logs[devB], ev(devB, 2, 5, TypeLeft, nil))
	if s := Merge(logs); len(s.Addresses) != 0 {
		t.Fatalf("left member keeps addresses: %v", s.Addresses)
	}
}

func TestMergeAddressesDropsInvalidEntries(t *testing.T) {
	s := Merge(map[string][]Event{devA: {created(devA),
		ev(devA, 2, 2, TypeAddressesSet, AddressesData{Addresses: []string{"http://x:1", "tcp://ok:1", "dynamic"}})}})
	if !slices.Equal(s.Addresses[devA], []string{"tcp://ok:1"}) {
		t.Fatalf("addresses = %v", s.Addresses)
	}
	if !slices.Equal(s.DroppedAddresses[devA], []string{"http://x:1", "dynamic"}) {
		t.Fatalf("dropped = %v", s.DroppedAddresses)
	}
}

func TestMergeAddressesEmptyListClears(t *testing.T) {
	s := Merge(map[string][]Event{devA: {created(devA),
		ev(devA, 2, 2, TypeAddressesSet, AddressesData{Addresses: []string{"tcp://a:1"}}),
		ev(devA, 3, 3, TypeAddressesSet, AddressesData{Addresses: []string{}})}})
	if _, ok := s.Addresses[devA]; ok {
		t.Fatalf("addresses = %v", s.Addresses)
	}
}

// randomLogs builds a plausible random history across three devices.
func randomLogs(r *rand.Rand) map[string][]Event {
	devs := []string{devA, devB, devC}
	logs := map[string][]Event{devA: {created(devA)}}
	seq := map[string]uint64{devA: 1}
	types := []Type{TypeJoined, TypeLeft, TypeRemoved, TypeOpened, TypeClosed, TypeSecretRotated, TypeIgnoresSet, TypeRenamed, TypeAddressesSet}
	for i := 0; i < 30; i++ {
		d := devs[r.IntN(3)]
		seq[d]++
		typ := types[r.IntN(len(types))]
		var data any
		switch typ {
		case TypeJoined:
			data = JoinedData{Device: devs[r.IntN(3)], Name: "n"}
		case TypeRemoved:
			data = RemovedData{Device: devs[r.IntN(3)]}
		case TypeSecretRotated:
			data = SecretData{Secret: []byte{byte(i + 1)}}
		case TypeIgnoresSet:
			data = IgnoresData{Patterns: []string{string(rune('a' + i%26))}}
		case TypeRenamed:
			data = RenamedData{Name: string(rune('A' + i%26))}
		case TypeAddressesSet:
			data = AddressesData{Addresses: []string{fmt.Sprintf("tcp://10.0.0.%d:22000", i%5), "bogus"}}
		}
		logs[d] = append(logs[d], ev(d, seq[d], uint64(2+r.IntN(20)), typ, data))
	}
	return logs
}

func shuffled(r *rand.Rand, logs map[string][]Event) map[string][]Event {
	out := map[string][]Event{}
	for d, evs := range logs {
		c := append([]Event(nil), evs...)
		r.Shuffle(len(c), func(i, j int) { c[i], c[j] = c[j], c[i] })
		if len(c) > 0 && r.IntN(3) == 0 {
			c = append(c, c[r.IntN(len(c))]) // duplicate delivery
		}
		out[d] = c
	}
	return out
}

func TestMergeIsOrderIndependent(t *testing.T) {
	for seed := uint64(0); seed < 2000; seed++ {
		r := rand.New(rand.NewPCG(seed, seed*7+1))
		logs := randomLogs(r)
		want := Merge(logs)
		for k := 0; k < 5; k++ {
			if got := Merge(shuffled(r, logs)); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d: merge depends on input order\n got %+v\nwant %+v", seed, got, want)
			}
		}
	}
}

func TestLedgerState(t *testing.T) {
	dir := t.TempDir()
	l := Open(dir, devA)
	l.Append(TypeCreated, CreatedData{Name: "p", Secret: []byte("s"), CreatorName: "A"})
	l.Append(TypeClosed, nil)
	s, err := l.State()
	if err != nil || !s.Exists || s.Open {
		t.Fatalf("state=%+v err=%v", s, err)
	}
}

func TestMergeTracksMembershipLamports(t *testing.T) {
	logs := map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB})},
		devC: {},
	}
	s := Merge(logs)
	if s.JoinedLamport[devA] != 1 || s.JoinedLamport[devB] != 2 {
		t.Fatalf("JoinedLamport = %v", s.JoinedLamport)
	}
	logs[devA] = append(logs[devA], ev(devA, 3, 5, TypeRemoved, RemovedData{Device: devB}))
	s = Merge(logs)
	if s.RemovedLamport[devB] != 5 {
		t.Fatalf("RemovedLamport = %v", s.RemovedLamport)
	}
	if _, ok := s.JoinedLamport[devB]; ok {
		t.Fatal("removed device keeps a JoinedLamport")
	}
	logs[devA] = append(logs[devA], ev(devA, 4, 7, TypeJoined, JoinedData{Device: devB}))
	s = Merge(logs)
	if s.JoinedLamport[devB] != 7 || len(s.RemovedLamport) != 0 {
		t.Fatalf("rejoin: joined=%v removed=%v", s.JoinedLamport, s.RemovedLamport)
	}
}

// Review finding 3: the state tells a membership ended by the device's own
// `left` from one ended by a removal.
func TestMergeTracksLeftDevices(t *testing.T) {
	at := time.Date(2026, 9, 27, 13, 0, 0, 0, time.UTC)
	left := ev(devB, 1, 3, TypeLeft, nil)
	left.At = at
	logs := map[string][]Event{
		devA: {created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB}), ev(devA, 3, 3, TypeJoined, JoinedData{Device: devC})},
		devB: {left},
	}
	s := Merge(logs)
	if got, ok := s.Left[devB]; !ok || !got.Equal(at) || len(s.Left) != 1 {
		t.Fatalf("Left = %v", s.Left)
	}
	logs[devA] = append(logs[devA], ev(devA, 4, 5, TypeRemoved, RemovedData{Device: devC}))
	if s := Merge(logs); len(s.Left) != 1 {
		t.Fatalf("a removal counted as leave: %v", s.Left)
	}
	logs[devA] = append(logs[devA], ev(devA, 5, 6, TypeJoined, JoinedData{Device: devB}))
	if s := Merge(logs); len(s.Left) != 0 {
		t.Fatalf("rejoin must clear Left: %v", s.Left)
	}
}

// Review finding 1: every `removed` event naming a device is recorded, also
// one that lost against a concurrent removal and never took effect.
func TestMergeRecordsAllRemovalsOfADevice(t *testing.T) {
	base := []Event{created(devA), ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB}), ev(devA, 3, 3, TypeRemoved, RemovedData{Device: devB})}
	s := Merge(map[string][]Event{
		devA: base,
		devB: {ev(devB, 1, 3, TypeRemoved, RemovedData{Device: devA})}, // lost: B is gone at (3, B)
	})
	if !s.IsMember(devA) || !reflect.DeepEqual(s.RemovalEvents[devA], []uint64{3}) || !reflect.DeepEqual(s.RemovalEvents[devB], []uint64{3}) {
		t.Fatalf("members %v removals %v", s.Members, s.RemovalEvents)
	}
}

const devD = "DDDDDDD-DDDDDDD-DDDDDDD-DDDDDDD-DDDDDDD-DDDDDDD-DDDDDDD-DDDDDDD"

// fourMembers is a pool created by A with B, C and D joined (lamports 1-4).
func fourMembers() map[string][]Event {
	return map[string][]Event{devA: {
		created(devA),
		ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "B"}),
		ev(devA, 3, 3, TypeJoined, JoinedData{Device: devC, Name: "C"}),
		ev(devA, 4, 4, TypeJoined, JoinedData{Device: devD, Name: "D"}),
	}}
}

// Deferred T5: two members removing each other concurrently (same lamport),
// for every pair: exactly the one sorting first stays, the others are
// untouched, and the result is the same in every delivery order.
func TestMergeMutualRemovalEveryPair(t *testing.T) {
	devs := []string{devA, devB, devC, devD}
	for _, x := range devs {
		for _, y := range devs {
			if x >= y {
				continue
			}
			logs := fourMembers()
			seq := map[string]uint64{devA: 4}
			for _, rm := range [][2]string{{x, y}, {y, x}} {
				seq[rm[0]]++
				logs[rm[0]] = append(logs[rm[0]], ev(rm[0], seq[rm[0]], 10, TypeRemoved, RemovedData{Device: rm[1]}))
			}
			s := Merge(logs)
			if !s.IsMember(x) || s.IsMember(y) || len(s.Members) != 3 {
				t.Fatalf("%s vs %s: members %v, want all but %s", x[:3], y[:3], s.Members, y[:3])
			}
			if s.RemovedLamport[y] != 10 || !reflect.DeepEqual(s.RemovalEvents[x], []uint64{10}) {
				t.Fatalf("%s vs %s: removed %v events %v", x[:3], y[:3], s.RemovedLamport, s.RemovalEvents)
			}
		}
	}
}

// Deferred T5: a removal cycle X->Y, Y->Z, Z->X at one lamport, X sorting
// first: X's removal of Y applies first, so Y's is void, and Z's removal of
// X applies; Z and the uninvolved member stay.
func TestMergeRemovalCycle(t *testing.T) {
	x, y, z := devC, devA, devB
	if !(x < y && y < z) {
		t.Fatal("setup: device order")
	}
	logs := fourMembers()
	logs[y] = append(logs[y], ev(y, 5, 5, TypeRemoved, RemovedData{Device: z}))
	logs[x] = []Event{ev(x, 1, 5, TypeRemoved, RemovedData{Device: y})}
	logs[z] = []Event{ev(z, 1, 5, TypeRemoved, RemovedData{Device: x})}
	s := Merge(logs)
	if s.IsMember(x) || s.IsMember(y) || !s.IsMember(z) || !s.IsMember(devD) {
		t.Fatalf("members = %v, want Z and D", s.Members)
	}
}

// randomMultiLogs builds a history of four members with concurrent joins,
// removals (also of each other), leaves and renames, plus a fifth device
// that may be joined.
func randomMultiLogs(r *rand.Rand) map[string][]Event {
	devs := []string{devA, devB, devC, devD}
	targets := append(slices.Clone(devs), "EEEEEEE-EEEEEEE-EEEEEEE-EEEEEEE-EEEEEEE-EEEEEEE-EEEEEEE-EEEEEEE")
	logs := fourMembers()
	seq := map[string]uint64{devA: 4}
	types := []Type{TypeJoined, TypeRemoved, TypeRemoved, TypeLeft, TypeRenamed, TypeIgnoresSet, TypeAddressesSet}
	for i := 0; i < 16; i++ {
		d := devs[r.IntN(len(devs))]
		seq[d]++
		typ := types[r.IntN(len(types))]
		var data any
		switch typ {
		case TypeJoined:
			data = JoinedData{Device: targets[r.IntN(len(targets))], Name: "n"}
		case TypeRemoved:
			data = RemovedData{Device: targets[r.IntN(len(targets))]}
		case TypeRenamed:
			data = RenamedData{Name: string(rune('A' + i))}
		case TypeIgnoresSet:
			data = IgnoresData{Patterns: []string{string(rune('a' + i))}}
		case TypeAddressesSet:
			data = AddressesData{Addresses: []string{fmt.Sprintf("tcp://10.0.0.%d:22000", i%5), "bogus"}}
		}
		logs[d] = append(logs[d], ev(d, seq[d], uint64(5+r.IntN(8)), typ, data))
	}
	return logs
}

// Deferred T5: with several members the merge is order independent and its
// bookkeeping is consistent.
func TestMergeMultiMemberProperties(t *testing.T) {
	for seed := uint64(0); seed < 2000; seed++ {
		r := rand.New(rand.NewPCG(seed, seed*13+5))
		logs := randomMultiLogs(r)
		want := Merge(logs)
		for k := 0; k < 5; k++ {
			if got := Merge(shuffled(r, logs)); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d: merge depends on input order\n got %+v\nwant %+v", seed, got, want)
			}
		}
		for dev := range want.Members {
			if _, ok := want.JoinedLamport[dev]; !ok {
				t.Fatalf("seed %d: member %s without JoinedLamport", seed, dev[:3])
			}
			if _, ok := want.Removed[dev]; ok {
				t.Fatalf("seed %d: member %s listed as removed", seed, dev[:3])
			}
			if _, ok := want.Left[dev]; ok {
				t.Fatalf("seed %d: member %s listed as left", seed, dev[:3])
			}
		}
		for dev := range want.Addresses {
			if !want.IsMember(dev) {
				t.Fatalf("seed %d: non-member %s has addresses", seed, dev[:3])
			}
		}
		if len(want.Removed) != len(want.RemovedLamport) {
			t.Fatalf("seed %d: Removed %v vs RemovedLamport %v", seed, want.Removed, want.RemovedLamport)
		}
		for dev, l := range want.RemovedLamport {
			if !slices.Contains(want.RemovalEvents[dev], l) {
				t.Fatalf("seed %d: applied removal of %s at %d not in RemovalEvents", seed, dev[:3], l)
			}
		}
	}
}
