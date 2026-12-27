// Package stats keeps this device's transfer statistics and when each pool
// member was last completely in sync, in one local JSON file.
//
// Syncthing reports each connection's inBytesTotal/outBytesTotal since it
// was established; the spike (spec §9.1) found these per-device counters
// reset to 0 not only when Syncthing itself restarts, but also on a real
// disconnect (peer process gone, network gone, or the device paused) and
// again on reconnect. Observe treats every such counter decrease the same
// way, whatever caused it: the new value is added in full, as if it were a
// fresh start.
package stats

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// keepDays is how long daily figures and inactive devices are kept.
const keepDays = 90

var ErrCorrupt = errors.New("statistics file is corrupt")

type Traffic struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

func (t Traffic) add(o Traffic) Traffic { return Traffic{In: t.In + o.In, Out: t.Out + o.Out} }

// Counter is Syncthing's running byte count for one connection since it was
// established (or since the last disconnect/restart reset it to 0).
type Counter struct{ In, Out int64 }

type Summary struct{ Today, Week, Total Traffic }

type device struct {
	RawIn      int64              `json:"raw_in"`
	RawOut     int64              `json:"raw_out"`
	Total      Traffic            `json:"total"`
	Days       map[string]Traffic `json:"days"`
	LastActive time.Time          `json:"last_active"`
}

type file struct {
	Version    int                             `json:"version"`
	Devices    map[string]*device              `json:"devices"`
	LastSynced map[string]map[string]time.Time `json:"last_synced"`
}

// Store is safe for concurrent use.
type Store struct {
	path  string
	now   func() time.Time
	mu    sync.Mutex
	f     file
	dirty bool
	// softDirty: only figures that change all the time changed (traffic
	// counters of known devices, refreshed LastSynced times). They are saved
	// at most every softSaveEvery and on Flush (a crash loses at most that
	// much), so the file is not rewritten every minute.
	softDirty bool
	lastSave  time.Time
}

// softSaveEvery bounds how often a change that is only "soft" is persisted.
const softSaveEvery = 15 * time.Minute

func empty() file {
	return file{Version: 1, Devices: map[string]*device{}, LastSynced: map[string]map[string]time.Time{}}
}

// Load reads path. A missing file gives an empty store; a corrupt one too,
// together with an error wrapping ErrCorrupt (the store is usable).
func Load(path string, now func() time.Time) (*Store, error) {
	s := &Store{path: path, now: now, f: empty(), lastSave: now()}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	f := empty()
	if err := json.Unmarshal(b, &f); err != nil {
		return s, fmt.Errorf("%s: %w: %v", path, ErrCorrupt, err)
	}
	if f.Devices == nil {
		f.Devices = map[string]*device{}
	}
	if f.LastSynced == nil {
		f.LastSynced = map[string]map[string]time.Time{}
	}
	for id, d := range f.Devices {
		if d == nil { // hand-edited or damaged entry: forget just this device
			delete(f.Devices, id)
			continue
		}
		if d.Days == nil {
			d.Days = map[string]Traffic{}
		}
	}
	s.f = f
	return s, nil
}

func (s *Store) day(t time.Time) string { return t.In(time.Local).Format("2006-01-02") }

// Observe adds the growth of each connection's byte counters since the last
// call. A counter below its last value means the connection was reset --
// Syncthing restarted, or the peer disconnected and possibly reconnected
// (spec §9.1) -- and it counts from zero again: then its whole value is new
// traffic.
func (s *Store) Observe(counters map[string]Counter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for dev, c := range counters {
		d := s.f.Devices[dev]
		if d == nil {
			d = &device{Days: map[string]Traffic{}}
			s.f.Devices[dev] = d
			s.dirty = true
		}
		delta := Traffic{In: grow(c.In, d.RawIn), Out: grow(c.Out, d.RawOut)}
		if d.RawIn != c.In || d.RawOut != c.Out {
			d.RawIn, d.RawOut = c.In, c.Out
			s.softDirty = true // connected peers move these every minute (keep-alives)
		}
		if delta == (Traffic{}) {
			continue
		}
		s.softDirty = true
		d.Total = d.Total.add(delta)
		day := s.day(now)
		d.Days[day] = d.Days[day].add(delta)
		d.LastActive = now
	}
}

// grow returns how much a monotonically increasing counter grew since last
// time. If it went down (connection reset by a disconnect or a Syncthing
// restart, spec §9.1), the counter started over at 0, so the whole new
// value counts.
func grow(now, last int64) int64 {
	if now >= last {
		return now - last
	}
	return now
}

// MarkSynced records that dev was completely in sync with pool at at. A
// first value is saved with the next Save; a refresh of a known one only
// after softSaveEvery (see Store.softDirty).
func (s *Store) MarkSynced(pool, dev string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f.LastSynced[pool] == nil {
		s.f.LastSynced[pool] = map[string]time.Time{}
	}
	old, known := s.f.LastSynced[pool][dev]
	if known && old.Equal(at) {
		return
	}
	s.f.LastSynced[pool][dev] = at
	if known {
		s.softDirty = true
	} else {
		s.dirty = true
	}
}

func (s *Store) LastSynced(pool, dev string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.f.LastSynced[pool][dev]
	return t, ok
}

func (s *Store) Traffic(dev string) Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.f.Devices[dev]
	if d == nil {
		return Summary{}
	}
	now := s.now()
	sum := Summary{Total: d.Total, Today: d.Days[s.day(now)]}
	for i := range 7 {
		sum.Week = sum.Week.add(d.Days[s.day(now.AddDate(0, 0, -i))])
	}
	return sum
}

func (s *Store) Devices() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.f.Devices))
}

func (s *Store) ForgetPool(pool string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.f.LastSynced[pool]; ok {
		delete(s.f.LastSynced, pool)
		s.dirty = true
	}
}

// Prune drops daily figures older than keepDays and devices for which keep
// returns false and that had no traffic for keepDays.
func (s *Store) Prune(keep func(dev string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	oldest := s.day(now.AddDate(0, 0, -keepDays))
	for dev, d := range s.f.Devices {
		for day := range d.Days {
			if day < oldest {
				delete(d.Days, day)
				s.dirty = true
			}
		}
		if !keep(dev) && now.Sub(d.LastActive) > keepDays*24*time.Hour {
			delete(s.f.Devices, dev)
			s.dirty = true
		}
	}
}

// Save writes the file if something changed since the last Save; changes
// that are only soft (see Store.softDirty) wait up to softSaveEvery.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty && !(s.softDirty && s.now().Sub(s.lastSave) >= softSaveEvery) {
		return nil
	}
	return s.write()
}

// Flush writes every pending change now (daemon shutdown).
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty && !s.softDirty {
		return nil
	}
	return s.write()
}

// write saves the file. The caller holds s.mu.
func (s *Store) write() error {
	b, err := json.MarshalIndent(s.f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(s.path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	s.dirty, s.softDirty, s.lastSave = false, false, s.now()
	return nil
}
