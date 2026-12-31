package pool

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/masteradmin-ch/blackup/internal/aside"
	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// asideRecords remembers which folders, deleted on another device, the sets
// belong to. It is not in the pool, where anybody could change it.
type asideRecords struct {
	mu     sync.Mutex
	file   string
	log    *slog.Logger
	loaded bool
	pools  map[string]map[string][]string // pool ID -> set -> folders, sorted
}

// load reads the file once. The caller holds mu.
func (r *asideRecords) load() {
	if r.loaded {
		return
	}
	r.loaded = true
	b, err := os.ReadFile(r.file)
	if err == nil {
		err = json.Unmarshal(b, &r.pools)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.log.Warn("cannot read which folders the files moved aside belong to", "err", err)
	}
	if r.pools == nil {
		r.pools = map[string]map[string][]string{}
	}
}

func (r *asideRecords) save() {
	b, err := json.MarshalIndent(r.pools, "", "  ")
	if err == nil {
		err = fsutil.WriteFileAtomic(r.file, append(b, '\n'), 0o600)
	}
	if err != nil {
		r.log.Warn("cannot remember which folders the files moved aside belong to", "err", err)
	}
}

func (r *asideRecords) get(pool, set string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	return slices.Clone(r.pools[pool][set])
}

func (r *asideRecords) add(pool, set, folder string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	old := r.pools[pool][set]
	now := slices.Clone(old)
	if i, found := slices.BinarySearchFunc(now, folder, cmp.Compare[string]); !found {
		now = topmost(slices.Insert(now, i, folder))
	}
	if slices.Equal(old, now) {
		return
	}
	if r.pools[pool] == nil {
		r.pools[pool] = map[string][]string{}
	}
	r.pools[pool][set] = now
	r.save()
}

// keep forgets the sets of the pool that are not in sets.
func (r *asideRecords) keep(pool string, sets []aside.Set) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	n := len(r.pools[pool])
	maps.DeleteFunc(r.pools[pool], func(name string, _ []string) bool {
		return !slices.ContainsFunc(sets, func(s aside.Set) bool { return s.Name == name })
	})
	if len(r.pools[pool]) != n {
		r.save()
	}
}

func (r *asideRecords) keepPools(there func(id string) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	n := len(r.pools)
	maps.DeleteFunc(r.pools, func(id string, _ map[string][]string) bool { return !there(id) })
	if len(r.pools) != n {
		r.save()
	}
}
