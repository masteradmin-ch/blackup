package model

import "time"

// UpdateView is what is known about new releases (API level 4).
type UpdateView struct {
	Enabled bool   `json:"enabled"` // the daily check is on
	Current string `json:"current"` // the running daemon's version
	Latest  string `json:"latest"`  // the latest release, "" before the first check
	// Available: Latest is newer than Current. Never for a development build.
	Available bool       `json:"available"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	// Managed names what updates this installation instead of `blackup
	// update`, e.g. the hub's setup script; empty on a client.
	Managed string `json:"managed,omitempty"`
}

// UpdateSettingsRequest switches the daily check on or off.
type UpdateSettingsRequest struct {
	Enabled bool `json:"enabled"`
}

// HubInfoView is what a member may know about its hub's program (API level 4).
type HubInfoView struct {
	Version string `json:"version"`
	// Older: the hub's version is older than this device's.
	Older bool `json:"older"`
}
