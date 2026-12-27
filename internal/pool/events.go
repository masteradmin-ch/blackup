package pool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// PoolEvents shows the pool's ledger in its total order, newest first, along
// with whether each event took effect when the logs were merged (Phase-2
// spec §5a.4). limit <= 0 means no limit. The pool secret is never part of
// the result: describeEvent never reads the data of a created or
// secret_rotated event.
func (m *Manager) PoolEvents(_ context.Context, ref string, limit int) ([]model.PoolEvent, error) {
	m.mu.Lock()
	p, err := m.resolve(ref)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	logs, err := ledger.LoadDir(CtlDir(m.d.Paths.PoolsDir, p.ID))
	if err != nil {
		return nil, err
	}
	_, trace := ledger.MergeTrace(logs)
	names := eventNames(trace)
	out := make([]model.PoolEvent, 0, len(trace))
	for i := len(trace) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		a := trace[i]
		e := a.Event
		out = append(out, model.PoolEvent{
			At: e.At, Lamport: e.Lamport, Device: e.Device, DeviceName: names[e.Device],
			Type: string(e.Type), Text: describeEvent(e, names), Applied: a.Reason == "", Reason: a.Reason,
		})
	}
	return out, nil
}

// eventNames maps a device to the latest name a Created, Joined or Renamed
// event that took effect gave it, for events referring to that device by ID.
func eventNames(trace []ledger.Applied) map[string]string {
	names := map[string]string{}
	for _, a := range trace {
		if a.Reason != "" {
			continue
		}
		e := a.Event
		switch e.Type {
		case ledger.TypeCreated:
			var d ledger.CreatedData
			if json.Unmarshal(e.Data, &d) == nil {
				names[e.Device] = d.CreatorName
			}
		case ledger.TypeJoined:
			var d ledger.JoinedData
			if json.Unmarshal(e.Data, &d) == nil {
				names[d.Device] = d.Name
			}
		case ledger.TypeRenamed:
			var d ledger.RenamedData
			if json.Unmarshal(e.Data, &d) == nil {
				names[e.Device] = d.Name
			}
		}
	}
	return names
}

// who identifies dev for display: its name and short ID if known from names,
// else just the short ID. It does not escape control characters that may be
// in a remote-supplied name; the CLI does that on the whole rendered line
// before printing it (see internal/cli/insight.go's eventsCmd).
func who(dev string, names map[string]string) string {
	short := dev
	if len(short) > 7 {
		short = short[:7]
	}
	if n := names[dev]; n != "" {
		return fmt.Sprintf("%s (%s)", n, short)
	}
	return short
}

// describeEvent renders e for people, in the wording of Phase-2 spec §5a.4.
// It never reads the secret carried by a created or secret_rotated event, so
// it cannot leak it regardless of what else changes here.
func describeEvent(e ledger.Event, names map[string]string) string {
	switch e.Type {
	case ledger.TypeCreated:
		return "created"
	case ledger.TypeJoined:
		var d ledger.JoinedData
		json.Unmarshal(e.Data, &d)
		return "joined " + who(d.Device, names)
	case ledger.TypeRenamed:
		var d ledger.RenamedData
		json.Unmarshal(e.Data, &d)
		return "renamed to " + d.Name
	case ledger.TypeLeft:
		return "left"
	case ledger.TypeRemoved:
		var d ledger.RemovedData
		json.Unmarshal(e.Data, &d)
		return "removed " + who(d.Device, names)
	case ledger.TypeSecretRotated:
		return "secret rotated"
	case ledger.TypeOpened:
		return "opened"
	case ledger.TypeClosed:
		return "closed"
	case ledger.TypeIgnoresSet:
		var d ledger.IgnoresData
		json.Unmarshal(e.Data, &d)
		return fmt.Sprintf("ignores set (%d patterns)", len(d.Patterns))
	case ledger.TypeAddressesSet:
		var d ledger.AddressesData
		json.Unmarshal(e.Data, &d)
		if len(d.Addresses) == 0 {
			return "addresses cleared"
		}
		return "addresses set: " + strings.Join(d.Addresses, " ")
	default:
		return fmt.Sprintf("unknown event type %q", e.Type)
	}
}
