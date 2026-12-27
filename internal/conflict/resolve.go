package conflict

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

// Values of ResolveRequest.Keep.
const (
	KeepCurrent = "current"
	KeepCopy    = "copy"
)

// Values of ResolveItemResult.Result and its skip reasons; a failed move is
// reported as "error: <message>".
const (
	ResultResolved   = "resolved"
	ResultSkipped    = "skipped"
	ReasonChanged    = "changed"
	ReasonNotFound   = "not_found"
	ReasonAmbiguous  = "ambiguous"
	ReasonNotRegular = "not_regular"
)

// Seams for tests: noReplace to fake a file system without renameat2 or a
// failing move, lstat to fake a stat error, link to fake a file system
// without hard links, moveIntoPlace to fail the copy -> current move of take
// copy (the rollback itself always uses place).
var (
	noReplace     = fsmove.NoReplace
	lstat         = (*os.Root).Lstat
	link          = (*os.Root).Link
	moveIntoPlace = place
)

// Resolve resolves conflict copies below root (spec §4.2). keep "current"
// moves each copy into .stversions under its own name; keep "copy" moves the
// current file there under the current name (if it exists) and renames the
// copy to the current name. Nothing is deleted or overwritten here (Syncthing
// expires .stversions after the pool's version keeping).
//
// The error is only for a bad request (KindUsage): keep not "current" or
// "copy", no items, a path that is not a clean relative conflict-copy name,
// a copy or current that is one of Syncthing's own files (see Internal), or
// the same copy listed twice. Every per-item problem is a skipped result,
// and results keep the request order. Origin in a result is the short device
// ID from the copy name; mapping it to a member name is the caller's job.
func Resolve(root *os.Root, req model.ResolveRequest, now time.Time) (model.ResolveResult, error) {
	paths, currents, err := validate(req)
	if err != nil {
		return model.ResolveResult{}, err
	}
	perCurrent := map[string]int{}
	for _, c := range currents {
		perCurrent[c]++
	}
	res := model.ResolveResult{Items: make([]model.ResolveItemResult, 0, len(req.Items))}
	for i, it := range req.Items {
		_, shortID, _ := Parse(paths[i])
		out := model.ResolveItemResult{Path: it.Path, CurrentPath: currents[i], Origin: shortID}
		reason := ReasonAmbiguous
		if req.Keep == KeepCurrent || perCurrent[currents[i]] == 1 {
			reason = resolveOne(root, req.Keep, paths[i], currents[i], it.Expect, now)
		}
		if reason == "" {
			out.Result = ResultResolved
			res.Resolved++
		} else {
			out.Result, out.Reason = ResultSkipped, reason
			res.Skipped++
		}
		res.Items = append(res.Items, out)
	}
	return res, nil
}

// validate checks the request and returns the cleaned copy paths and their
// current paths, index for index.
func validate(req model.ResolveRequest) (paths, currents []string, err error) {
	if req.Keep != KeepCurrent && req.Keep != KeepCopy {
		return nil, nil, model.Errorf(model.KindUsage, "keep must be %q or %q, not %q", KeepCurrent, KeepCopy, req.Keep)
	}
	if len(req.Items) == 0 {
		return nil, nil, model.Errorf(model.KindUsage, "no conflict copies given")
	}
	seen := map[string]bool{}
	for _, it := range req.Items {
		p, err := versions.CleanRel(it.Path)
		if err != nil {
			return nil, nil, model.Errorf(model.KindUsage, "%s: %v", it.Path, err)
		}
		current, _, ok := Parse(p)
		if !ok {
			return nil, nil, model.Errorf(model.KindUsage, "%s is not a conflict copy", it.Path)
		}
		if Internal(p, current) {
			return nil, nil, model.Errorf(model.KindUsage, "%s belongs to Syncthing's own files and is not resolved here", it.Path)
		}
		if seen[p] {
			return nil, nil, model.Errorf(model.KindUsage, "%s is listed twice", it.Path)
		}
		seen[p] = true
		paths, currents = append(paths, p), append(currents, current)
	}
	return paths, currents, nil
}

