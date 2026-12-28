package pool

import (
	"context"
	"path/filepath"

	"github.com/masteradmin-ch/blackup/internal/conflict"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
)

// ConflictCounts counts the Syncthing conflict copies, and the files they
// belong to, in the folder of every pool this device is a member of, by pool ID; pools without copies and
// unreadable folders are absent. The walk runs without holding m.mu (it may
// take long on big pools) and stops when ctx ends; the watch summary calls
// it throttled, never per evaluation (Phase-4 spec §4.1).
func (m *Manager) ConflictCounts(ctx context.Context) (map[string]model.ConflictCount, error) {
	type target struct{ id, path string }
	m.mu.Lock()
	var ts []target
	for _, p := range m.d.Store.Pools() {
		if p.Status == store.StatusMember {
			ts = append(ts, target{p.ID, p.Path})
		}
	}
	m.mu.Unlock()
	out := make(map[string]model.ConflictCount, len(ts))
	for _, t := range ts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, err := conflictFiles(ctx, t.path)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue // an unreadable folder: the pool's own status shows why
		}
		if len(files) > 0 {
			out[t.id] = model.ConflictCount{Copies: len(files), Files: conflictedFiles(files)}
		}
	}
	return out, nil
}

// conflictedFiles is the number of files the listed conflict copies belong to.
func conflictedFiles(copies []string) int {
	files := map[string]bool{}
	for _, c := range copies {
		if current, _, ok := conflict.Parse(filepath.ToSlash(c)); ok {
			files[current] = true
		}
	}
	return len(files)
}
