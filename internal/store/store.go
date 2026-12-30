// Package store persists which pools exist on this machine and where.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

type Status string

const (
	StatusJoining  Status = "joining"
	StatusMember   Status = "member"
	StatusRejected Status = "rejected"
	StatusRemoved  Status = "removed"
	StatusLeaving  Status = "leaving"
)

var (
	ErrNotFound  = errors.New("pool not found")
	ErrAmbiguous = errors.New("pool reference is ambiguous")
)

// Pool is the local record of one pool.
type Pool struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Status   Status    `json:"status"`
	Invite   string    `json:"invite,omitempty"` // code used while joining
	JoinedAt time.Time `json:"joined_at"`
	LeftAt   time.Time `json:"left_at,omitempty"`
	// RemovedNotice is set while status removed is only known from another
	// member's removal notice: the lamport of the announced removal. Such a
	// removal is provisional until the local ledger confirms or refutes it.
	RemovedNotice uint64 `json:"removed_notice,omitempty"`
	// RemovedNoticeAt is when the provisional removal began; after the
	// removal notice period it becomes final.
	RemovedNoticeAt time.Time `json:"removed_notice_at,omitzero"`
	// OwnSeq is the highest seq this device wrote to (or read from) its own
	// log in the pool's control folder. It lives outside the control folder,
	// so a deleted or truncated own log is noticed instead of restarted.
	OwnSeq uint64 `json:"own_seq,omitempty"`
	// OwnLogVerified records that, during this membership, the control
	// folder was once idle and in sync with a connected member: an own log
	// from an earlier membership would have arrived then (and raised
	// OwnSeq). From then on the own-log gate needs no connected member.
	// Cleared when the membership ends; a re-join starts a fresh entry.
	OwnLogVerified bool `json:"own_log_verified,omitempty"`
	// KeepVersionsS is how long Syncthing keeps replaced versions of files
	// in the pool's .stversions (seconds, 0 = no versions); nil means the
	// default (Phase-3 spec §7a.1). Local to this device.
	KeepVersionsS *int `json:"keep_versions_s,omitempty"`
	// MarkerPending is set from the creation or join until the marker that
	// Syncthing puts into the pool folder was seen for the first time. After
	// that a missing marker means that the folder is not there.
	MarkerPending bool `json:"marker_pending,omitempty"`
}

type file struct {
	Version int    `json:"version"`
	Pools   []Pool `json:"pools"`
}

// Store is safe for concurrent use.
type Store struct {
	mu    sync.Mutex
	path  string
	pools []Pool
}

// Open loads the store from path. A missing file is not an error: it means
// no pools have been recorded yet.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s is corrupt: %w", path, err)
	}
	s.pools = f.Pools
	return s, nil
}

// Pools returns a copy of all pools, sorted by name.
func (s *Store) Pools() []Pool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.pools)
	slices.SortFunc(out, func(a, b Pool) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Get returns the pool with the given id.
func (s *Store) Get(id string) (Pool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return Pool{}, false
	}
	return s.pools[i], true
}

// Put inserts or replaces the pool with the same ID and persists the store.
// OwnSeq never decreases while the entry exists: a Put of an older copy
// keeps the stored, higher value.
func (s *Store) Put(p Pool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.pools)
	if i := s.index(p.ID); i >= 0 {
		p.OwnSeq = max(p.OwnSeq, next[i].OwnSeq)
		next[i] = p
	} else {
		next = append(next, p)
	}
	return s.save(next)
}

// Delete removes the pool with the given id and persists the store.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return ErrNotFound
	}
	return s.save(slices.Delete(slices.Clone(s.pools), i, i+1))
}

// Resolve finds a pool by its ID, by exact name or by a unique ID prefix of
// at least 4 characters, in this order: a name that looks like the ID of
// another pool must not take its place.
func (s *Store) Resolve(ref string) (Pool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(ref); i >= 0 {
		return s.pools[i], nil
	}
	for _, p := range s.pools {
		if p.Name == ref {
			return p, nil
		}
	}
	if len(ref) < 4 {
		return Pool{}, fmt.Errorf("%w: %s", ErrNotFound, ref)
	}
	var hits []Pool
	for _, p := range s.pools {
		if strings.HasPrefix(p.ID, strings.ToLower(ref)) {
			hits = append(hits, p)
		}
	}
	switch len(hits) {
	case 0:
		return Pool{}, fmt.Errorf("%w: %s", ErrNotFound, ref)
	case 1:
		return hits[0], nil
	default:
		return Pool{}, fmt.Errorf("%w: %s", ErrAmbiguous, ref)
	}
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.pools, func(p Pool) bool { return p.ID == id })
}

// save persists next and only then makes it the in-memory state.
func (s *Store) save(next []Pool) error {
	b, err := json.MarshalIndent(file{Version: 1, Pools: next}, "", "  ")
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(s.path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	s.pools = next
	return nil
}