// resolveOne re-stats both sides, compares them with the expectation and
// moves the files. It returns "" when resolved, else the skip reason.
func resolveOne(root *os.Root, keep, copy, current string, want model.ResolveExpect, now time.Time) string {
	ci, err := lstat(root, copy)
	if errors.Is(err, fs.ErrNotExist) {
		return ReasonNotFound
	}
	if err != nil {
		return errReason(err)
	}
	if !ci.Mode().IsRegular() {
		return ReasonNotRegular
	}
	// Only "does not exist" counts as missing; any other stat error must not
	// let take copy rename the copy over a file it could not look at.
	var cur model.ConflictSide
	curInfo, err := lstat(root, current)
	switch {
	case err == nil:
		cur = side(curInfo)
	case !errors.Is(err, fs.ErrNotExist):
		return errReason(err)
	}
	if !sameSide(side(ci), want.Copy) || !sameSide(cur, want.Current) {
		return ReasonChanged
	}
	if keep == KeepCurrent {
		// Under the copy's own name: copies of one current stashed under
		// the current's name would form one version series, which
		// Syncthing's staggered cleanup thins to one version per interval.
		if _, err := versions.StashAs(root, copy, copy, now); err != nil {
			return errReason(err)
		}
		return ""
	}
	if !cur.Exists {
		if err := moveIntoPlace(root, copy, current); err != nil {
			return errReason(err)
		}
		return ""
	}
	if !curInfo.Mode().IsRegular() {
		return ReasonNotRegular
	}
	return takeCopy(root, copy, current, now)
}

// takeCopy stashes the existing current file and moves the copy into its
// place; if that move fails, the stashed file goes back to the current name.
func takeCopy(root *os.Root, copy, current string, now time.Time) string {
	kept, err := versions.StashAs(root, current, current, now)
	if err != nil {
		return errReason(err)
	}
	err = moveIntoPlace(root, copy, current)
	if err == nil {
		return ""
	}
	if rerr := place(root, kept, current); rerr != nil {
		return errReason(fmt.Errorf("%w; putting the current file back failed (%v), it is kept as %s", err, rerr, kept))
	}
	return errReason(err)
}

// sameSide compares a re-stat with the expectation. Size and mtime count
// only for an existing side; mtimes compare with Equal (exact to the
// nanosecond, independent of location), which the JSON round trip keeps.
func sameSide(got, want model.ConflictSide) bool {
	if got.Exists != want.Exists {
		return false
	}
	return !got.Exists || (got.Size == want.Size && got.MTime.Equal(want.MTime))
}

func errReason(err error) string {
	return "error: " + err.Error()
}

// place moves src to dst without ever replacing an existing dst: one
// renameat2(RENAME_NOREPLACE) through folders opened in root (spec v0.5.1
// §4), which fails with fs.ErrExist if dst exists. Where the kernel or file
// system lacks it, place falls back to the v0.5.0 way: it hard-links src to
// dst (fails if dst exists) and then removes src, or without hard links it
// checks dst with Lstat and renames; the residual races there are a newer
// src removed after the link, or a dst created between Lstat and Rename,
// which would be replaced. On an error src is still in place and dst is
// unchanged.
func place(root *os.Root, src, dst string) error {
	err := noReplace(root, src, dst)
	if !errors.Is(err, fsmove.ErrUnsupported) {
		return err
	}
	err = link(root, src, dst)
	if err == nil {
		if err := root.Remove(src); err != nil {
			_ = root.Remove(dst)
			return err
		}
		return nil
	}
	if !linkUnsupported(err) {
		return err
	}
	_, err = root.Lstat(dst)
	if err == nil {
		return &fs.PathError{Op: "move", Path: dst, Err: fs.ErrExist}
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return root.Rename(src, dst)
}

// linkUnsupported reports a file system (or policy) that refuses hard links.
func linkUnsupported(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP)
}
