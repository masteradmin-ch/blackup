package notify

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/model"
)

const ignoredPrefix = "ignored:"

// A line of a mail holds 998 bytes. That caps the text of a hint, in which the first
// path comes from another device. The place of the files gets all the room that is
// left, because people copy it.
const (
	maxShownPath = 300
	maxHint      = 980 // IgnoredOnHub makes it a little longer
)

// clockSlack is how far ahead of now a set may be dated without being taken for
// one that was made while the clock was wrong.
const clockSlack = time.Hour

const (
	keptHere  = "They are kept here until "
	keptOnHub = "They are kept on the hub until "
)

// plainPath is a path for a text: anybody in the pool may have chosen it, so
// control, format and line separating characters become "?", and one with more than
// limit bytes is cut.
func plainPath(p string, limit int) string {
	p = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return '?'
		}
		return r
	}, p)
	if len(p) <= limit {
		return p
	}
	end := limit - len("…")
	for !utf8.RuneStart(p[end]) {
		end--
	}
	return p[:end] + "…"
}

// newestSets are the newest sets by pool ID. A set dated after now would hide all
// that follow; it counts only if there is no other.
func newestSets(sets []model.AsideSet, now time.Time) map[string]model.AsideSet {
	future := func(s model.AsideSet) bool { return s.At.After(now.Add(clockSlack)) }
	newest := map[string]model.AsideSet{}
	for _, s := range sets {
		n, ok := newest[s.PoolID]
		if !ok || (future(s) == future(n) && s.At.After(n.At)) || (future(n) && !future(s)) {
			newest[s.PoolID] = s
		}
	}
	return newest
}

// IgnoredConditions hints at the newest set of each pool that holds ignored files
// from folders deleted or renamed on another device. The title goes to ntfy and so
// names the pool only (security review L3).
func IgnoredConditions(sets []model.AsideSet, now time.Time) map[string]model.AlarmCondition {
	out := map[string]model.AlarmCondition{}
	for id, s := range newestSets(sets, now) {
		path, more := "", s.More
		if len(s.Paths) > 0 {
			path, more = plainPath(s.Paths[0], maxShownPath), more+len(s.Paths)-1
		}
		what, in := "Something was", "it"
		if path != "" {
			what = `"` + path + `" was`
			if more > 0 {
				what, in = fmt.Sprintf(`"%s" and %d more were`, path, more), "them"
			}
		}
		text := fmt.Sprintf("%s deleted or renamed on another device. Files that are not synced were in %s. %s%s: ",
			what, in, keptHere, s.Until.Local().Format("2006-01-02"))
		out[ignoredPrefix+id] = model.AlarmCondition{Severity: model.SeverityHint, PoolID: id,
			Title: "Files of " + s.Pool + " that are not synced were kept",
			Text:  text + plainPath(s.Folder, maxHint-len(text)-1) + ".",
			Code:  model.AlarmIgnoredKept,
			// folder stays exact, because the window opens it
			Args: map[string]string{"pool": s.Pool, "path": path, "more": strconv.Itoa(more), "until": s.Until.UTC().Format(time.RFC3339), "folder": s.Folder}}
	}
	return out
}

// IgnoredOnHub is the text of such a hint for a client of the hub it is from: to
// that reader, "here" would be the own device.
func IgnoredOnHub(text string) string { return strings.Replace(text, keptHere, keptOnHub, 1) }

// newsAgain is after what time a new set is news although it is about a folder that
// a hint has named. A program that goes on writing into a folder deleted elsewhere
// makes a new set every few minutes.
const newsAgain = 24 * time.Hour

