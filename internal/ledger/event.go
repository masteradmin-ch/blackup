// Package ledger stores pool control events. Every device appends only to its
// own log file, so Syncthing never sees concurrent writes to one file; the
// pool state is the deterministic merge of all device logs.
package ledger

import (
	"encoding/json"
	"time"
)

type Type string

const (
	TypeCreated       Type = "created"
	TypeJoined        Type = "joined"
	TypeRenamed       Type = "renamed"
	TypeLeft          Type = "left"
	TypeRemoved       Type = "removed"
	TypeSecretRotated Type = "secret_rotated"
	TypeOpened        Type = "opened"
	TypeClosed        Type = "closed"
	TypeIgnoresSet    Type = "ignores_set"
	TypeAddressesSet  Type = "addresses_set"
)

// FormatVersion is the event format written by this build.
const FormatVersion = 1

type Event struct {
	V       int             `json:"v"`
	Seq     uint64          `json:"seq"`
	Lamport uint64          `json:"lamport"`
	Device  string          `json:"device"`
	At      time.Time       `json:"at"`
	Type    Type            `json:"type"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type CreatedData struct {
	Name        string   `json:"name"`
	Secret      []byte   `json:"secret"`
	Ignores     []string `json:"ignores"`
	CreatorName string   `json:"creator_name"`
}

type JoinedData struct {
	Device string `json:"device"`
	Name   string `json:"name"`
}

type RenamedData struct {
	Name string `json:"name"`
}

type RemovedData struct {
	Device string `json:"device"`
}

type SecretData struct {
	Secret []byte `json:"secret"`
}

type IgnoresData struct {
	Patterns []string `json:"patterns"`
}

// AddressesData lists the fixed addresses the writing device announces for
// itself (the whole list; empty = none). See Phase-2 spec §3.
type AddressesData struct {
	Addresses []string `json:"addresses"`
}
