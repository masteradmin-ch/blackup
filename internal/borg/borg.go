// Package borg runs BorgBackup 1.4 and parses its JSON output (Phase-3 spec
// §3.1; output formats: plan "Präzisierungen aus dem Spike").
package borg

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Archive is one archive of a repository; Time is its start time in UTC.
type Archive struct {
	Name string    `json:"name"`
	Time time.Time `json:"time"`
}

// Item is one entry of an archive. Type is borg's: "-" file, "d" directory,
// "l" symlink (others are possible and kept as reported).
type Item struct {
	Path   string    `json:"path"`
	Type   string    `json:"type"`
	Size   int64     `json:"size"`
	Mtime  time.Time `json:"mtime"`
	Target string    `json:"target,omitempty"`
}

// CreateResult summarizes one borg create. Files counts regular files only.
type CreateResult struct {
	Files         int
	OriginalBytes int64
	DedupBytes    int64
	Warnings      []string
}

// Retention are borg prune's keep rules; zero values are left out.
type Retention struct {
	Within                 time.Duration
	Daily, Weekly, Monthly int
}

// PruneResult lists the archives prune deleted.
type PruneResult struct{ Pruned []string }

// RepoInfo is what blackup shows about a repository.
type RepoInfo struct{ DedupBytes int64 }

// Borg is everything blackup asks of borg. *Exec runs the real program;
// borgfake.Fake is the test double.
type Borg interface {
	Probe(ctx context.Context, target string) error
	Init(ctx context.Context, repo string) error
	Create(ctx context.Context, repo, archive, dir string) (CreateResult, error)
	Prune(ctx context.Context, repo string, r Retention) (PruneResult, error)
	Compact(ctx context.Context, repo string) error
	Archives(ctx context.Context, repo string) ([]Archive, error)
	Items(ctx context.Context, repo, archive string) ([]Item, error)
	ExportTar(ctx context.Context, repo, archive string, paths []string, w io.Writer) error
	RepoInfo(ctx context.Context, repo string) (RepoInfo, error)
	BreakLock(ctx context.Context, repo string) error
	KeyExportPaper(ctx context.Context, repo string) (string, error)
}

// Excludes keep Syncthing's own files out of every archive (spike P5).
// .stignore at the pool root is written by blackup itself and regenerated
// from the ledger, so it is not part of the user's data.
var Excludes = []string{"fm:.stfolder", "fm:.stversions", "fm:.stignore", "sh:**/.syncthing.*.tmp", "sh:**/~syncthing~*.tmp"}

// IsInternal reports whether rel (a slash-separated path relative to the pool
// folder) is something Excludes keeps out of archives: the root .stfolder,
// .stversions (and anything below them), the root .stignore, and Syncthing
// temp files anywhere.
func IsInternal(rel string) bool {
	rel = strings.TrimPrefix(path.Clean(filepath.ToSlash(rel)), "./")
	first, _, _ := strings.Cut(rel, "/")
	switch first {
	case ".stfolder", ".stversions":
		return true
	case ".stignore":
		return rel == ".stignore"
	}
	base := path.Base(rel)
	for _, pat := range []string{".syncthing.*.tmp", "~syncthing~*.tmp"} {
		if ok, _ := path.Match(pat, base); ok {
			return true
		}
	}
	return false
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// ArchiveName is "<pool>-<UTC time>" with every unusual character of the
// pool name replaced by "_" (spike P3).
func ArchiveName(poolName string, t time.Time) string {
	n := unsafeName.ReplaceAllString(poolName, "_")
	if n == "" {
		n = "pool"
	}
	return n + "-" + t.UTC().Format("2006-01-02T15:04:05Z")
}

// IsCheckpoint reports a leftover of an interrupted create (spike P10).
func IsCheckpoint(name string) bool { return checkpointName.MatchString(name) }

var checkpointName = regexp.MustCompile(`\.checkpoint(\.\d+)?$`)

func (r Retention) args() []string {
	var a []string
	if r.Within > 0 {
		h := int(r.Within / time.Hour)
		if h%24 == 0 {
			a = append(a, "--keep-within", strconv.Itoa(h/24)+"d")
		} else {
			a = append(a, "--keep-within", strconv.Itoa(max(h, 1))+"H")
		}
	}
	for _, k := range []struct {
		flag string
		n    int
	}{{"--keep-daily", r.Daily}, {"--keep-weekly", r.Weekly}, {"--keep-monthly", r.Monthly}} {
		if k.n > 0 {
			a = append(a, k.flag, strconv.Itoa(k.n))
		}
	}
	return a
}

// Target is where repositories live: an absolute local directory (tests,
// manual setups) or an ssh:// URL with user, host, port and path.
type Target struct {
	Local string
	User  string
	Host  string
	Port  int
	Path  string
}

var (
	safeHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
	safeUser = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	safePath = regexp.MustCompile(`^[A-Za-z0-9._/~-]{1,255}$`)
)

// ParseTarget accepts "/abs/dir" or "ssh://user@host:port/path". Every part
// is restricted to characters that are safe on a command line, because the
// target ends up in borg's and ssh's arguments.
func ParseTarget(s string) (Target, error) {
	if filepath.IsAbs(s) {
		return Target{Local: filepath.Clean(s)}, nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "ssh" {
		return Target{}, fmt.Errorf("target must be an absolute path or ssh://user@host:port/path, got %q", s)
	}
	if _, hasPass := u.User.Password(); hasPass || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return Target{}, fmt.Errorf("target %q: password, query and fragment are not allowed", s)
	}
	port, _ := strconv.Atoi(u.Port())
	path := strings.TrimPrefix(u.Path, "/")
	switch {
	case u.User == nil || !safeUser.MatchString(u.User.Username()):
		return Target{}, fmt.Errorf("target %q: missing or invalid user", s)
	case !safeHost.MatchString(u.Hostname()):
		return Target{}, fmt.Errorf("target %q: invalid host", s)
	case port < 1 || port > 65535:
		return Target{}, fmt.Errorf("target %q: missing or invalid port", s)
	case !safePath.MatchString(path) || strings.Contains(path, ".."):
		return Target{}, fmt.Errorf("target %q: missing or invalid path", s)
	}
	return Target{User: u.User.Username(), Host: u.Hostname(), Port: port, Path: strings.TrimRight(path, "/")}, nil
}

// SSH reports whether the target is remote.
func (t Target) SSH() bool { return t.Local == "" }

// Repo is the repository of one pool below the target.
func (t Target) Repo(poolID string) string {
	if !t.SSH() {
		return filepath.Join(t.Local, poolID)
	}
	return fmt.Sprintf("ssh://%s@%s:%d/%s/%s", t.User, t.Host, t.Port, t.Path, poolID)
}

// ShellQuote quotes s for a POSIX shell and for Python's shlex, which borg
// uses to split BORG_RSH and BORG_PASSCOMMAND.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }
