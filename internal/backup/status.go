package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// State of a pool's backup (spec §7.4). StateNew: enabled, never ran.
type State string

const (
	StateNew         State = ""
	StateOK          State = "ok"
	StatePending     State = "pending"
	StateRunning     State = "running"
	StateFailing     State = "failing"
	StateConfigError State = "config_error"
	StateSuspicious  State = "suspicious"
	StateDisabled    State = "disabled"
)

// Status is status/<pool-id>.json.
type Status struct {
	PoolID       string    `json:"pool_id"`
	PoolName     string    `json:"pool_name,omitempty"`
	State        State     `json:"state"`
	EnabledAt    time.Time `json:"enabled_at,omitzero"`
	InRun        bool      `json:"in_run,omitempty"` // set while a run is active; still set after a crash or an interrupted run
	RunStarted   time.Time `json:"run_started,omitzero"`
	LastRun      time.Time `json:"last_run,omitzero"`
	LastSuccess  time.Time `json:"last_success,omitzero"` // start of the last successful run
	LastArchive  string    `json:"last_archive,omitempty"`
	LastFiles    int       `json:"last_files"`
	Archives     int       `json:"archives"`
	DedupBytes   int64     `json:"dedup_bytes"`
	Failures     int       `json:"failures"`
	FailingSince time.Time `json:"failing_since,omitzero"`
	NextAttempt  time.Time `json:"next_attempt,omitzero"`
	LastError    string    `json:"last_error,omitempty"`
	LastWarning  string    `json:"last_warning,omitempty"`
	Suspicious   string    `json:"suspicious,omitempty"`
	PartialSync  bool      `json:"partial_sync,omitempty"`
	ShrinkHold   bool      `json:"shrink_hold,omitempty"`
	LastCompact  time.Time `json:"last_compact,omitzero"`
	IndexStale   bool      `json:"index_stale,omitempty"`
}

type StatusStore struct{ dir string }

func NewStatusStore(dir string) *StatusStore { return &StatusStore{dir: dir} }

func (s *StatusStore) path(id string) (string, error) { return poolFile(s.dir, id, ".json") }

// Load returns the stored status, or a new one for a pool without a file.
func (s *StatusStore) Load(id string) (Status, error) {
	p, err := s.path(id)
	if err != nil {
		return Status{}, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{PoolID: id}, nil
	}
	if err != nil {
		return Status{}, err
	}
	var st Status
	if err := json.Unmarshal(b, &st); err != nil {
		return Status{}, fmt.Errorf("%s is corrupt: %w", p, err)
	}
	st.PoolID = id
	return st, nil
}

func (s *StatusStore) Save(st Status) error {
	p, err := s.path(st.PoolID)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p, append(b, '\n'), 0o600)
}

// All returns the status of every pool with a status file. A file that
// cannot be read or parsed does not hide the others: it is reported in bad
// (pool id -> error). err is only set when the folder cannot be listed.
func (s *StatusStore) All() (out []Status, bad map[string]error, err error) {
	es, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range es {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !ValidPoolID(id) {
			continue
		}
		st, err := s.Load(id)
		if err != nil {
			if bad == nil {
				bad = map[string]error{}
			}
			bad[id] = err
			continue
		}
		out = append(out, st)
	}
	return out, bad, nil
}
