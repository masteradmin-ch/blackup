// Package pathguard validates folders before they become pool folders:
// no pool inside another pool, no two pools on one path, no system folders.
package pathguard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var (
	ErrForbidden   = errors.New("path is not allowed as a pool folder")
	ErrNotDir      = errors.New("path exists but is not a directory")
	ErrNotWritable = errors.New("path is not writable")
)

type ConflictKind string

const (
	Same     ConflictKind = "same"
	Inside   ConflictKind = "inside"
	Contains ConflictKind = "contains"
)

// ConflictError reports a collision with an existing pool.
type ConflictError struct {
	Kind     ConflictKind
	PoolName string
	PoolPath string
}

func (e *ConflictError) Error() string {
	switch e.Kind {
	case Same:
		return fmt.Sprintf("path is already used by pool %q (%s)", e.PoolName, e.PoolPath)
	case Inside:
		return fmt.Sprintf("path is inside pool %q (%s)", e.PoolName, e.PoolPath)
	default:
		return fmt.Sprintf("path contains pool %q (%s)", e.PoolName, e.PoolPath)
	}
}

// Existing describes a pool folder already present on this machine.
type Existing struct {
	PoolName string
	Path     string
}

// Rules holds the machine specific inputs for Check. Both paths must be normalized.
type Rules struct {
	Home     string
	StateDir string
}

// exactForbidden may not be a pool folder themselves; subfolders are fine.
var exactForbidden = []string{"/", "/home", "/tmp", "/var", "/opt", "/root", "/srv", "/run", "/mnt", "/media"}

// treeForbidden may not contain pool folders at all.
var treeForbidden = []string{"/proc", "/sys", "/dev", "/boot", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64"}

// Normalize expands "~", makes p absolute and clean, and resolves symlinks in
// the longest existing prefix, so that two spellings of one folder compare equal.
func Normalize(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", errors.New("empty path")
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, p[1:])
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	existing, rest := filepath.Clean(abs), []string(nil)
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		rest = append([]string{filepath.Base(existing)}, rest...)
		existing = parent
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{resolved}, rest...)...), nil
}

// Within reports whether child lies strictly below parent (component-wise).
func Within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Check validates a normalized candidate path against the rules and the existing pools.
func (r Rules) Check(candidate string, existing []Existing) error {
	if err := r.checkForbidden(candidate); err != nil {
		return err
	}
	for _, e := range existing {
		switch {
		case candidate == e.Path:
			return &ConflictError{Kind: Same, PoolName: e.PoolName, PoolPath: e.Path}
		case Within(e.Path, candidate):
			return &ConflictError{Kind: Inside, PoolName: e.PoolName, PoolPath: e.Path}
		case Within(candidate, e.Path):
			return &ConflictError{Kind: Contains, PoolName: e.PoolName, PoolPath: e.Path}
		}
	}
	return checkWritableDir(candidate)
}

func (r Rules) checkForbidden(p string) error {
	for _, f := range exactForbidden {
		if p == f {
			return fmt.Errorf("%w: %s", ErrForbidden, p)
		}
	}
	for _, f := range treeForbidden {
		if p == f || Within(f, p) {
			return fmt.Errorf("%w: %s is a system folder", ErrForbidden, p)
		}
	}
	if r.Home != "" && (p == r.Home || Within(p, r.Home)) {
		return fmt.Errorf("%w: the home folder itself (or a parent of it) cannot be a pool", ErrForbidden)
	}
	if r.StateDir != "" && (p == r.StateDir || Within(r.StateDir, p) || Within(p, r.StateDir)) {
		return fmt.Errorf("%w: overlaps blackup's own state folder %s", ErrForbidden, r.StateDir)
	}
	return nil
}

// checkWritableDir accepts an existing writable directory or a missing path
// whose nearest existing parent is a writable directory.
func checkWritableDir(p string) error {
	target := p
	for {
		fi, err := os.Stat(target)
		if err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("%w: %s", ErrNotDir, target)
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(target)
		if parent == target {
			return fmt.Errorf("%w: %s", ErrNotWritable, p)
		}
		target = parent
	}
	const wOK = 0x2
	if err := syscall.Access(target, wOK); err != nil {
		return fmt.Errorf("%w: %s", ErrNotWritable, target)
	}
	return nil
}
