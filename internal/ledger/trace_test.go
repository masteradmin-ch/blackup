package ledger

import (
	"cmp"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func TestMergeTraceReasons(t *testing.T) {
	logs := map[string][]Event{
		devA: {
			created(devA),
			ev(devA, 2, 2, TypeCreated, CreatedData{Name: "x", Secret: []byte("s")}),
			ev(devA, 3, 3, TypeJoined, JoinedData{Device: devB, Name: "B"}),
			ev(devA, 4, 4, TypeRemoved, RemovedData{Device: devC}),
			{V: 1, Seq: 5, Lamport: 5, Device: devA, Type: TypeJoined, Data: []byte(`"bad"`)},
			ev(devA, 6, 6, Type("future_thing"), nil),
		},
		devC: {ev(devC, 1, 7, TypeClosed, nil)},
		devB: {ev(devB, 1, 1, TypeOpened, nil)},
	}
	// devB's event sorts at lamport 1 right after devA's created (ties are
	// ordered by device ID); devB only becomes a member at lamport 3.
	_, trace := MergeTrace(logs)
	want := map[uint64]map[string]string{ // lamport -> device -> reason
		1: {devA: "", devB: ReasonNotMember},
		2: {devA: ReasonDuplicateCreate},
		3: {devA: ""},
		4: {devA: ReasonTargetNotMember},
		5: {devA: ReasonInvalidData},
		6: {devA: ReasonUnknownType},
		7: {devC: ReasonNotMember},
	}
	if len(trace) != 8 {
		t.Fatalf("trace has %d entries: %+v", len(trace), trace)
	}
	for _, a := range trace {
		if got, want := a.Reason, want[a.Event.Lamport][a.Event.Device]; got != want {
			t.Errorf("lamport %d dev %s: reason %q, want %q", a.Event.Lamport, a.Event.Device[:3], got, want)
		}
	}
}

func TestMergeTraceBeforeCreate(t *testing.T) {
	_, trace := MergeTrace(map[string][]Event{devA: {ev(devA, 1, 1, TypeOpened, nil)}})
	if len(trace) != 1 || trace[0].Reason != ReasonNoPool {
		t.Fatalf("trace = %+v", trace)
	}
}

// Deviation from the brief (orchestrator ruling F14): TestMergeEqualsMergeTraceState
// would be tautological since Merge is defined via MergeTrace. Instead this
// checks, over many random multi-device logs and several shuffles each, that
// MergeTrace is order independent (state and trace, reasons included) and
// that the trace is sorted by (lamport, device, seq).
func TestMergeTracePermutationInvariant(t *testing.T) {
	traceLess := func(a, b Applied) int {
		return cmp.Or(
			cmp.Compare(a.Event.Lamport, b.Event.Lamport),
			cmp.Compare(a.Event.Device, b.Event.Device),
			cmp.Compare(a.Event.Seq, b.Event.Seq),
		)
	}
	for seed := uint64(0); seed < 300; seed++ {
		r := rand.New(rand.NewPCG(seed, seed*3+1))
		logs := randomMultiLogs(r)
		wantState, wantTrace := MergeTrace(logs)
		if !slices.IsSortedFunc(wantTrace, traceLess) {
			t.Fatalf("seed %d: trace not sorted by (lamport, device, seq): %+v", seed, wantTrace)
		}
		for k := 0; k < 5; k++ {
			gotState, gotTrace := MergeTrace(shuffled(r, logs))
			if !reflect.DeepEqual(gotState, wantState) {
				t.Fatalf("seed %d/%d: MergeTrace state depends on input order\n got %+v\nwant %+v", seed, k, gotState, wantState)
			}
			if !reflect.DeepEqual(gotTrace, wantTrace) {
				t.Fatalf("seed %d/%d: MergeTrace trace depends on input order\n got %+v\nwant %+v", seed, k, gotTrace, wantTrace)
			}
		}
	}
}

// Applied removed / secret_rotated / addresses_set events carry no reason.
func TestMergeTraceAppliedReasonsEmpty(t *testing.T) {
	logs := map[string][]Event{
		devA: {
			created(devA),
			ev(devA, 2, 2, TypeJoined, JoinedData{Device: devB, Name: "B"}),
			ev(devA, 3, 3, TypeSecretRotated, SecretData{Secret: []byte("s2")}),
			ev(devA, 4, 4, TypeAddressesSet, AddressesData{Addresses: []string{"tcp://h:1"}}),
			ev(devA, 5, 5, TypeRemoved, RemovedData{Device: devB}),
		},
	}
	_, trace := MergeTrace(logs)
	if len(trace) != 5 {
		t.Fatalf("trace has %d entries: %+v", len(trace), trace)
	}
	for _, a := range trace {
		if a.Reason != "" {
			t.Errorf("lamport %d (%s): reason %q, want empty", a.Event.Lamport, a.Event.Type, a.Reason)
		}
	}
}
