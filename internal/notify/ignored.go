package notify

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/masteradmin-ch/blackup/internal/model"
)

const ignoredPrefix = "ignored:"

// maxShownPath caps a path in a hint (runes): it comes from another device, and a
// mail cannot carry a line of any length.
const maxShownPath = 200

// plainPath is a path for a text: anybody in the pool may have chosen it, so
// control and format characters become "?", and a long one is cut.
func plainPath(p string) string {
	p = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return '?'
		}
		return r
	}, p)
	if r := []rune(p); len(r) > maxShownPath {
		return string(r[:maxShownPath-1]) + "…"
	}
	return p
}

// IgnoredConditions hints at the newest set of each pool that holds ignored files
// from folders deleted or renamed on another device. The title goes to ntfy and so
// names the pool only (security review L3).
func IgnoredConditions(sets []model.AsideSet) map[string]model.AlarmCondition {
	newest := map[string]model.AsideSet{}
	for _, s := range sets {
		if n, ok := newest[s.PoolID]; !ok || s.At.After(n.At) {
			newest[s.PoolID] = s
		}
	}
	out := map[string]model.AlarmCondition{}
	for id, s := range newest {
		path, more := "", s.More
		if len(s.Paths) > 0 {
			path, more = plainPath(s.Paths[0]), more+len(s.Paths)-1
		}
		what, in := "Something was", "it"
		if path != "" {
			what = `"` + path + `" was`
			if more > 0 {
				what, in = fmt.Sprintf(`"%s" and %d more were`, path, more), "them"
			}
		}
		out[ignoredPrefix+id] = model.AlarmCondition{Severity: model.SeverityHint, PoolID: id,
			Title: "Files of " + s.Pool + " that are not synced were kept",
			Text: fmt.Sprintf("%s deleted or renamed on another device. Files that are not synced were in %s. They are kept here until %s: %s.",
				what, in, s.Until.Local().Format("2006-01-02"), plainPath(s.Folder)),
			Code: model.AlarmIgnoredKept,
			// folder stays exact, because the window opens it
			Args: map[string]string{"pool": s.Pool, "path": path, "more": strconv.Itoa(more), "until": s.Until.UTC().Format(time.RFC3339), "folder": s.Folder}}
	}
	return out
}

// syncIgnored updates the hints about files that were kept. A newer set than the
// one a hint is about is news, also if that hint was marked as read: the hint is
// resolved and raised again, which every version can read in the alarm log.
func (s *Service) syncIgnored(ctx context.Context) {
	if s.d.Aside == nil {
		return
	}
	sets, ok := s.asideSets(ctx)
	if !ok {
		return // unknown: the hints stay as they are
	}
	conds := IgnoredConditions(sets)
	known := map[string]model.AlarmCondition{}
	for _, a := range s.center.Active() {
		// the name of a set is the time it was made, so names compare like times
		if c, ok := conds[a.Key]; ok && filepath.Base(c.Args["folder"]) <= filepath.Base(a.Args["folder"]) {
			known[a.Key] = c
		}
	}
	s.center.Sync(ignoredPrefix, known)
	s.center.Sync(ignoredPrefix, conds)
}

// asideSets asks for the sets with a bounded wait, like statDisk: they are on the
// disks of the pools, and one that hangs must not hold up the alarms. While it
// hangs it is not asked again.
func (s *Service) asideSets(ctx context.Context) (sets []model.AsideSet, ok bool) {
	if !s.asideBusy.CompareAndSwap(false, true) {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, s.statTimeout)
	defer cancel()
	ch := make(chan []model.AsideSet, 1)
	ask := s.d.Aside
	go func() {
		sets := ask(ctx)
		s.asideBusy.Store(false) // before the answer: the next look may follow at once
		ch <- sets
	}()
	select {
	case sets = <-ch:
		return sets, ctx.Err() == nil // cut short, the list may lack some
	case <-ctx.Done():
		s.d.Log.Warn("cannot list the files that were moved aside; is a filesystem hanging?", "err", ctx.Err())
		return nil, false
	}
}