// syncIgnored updates the hints about files that were kept. A set with news, see
// ignoredNews, resolves the hint before it, also if that was marked as read, and
// raises a new one, which every version can read in the alarm log. Any other set
// only changes the text of the hint.
func (s *Service) syncIgnored(ctx context.Context) {
	if s.d.Aside == nil {
		return
	}
	sets, unknown, ok := s.asideSets(ctx)
	if !ok {
		return // unknown: the hints stay as they are
	}
	now, history := s.d.Now(), s.center.History(time.Time{})
	s.noteHinted(history, sets)
	conds, newest := IgnoredConditions(sets, now), newestSets(sets, now)
	known := map[string]model.AlarmCondition{}
	for _, a := range s.center.Active() {
		id, ours := strings.CutPrefix(a.Key, ignoredPrefix)
		if !ours {
			continue
		}
		c, ok := conds[a.Key]
		// a hint whose arguments v0.8.0 dropped counts as one about this set
		if ok && setOf(a.Args) != "" && s.ignoredNews(history, newest[id]) {
			continue
		}
		if slices.Contains(unknown, id) {
			c, ok = a.Condition(), true // the folder of the pool is away: nothing is known to be gone
			conds[a.Key] = c
		}
		if ok {
			known[a.Key] = c
		}
	}
	s.center.Sync(ignoredPrefix, known)
	s.center.Sync(ignoredPrefix, conds)
}

// noteHinted remembers for every hint, also those that are over, the set that it was
// raised for: later the hint is about others, and the log keeps only the last one.
// After a restart that one has to do.
func (s *Service) noteHinted(history []Alarm, sets []model.AsideSet) {
	hinted := map[string]model.AsideSet{}
	for _, a := range history {
		if !strings.HasPrefix(a.Key, ignoredPrefix) {
			continue
		}
		set, noted := s.hinted[a.ID]
		if !noted {
			i := slices.IndexFunc(sets, func(x model.AsideSet) bool {
				return ignoredPrefix+x.PoolID == a.Key && filepath.Base(x.Folder) == setOf(a.Args)
			})
			if i >= 0 {
				set = sets[i]
			} else if a.Args["more"] == "0" && a.Args["path"] != "" { // the set is gone
				set = model.AsideSet{Folder: a.Args["folder"], Paths: []string{a.Args["path"]}}
			}
		}
		hinted[a.ID] = set
	}
	s.hinted = hinted
}

// ignoredNews reports whether set is news to the user: no hint in history was about
// it, and those raised in the last day did not name all of its folders. They may have
// done so together, as two folders can take turns. If more folders are in a set than
// its list holds, only a set with the same list counts.
func (s *Service) ignoredNews(history []Alarm, set model.AsideSet) bool {
	name, folders := filepath.Base(set.Folder), map[string]bool{}
	for _, a := range history {
		if a.Key != ignoredPrefix+set.PoolID {
			continue
		}
		told := s.hinted[a.ID]
		if setOf(a.Args) == name || filepath.Base(told.Folder) == name {
			return false
		}
		if age := s.d.Now().Sub(a.Raised); age < -clockSlack || age > newsAgain {
			continue
		}
		if len(set.Paths) > 0 && slices.Equal(told.Paths, set.Paths) && told.More == set.More {
			return false
		}
		for _, p := range told.Paths {
			folders[p] = true
		}
	}
	return set.More > 0 || len(set.Paths) == 0 || slices.ContainsFunc(set.Paths, func(p string) bool { return !folders[p] })
}

// setOf is the name of the set a hint is about, "" if it does not say.
func setOf(args map[string]string) string {
	if args["folder"] == "" {
		return ""
	}
	return filepath.Base(args["folder"])
}

// asideSets asks for the sets with a bounded wait, like statDisk: they are on the
// disks of the pools, and one that hangs must not hold up the alarms. While it
// hangs it is not asked again.
func (s *Service) asideSets(ctx context.Context) (sets []model.AsideSet, unknown []string, ok bool) {
	if !s.asideBusy.CompareAndSwap(false, true) {
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, s.statTimeout)
	defer cancel()
	done := make(chan struct{})
	ask := s.d.Aside
	var gotSets []model.AsideSet // read only after done
	var gotUnknown []string
	go func() {
		gotSets, gotUnknown = ask(ctx)
		s.asideBusy.Store(false) // before the answer: the next look may follow at once
		close(done)
	}()
	select {
	case <-done:
		return gotSets, gotUnknown, ctx.Err() == nil // cut short, the list may lack some
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) { // else the daemon stops
			s.d.Log.Warn("cannot list the files that were moved aside; is a filesystem hanging?")
		}
		return nil, nil, false
	}
}
