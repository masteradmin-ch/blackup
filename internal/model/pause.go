package model

import "time"

// Values of PauseView.Change.
const (
	PauseStopping = "stopping" // paused, but Syncthing has not stopped yet
	PauseStarting = "starting" // no longer paused, but Syncthing is not ready yet
	PauseFailed   = "failed"   // as starting, and an attempt has failed; blackup keeps trying
)

// PauseView says whether this device is paused (API level 5). Since and
// Until are set only while it is; without Until it lasts until resumed.
// Change is set while Syncthing has not followed yet, Error is why it failed.
type PauseView struct {
	Paused bool       `json:"paused"`
	Since  *time.Time `json:"paused_since,omitempty"`
	Until  *time.Time `json:"paused_until,omitempty"`

	Change string `json:"pause_change,omitempty"`
	Error  string `json:"pause_error,omitempty"`
}

// PauseRequest is the body of POST /v1/pause.
type PauseRequest struct {
	Until *time.Time `json:"until,omitempty"`
}
