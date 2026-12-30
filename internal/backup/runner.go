package backup

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
)

// Runner performs one backup run of one pool (spec §4.2, §5). It is not
// safe for concurrent use on the same repository; the Manager serializes.
type Runner struct {
	Borg           borg.Borg
	Index          *Index
	Catalogues     *Catalogues
	Now            func() time.Time
	Log            *slog.Logger
	CreateTimeout  time.Duration // default 6h
	PruneTimeout   time.Duration // default 1h
	CompactTimeout time.Duration // default 1h
	CompactEvery   time.Duration // default 7 days
}

// Job describes the pool to back up.
type Job struct {
	PoolID       string
	PoolName     string
	Dir          string
	Repo         string
	Settings     Settings
	Partial      bool
	AcceptShrink bool
}

// emptyRecheck is how long the scheduler waits after the empty guard fired.
const emptyRecheck = time.Hour

// shrinkTextPrefix starts every text written for a shrink hold; the empty
// guard writes other texts into Status.Suspicious.
const shrinkTextPrefix = "the pool shrank"

// heldShrinkText is the text of a shrink hold whose original numbers are
// gone; prev.LastFiles is already the shrunk count, so it names none.
func heldShrinkText(guardPct int, poolName string) string {
	return fmt.Sprintf("%s earlier (below %d%% of its files); old archives are kept until you run: blackup backup run %s --accept-shrink",
		shrinkTextPrefix, guardPct, poolName)
}

func dur(v, def time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return def
}

// Run backs job up. prev is the status as stored before the run (InRun set
// means the last run of this device did not finish).
func (r *Runner) Run(ctx context.Context, job Job, prev Status) (Status, RunEntry) {
	start := r.Now().UTC()
	st := prev
	st.PoolID, st.PoolName, st.LastRun, st.InRun, st.RunStarted = job.PoolID, job.PoolName, start, false, time.Time{}
	entry := RunEntry{Start: start, Partial: job.Partial}
	end := func(result, msg string) (Status, RunEntry) {
		entry.End, entry.Result, entry.Message = r.Now().UTC(), result, msg
		return st, entry
	}

	// Empty guard: a pool folder that lost its data (unmounted, wiped by a
	// sync accident) must not become the newest archive. --accept-shrink
	// confirms a pool that was emptied on purpose, but never a folder that
	// does not exist at all.
	if prev.LastFiles > 0 && (!job.AcceptShrink || !dirExists(job.Dir)) && !hasFiles(job.Dir) {
		st.State = StateSuspicious
		if dirExists(job.Dir) {
			st.Suspicious = fmt.Sprintf("pool folder is empty, but the last archive had %d files; "+
				"if this is intended, run: blackup backup run %s --accept-shrink", prev.LastFiles, job.PoolName)
		} else {
			st.Suspicious = fmt.Sprintf("pool folder %s does not exist, but the last archive had %d files", job.Dir, prev.LastFiles)
		}
		// No archive was made, so LastSuccess does not move and the
		// scheduler would see "changed" on every tick. NextAttempt makes
		// Decide wait; a manual run or --accept-shrink bypasses it. The
		// failure fields of an earlier FAILING state are dropped, so only
		// one of the two alarms stays raised.
		st.NextAttempt = r.Now().UTC().Add(emptyRecheck)
		st.Failures, st.FailingSince, st.LastError = 0, time.Time{}, ""
		return end(ResultSuspicious, st.Suspicious)
	}

	name := borg.ArchiveName(job.PoolName, start)
	timeout := dur(r.CreateTimeout, 6*time.Hour)
	res, err := r.create(ctx, job, name, timeout, prev.InRun)
	if err != nil {
		// borg may have made the archive all the same.
		r.Catalogues.MarkIncomplete(job.PoolID)
		if ctx.Err() != nil {
			// Stopped together with the daemon: not a failure, no alarm.
			// borg releases its lock on SIGINT (spike P10), but not when
			// it had to be killed after the kill delay: InRun stays set,
			// so the next run breaks a leftover lock (P11).
			st.InRun, st.RunStarted = true, start
			st.State = prev.State
			if st.State == StateRunning {
				st.State = StateOK
			}
			return end(ResultInterrupted, "stopped together with blackup")
		}
		return r.failed(&st, job, err, start, end)
	}

	st.LastSuccess, st.LastArchive, st.LastFiles, st.PartialSync = start, name, res.Files, job.Partial
	st.Failures, st.FailingSince, st.NextAttempt, st.LastError, st.Suspicious = 0, time.Time{}, time.Time{}, "", ""
	st.LastWarning = ""
	warn := func(w string) {
		if st.LastWarning == "" {
			st.LastWarning = borg.Clean(w, "")
		}
	}
	for _, w := range res.Warnings {
		warn(w)
	}
	entry.Archive, entry.Files, entry.NewBytes = name, res.Files, res.DedupBytes
	r.index(ctx, job, name, start, &st)

	guard := job.Settings.ShrinkGuardPct
	switch {
	case job.AcceptShrink:
		st.ShrinkHold = false
	case prev.ShrinkHold || (prev.LastFiles > 0 && guard > 0 && res.Files*100 < prev.LastFiles*guard):
		switch {
		case prev.ShrinkHold && strings.HasPrefix(prev.Suspicious, shrinkTextPrefix):
			st.Suspicious = prev.Suspicious
		case prev.ShrinkHold:
			// The empty guard overwrote the text meanwhile; prev.LastFiles
			// is already the shrunk count, so no numbers here.
			st.Suspicious = heldShrinkText(guard, job.PoolName)
		default:
			st.Suspicious = fmt.Sprintf("%s from %d to %d files (below %d%%); old archives are kept until you run: blackup backup run %s --accept-shrink",
				shrinkTextPrefix, prev.LastFiles, res.Files, guard, job.PoolName)
		}
		st.ShrinkHold = true
	}

	// After a stop request nothing more is started: the archive is made,
	// housekeeping simply happens in the next run.
	if !st.ShrinkHold && ctx.Err() == nil {
		r.housekeeping(ctx, job, prev, start, &st, &entry, warn)
	}

	if ctx.Err() == nil {
		r.count(ctx, job, &st, warn)
	}

	if st.ShrinkHold {
		st.State = StateSuspicious
		return end(ResultSuspicious, st.Suspicious)
	}
	st.State = StateOK
	if st.LastWarning != "" {
		return end(ResultWarning, st.LastWarning)
	}
	return end(ResultOK, "")
}

