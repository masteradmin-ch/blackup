package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// socketName is the daemon socket's file name in its runtime folder.
const socketName = "blackup.sock"

// Seams for tests: the current uid, the base of the per-user runtime folders
// (/run/user on systemd hosts) and the owner of a file.
var (
	currentUID  = os.Getuid
	runUserBase = "/run/user"
	ownerOf     = func(fi fs.FileInfo) int {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return int(st.Uid)
		}
		return -1
	}
)

// SetRunUserBaseForTest points the /run/user base at base for tests of other
// packages and returns a function that restores the previous value.
func SetRunUserBaseForTest(base string) (restore func()) {
	old := runUserBase
	runUserBase = base
	return func() { runUserBase = old }
}

// SetOwnerOfForTest replaces how file owners are read, for tests of other
// packages, and returns a function that restores the previous one.
func SetOwnerOfForTest(f func(fs.FileInfo) int) (restore func()) {
	old := ownerOf
	ownerOf = f
	return func() { ownerOf = old }
}

// runtimeDir is the socket rule (v0.5.1 spec §3.1): xdg when it is a
// non-empty absolute path to a folder privateOwnDir accepts, else
// runUserBase/<uid> when privateOwnDir accepts it, else the state folder.
func runtimeDir(xdg string, uid int, runUserBase, state string) string {
	if xdg != "" && filepath.IsAbs(xdg) {
		// Clean drops a trailing slash, which would make Lstat follow a symlink.
		if x := filepath.Clean(xdg); privateOwnDir(x, uid) {
			return x
		}
	}
	if d := filepath.Join(runUserBase, strconv.Itoa(uid)); privateOwnDir(d, uid) {
		return d
	}
	return state
}

// privateOwnDir reports whether dir is a real folder (Lstat, no symlink)
// owned by uid with no group or other permission bits.
func privateOwnDir(dir string, uid int) bool {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	return ownerOf(fi) == uid && fi.Mode().Perm()&0o077 == 0
}

// socketCandidates is the clients' ordered list without duplicates (spec
// §3.2): the rule's socket, the /run/user one if its folder qualifies, the
// state folder's.
func socketCandidates(socket string, uid int, runUserBase, state string) []string {
	cands := []string{socket}
	add := func(s string) {
		for _, c := range cands {
			if c == s {
				return
			}
		}
		cands = append(cands, s)
	}
	if d := filepath.Join(runUserBase, strconv.Itoa(uid)); privateOwnDir(d, uid) {
		add(filepath.Join(d, socketName))
	}
	add(filepath.Join(state, socketName))
	return cands
}

// UnsafeSocketError says why a client refuses to connect to the primary
// socket when no candidate answered (v0.5.1 spec §3.2): it exists but is not
// a socket owned by the current user.
type UnsafeSocketError struct {
	Path   string
	Reason string
}

func (e *UnsafeSocketError) Error() string { return "socket " + e.Path + " " + e.Reason }

// PickSocket returns the first candidate whose file is a socket owned by uid
// (Lstat; anything else is skipped without a connect) and where dial
// succeeds. If none answers it returns cands[0], so callers report errors
// for the primary socket as before, but only when cands[0] does not exist
// or is an own socket; otherwise an *UnsafeSocketError, so no client ever
// connects to it. "" for an empty list.
func PickSocket(cands []string, uid int, dial func(string) error) (string, error) {
	for _, c := range cands {
		fi, err := os.Lstat(c)
		if err != nil || fi.Mode().Type() != fs.ModeSocket || ownerOf(fi) != uid {
			continue
		}
		if dial(c) == nil {
			return c, nil
		}
	}
	if len(cands) == 0 {
		return "", nil
	}
	if err := checkPrimary(cands[0], uid); err != nil {
		return "", err
	}
	return cands[0], nil
}

// checkPrimary accepts a missing file (ENOENT) or a socket owned by uid.
func checkPrimary(c string, uid int) error {
	fi, err := os.Lstat(c)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return &UnsafeSocketError{Path: c, Reason: "cannot be checked: " + errors.Unwrap(err).Error()}
	case fi.Mode().Type() != fs.ModeSocket:
		return &UnsafeSocketError{Path: c, Reason: "is not a socket"}
	case ownerOf(fi) != uid:
		return &UnsafeSocketError{Path: c, Reason: "belongs to another user"}
	}
	return nil
}
