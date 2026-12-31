package model

// APILevel is the level of the local API this daemon serves (Phase-4 spec
// §4.2). Daemons before Phase 4 do not send api_level, which counts as 1.
// Raise it whenever the GUI starts to rely on a new endpoint or field.
const APILevel = 7

// Overall states of WatchSummary; "daemon down" exists only in the GUI.
const (
	OverallOK      = "ok"
	OverallSyncing = "syncing"
	OverallProblem = "problem"
	OverallPaused  = "paused" // wins over the others (API level 5)
)

// Topics of a WatchEvent: which group of data changed.
const (
	TopicStatus    = "status"
	TopicPools     = "pools"
	TopicConflicts = "conflicts"
	TopicAlarms    = "alarms"
	TopicBackup    = "backup"
)

// AllTopics in this order; merged topic lists keep it.
var AllTopics = []string{TopicStatus, TopicPools, TopicConflicts, TopicAlarms, TopicBackup}

// Kinds of WatchProblem.
const (
	ProblemAlarm       = "alarm"
	ProblemConflict    = "conflict"
	ProblemFolderError = "folder_error"
	ProblemRejected    = "rejected"
	ProblemSyncthing   = "syncthing" // does not start after a pause, see PauseView.Error; no pool (API level 5)
)

// WatchProblem is one reason for the overall state "problem".
type WatchProblem struct {
	Kind   string `json:"kind"`
	PoolID string `json:"pool_id,omitempty"`
	Pool   string `json:"pool,omitempty"`
	Count  int    `json:"count,omitempty"` // conflicts: number of copies; alarm: number of alarms
	// Files is the number of files the conflict copies belong to (API level 4).
	Files int `json:"files,omitempty"`
}

// WatchSummary is what the tray shows without asking anything else.
type WatchSummary struct {
	PauseView     `tstype:",extends"`
	Overall       string `json:"overall"`
	Pools         int    `json:"pools"`
	SyncingPools  int    `json:"syncing_pools"`
	Conflicts     int    `json:"conflicts"`      // copies
	ConflictFiles int    `json:"conflict_files"` // files they belong to (API level 4)
	// ConflictsPending: the daemon has just started and has not looked for
	// conflicts yet; the two numbers above are not known (API level 4).
	ConflictsPending bool           `json:"conflicts_pending,omitempty"`
	AlarmsUnacked    int            `json:"alarms_unacked"`
	Problems         []WatchProblem `json:"problems"`
}

// WatchEvent is one server-sent event of GET /v1/watch. Boot changes with
// every daemon start; Rev counts changes within one Boot.
type WatchEvent struct {
	Boot    string       `json:"boot"`
	Rev     uint64       `json:"rev"`
	Topics  []string     `json:"topics"`
	Summary WatchSummary `json:"summary"`
}