// create runs borg create with the create timeout. After an unfinished run
// of this device (unfinished) a leftover lock is broken first, and a single
// LockTimeout of the first borg call is retried at once (spike P11): the
// runner is serialized, so no borg of ours can be running.
func (r *Runner) create(ctx context.Context, job Job, name string, timeout time.Duration, unfinished bool) (borg.CreateResult, error) {
	if unfinished {
		r.breakLock(ctx, job)
	}
	res, err := r.createOnce(ctx, job, name, timeout)
	if err != nil && unfinished && borg.IsLockProblem(err) && ctx.Err() == nil {
		r.breakLock(ctx, job)
		res, err = r.createOnce(ctx, job, name, timeout)
	}
	return res, err
}

func (r *Runner) breakLock(ctx context.Context, job Job) {
	r.Log.Warn("the last backup run did not finish; breaking its lock", "pool", job.PoolName, "repo", job.Repo)
	if err := r.Borg.BreakLock(ctx, job.Repo); err != nil {
		r.Log.Warn("break-lock failed", "pool", job.PoolName, "err", err)
	}
}

func (r *Runner) createOnce(ctx context.Context, job Job, name string, timeout time.Duration) (borg.CreateResult, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := r.Borg.Create(cctx, job.Repo, name, job.Dir)
	if err != nil && cctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		err = fmt.Errorf("create timed out after %v", timeout)
	}
	return res, err
}

// index stores the file list of the new archive, also in the catalogue. A
// failure only marks the index stale and the catalogue incomplete (count may
// not get to add the archive to it); the backup itself is fine.
func (r *Runner) index(ctx context.Context, job Job, name string, start time.Time, st *Status) {
	items, err := r.Borg.Items(ctx, job.Repo, name)
	if err != nil {
		st.IndexStale = true
		r.Log.Warn("cannot list the new archive for the index", "pool", job.PoolName, "err", err)
		r.Catalogues.MarkIncomplete(job.PoolID)
		return
	}
	a := borg.Archive{Name: name, Time: start}
	if err := r.Index.Write(job.PoolID, a, items); err != nil {
		st.IndexStale = true
		r.Log.Warn("cannot write the archive index", "pool", job.PoolName, "err", err)
		r.Catalogues.MarkIncomplete(job.PoolID)
		return
	}
	r.Catalogues.Added(job.PoolID, a, items)
}

