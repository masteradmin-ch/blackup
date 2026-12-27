package pool

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
)

// TestPoolEventsDescribeAndNeverLeakSecret exercises PoolEvents against a
// real, appended pool log: it checks ordering (newest first), the wording of
// several event types, that an event which did not take effect is marked
// with its reason, that limit works, and that the pool secret (from both the
// invite code and a rotation) never appears anywhere in the JSON output.
func TestPoolEventsDescribeAndNeverLeakSecret(t *testing.T) {
	e := newEnv(t, testDevice(1))
	x, stranger := testDevice(2), testDevice(9)
	res := mustCreate(t, e, "p", filepath.Join(e.home, "p"))
	code, err := invite.Decode(res.Code)
	noErr(t, err)
	id := res.Pool.ID
	appendAs(t, e, id, e.m.d.Self, ledger.TypeJoined, ledger.JoinedData{Device: x, Name: "hub"})
	appendAs(t, e, id, x, ledger.TypeAddressesSet, ledger.AddressesData{Addresses: []string{"tcp://hub:1"}})
	appendAs(t, e, id, e.m.d.Self, ledger.TypeSecretRotated, ledger.SecretData{Secret: []byte("NEWSECRET-XYZ")})
	appendAs(t, e, id, stranger, ledger.TypeClosed, nil) // stranger is not a member: never took effect

	evs, err := e.m.PoolEvents(context.Background(), "p", 0)
	noErr(t, err)
	if len(evs) != 5 {
		t.Fatalf("%d events: %+v", len(evs), evs)
	}
	if evs[0].Device != stranger || evs[0].Applied || evs[0].Reason != ledger.ReasonNotMember {
		t.Fatalf("newest = %+v", evs[0])
	}
	if evs[len(evs)-1].Type != string(ledger.TypeCreated) || !evs[len(evs)-1].Applied {
		t.Fatalf("oldest = %+v", evs[len(evs)-1])
	}

	var texts []string
	for _, ev := range evs {
		texts = append(texts, ev.Text)
	}
	all := strings.Join(texts, "\n")
	for _, want := range []string{"created", "joined hub", "addresses set: tcp://hub:1", "secret rotated"} {
		if !strings.Contains(all, want) {
			t.Errorf("texts lack %q:\n%s", want, all)
		}
	}
	// The pool secret must never leak, in any encoding, from either the
	// invite code's secret or the newly rotated one.
	raw, err := json.Marshal(evs)
	noErr(t, err)
	for _, secret := range [][]byte{code.Secret, []byte("NEWSECRET-XYZ")} {
		for _, form := range []string{string(secret), base64.StdEncoding.EncodeToString(secret), base64.RawURLEncoding.EncodeToString(secret)} {
			if strings.Contains(string(raw), form) {
				t.Fatalf("secret leaked in %s", raw)
			}
		}
	}

	two, err := e.m.PoolEvents(context.Background(), "p", 2)
	noErr(t, err)
	if len(two) != 2 || two[0].Device != stranger {
		t.Fatalf("limit: %+v", two)
	}
}

// TestDescribeEvent is a table test of describeEvent over every event type,
// including an unknown type, addresses_set with an empty list (cleared), and
// a device name with a control character: describeEvent must not escape it
// itself (that is the CLI's job on the whole rendered line, see
// internal/cli/insight.go's eventsCmd / printEvents).
func TestDescribeEvent(t *testing.T) {
	dev := testDevice(2)
	short := dev[:7]
	marshal := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	cases := []struct {
		name  string
		event ledger.Event
		names map[string]string
		want  string
	}{
		{"created", ledger.Event{Type: ledger.TypeCreated}, nil, "created"},
		{"joined, name known", ledger.Event{Type: ledger.TypeJoined, Data: marshal(ledger.JoinedData{Device: dev})},
			map[string]string{dev: "hub"}, "joined hub (" + short + ")"},
		{"joined, name unknown", ledger.Event{Type: ledger.TypeJoined, Data: marshal(ledger.JoinedData{Device: dev})},
			nil, "joined " + short},
		{"renamed", ledger.Event{Type: ledger.TypeRenamed, Data: marshal(ledger.RenamedData{Name: "newname"})},
			nil, "renamed to newname"},
		{"left", ledger.Event{Type: ledger.TypeLeft}, nil, "left"},
		{"removed", ledger.Event{Type: ledger.TypeRemoved, Data: marshal(ledger.RemovedData{Device: dev})},
			map[string]string{dev: "hub"}, "removed hub (" + short + ")"},
		{"secret rotated", ledger.Event{Type: ledger.TypeSecretRotated, Data: marshal(ledger.SecretData{Secret: []byte("shh")})},
			nil, "secret rotated"},
		{"opened", ledger.Event{Type: ledger.TypeOpened}, nil, "opened"},
		{"closed", ledger.Event{Type: ledger.TypeClosed}, nil, "closed"},
		{"ignores set", ledger.Event{Type: ledger.TypeIgnoresSet, Data: marshal(ledger.IgnoresData{Patterns: []string{"a", "b", "c"}})},
			nil, "ignores set (3 patterns)"},
		{"addresses set", ledger.Event{Type: ledger.TypeAddressesSet, Data: marshal(ledger.AddressesData{Addresses: []string{"tcp://a:1", "quic://a:1"}})},
			nil, "addresses set: tcp://a:1 quic://a:1"},
		{"addresses cleared", ledger.Event{Type: ledger.TypeAddressesSet, Data: marshal(ledger.AddressesData{})},
			nil, "addresses cleared"},
		{"unknown type", ledger.Event{Type: ledger.Type("bogus")}, nil, `unknown event type "bogus"`},
		{"name with control character is left for the CLI to escape",
			ledger.Event{Type: ledger.TypeJoined, Data: marshal(ledger.JoinedData{Device: dev})},
			map[string]string{dev: "bad\x00name"}, "joined bad\x00name (" + short + ")"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := describeEvent(c.event, c.names); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// TestPoolEventsSecretNeverUnmarshaled checks the stronger, structural
// guarantee behind the leak test above: describeEvent does not even parse
// the data of a created or secret_rotated event (it would have no use for
// anything in it besides the secret), so malformed or oversized secret data
// cannot affect the rendered text either.
func TestPoolEventsSecretNeverUnmarshaled(t *testing.T) {
	for _, e := range []ledger.Event{
		{Type: ledger.TypeCreated, Data: json.RawMessage(`not valid json`)},
		{Type: ledger.TypeSecretRotated, Data: json.RawMessage(`not valid json`)},
	} {
		want := map[ledger.Type]string{ledger.TypeCreated: "created", ledger.TypeSecretRotated: "secret rotated"}[e.Type]
		if got := describeEvent(e, nil); got != want {
			t.Errorf("%s with malformed data: got %q, want %q", e.Type, got, want)
		}
	}
}