// housekeeping runs prune and (at most every CompactEvery) compact. Their
// failures are warnings: the new archive is safe.
func (r *Runner) housekeeping(ctx context.Context, job Job, prev Status, start time.Time, st *Status, entry *RunEntry, warn func(string)) {
	pctx, cancel := context.WithTimeout(ctx, dur(r.PruneTimeout, time.Hour))
	pr, err := r.Borg.Prune(pctx, job.Repo, job.Settings.Retention())
	cancel()
	switch {
	case err != nil && ctx.Err() != nil:
		// borg may have deleted archives before the stop.
		st.IndexStale = true
		return
	case err != nil:
		warn("prune failed: " + err.Error())
		r.Log.Error("prune failed", "pool", job.PoolName, "err", err)
	default:
		entry.Pruned = len(pr.Pruned)
		if err := r.Index.Remove(job.PoolID, pr.Pruned...); err != nil {
			st.IndexStale = true
			r.Log.Warn("cannot remove pruned archives from the index", "pool", job.PoolName, "err", err)
		} else {
			r.Catalogues.Dropped(job.PoolID, pr.Pruned...)
		}
	}

	if start.Sub(prev.LastCompact) < dur(r.CompactEvery, 7*24*time.Hour) {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, dur(r.CompactTimeout, time.Hour))
	err = r.Borg.Compact(cctx, job.Repo)
	cancel()
	switch {
	case err != nil && ctx.Err() != nil:
	case err != nil:
		warn("compact failed: " + err.Error())
		r.Log.Error("compact failed", "pool", job.PoolName, "err", err)
	default:
		st.LastCompact = start
	}
}

// count refreshes the archive count and the repository size, and notices
// archives that are missing from the index.
func (r *Runner) count(ctx context.Context, job Job, st *Status, warn func(string)) {
	if as, err := r.Borg.Archives(ctx, job.Repo); err == nil {
		st.Archives = len(as)
		indexed, err := r.Index.Archives(job.PoolID)
		if err != nil {
			st.IndexStale = true
		}
		have := map[string]bool{}
		for _, a := range indexed {
			have[a.Name] = true
		}
		inRepo := map[string]bool{}
		for _, a := range as {
			inRepo[a.Name] = true
			if !have[a.Name] {
				st.IndexStale = true
			}
		}
		for _, a := range indexed {
			if !inRepo[a.Name] {
				st.IndexStale = true // a version that no longer exists
			}
		}
		r.Catalogues.Reconciled(job.PoolID, as)
	} else {
		warn("cannot count archives: " + err.Error())
	}
	if info, err := r.Borg.RepoInfo(ctx, job.Repo); err == nil {
		st.DedupBytes = info.DedupBytes
	} else {
		warn("cannot read the repository size: " + err.Error())
		r.Log.Warn("cannot read the repository size", "pool", job.PoolName, "err", err)
	}
}

func (r *Runner) failed(st *Status, job Job, err error, start time.Time, end func(string, string) (Status, RunEntry)) (Status, RunEntry) {
	st.LastError = borg.Clean(err.Error(), "")
	// A failure drops a stale suspicion text from an earlier empty guard.
	// An active shrink hold lasts until --accept-shrink, so its text (and
	// alarm) stay, restored if the empty guard had overwritten it.
	switch {
	case !st.ShrinkHold:
		st.Suspicious = ""
	case !strings.HasPrefix(st.Suspicious, shrinkTextPrefix):
		st.Suspicious = heldShrinkText(job.Settings.ShrinkGuardPct, job.PoolName)
	}
	if st.FailingSince.IsZero() {
		st.FailingSince = start
	}
	st.Failures++
	if borg.IsConfigProblem(err) {
		st.State, st.NextAttempt = StateConfigError, time.Time{}
		return end(ResultConfigError, st.LastError)
	}
	st.State = StateFailing
	st.NextAttempt = r.Now().UTC().Add(Backoff(st.Failures))
	return end(ResultFailed, st.LastError)
}

func dirExists(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}

// hasFiles reports whether dir contains at least one regular file that a
// backup would include, i.e. outside Syncthing's own entries (borg.IsInternal).
func hasFiles(dir string) bool {
	// WalkDir does not descend into a root that is a symlink.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	found := false
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil || rel == "." {
			return nil
		}
		if borg.IsInternal(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}
