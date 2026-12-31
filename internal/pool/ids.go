// Package pool implements pools: use cases, the join guard and the
// reconciler that maps pool state onto the Syncthing configuration.
package pool

import (
	"path/filepath"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/invite"
)

// DefaultIgnores is the ignore list of a new pool, as stored: throwaway names
// only, see ignorelist.go.
var DefaultIgnores = []string{
	"(?d)node_modules", "(?d).venv", "(?d)venv", "(?d)__pycache__", "(?d).next",
	"(?d).cache", "(?d).pytest_cache", "(?d).mypy_cache", "(?d).ruff_cache", "(?d).gradle",
	"(?d).DS_Store", "(?d)Thumbs.db", "(?d)*.swp",
}

func DataFolderID(id string) string { return "bk-" + id }
func CtlFolderID(id string) string  { return "bk-" + id + "-ctl" }
func JoinFolderID(id string) string { return "bk-" + id + "-join" }

// ParseJoinFolderID extracts the pool ID from "bk-<id>-join".
func ParseJoinFolderID(folderID string) (string, bool) {
	rest, ok := strings.CutPrefix(folderID, "bk-")
	if !ok {
		return "", false
	}
	id, ok := strings.CutSuffix(rest, "-join")
	return id, ok && id != "" && !strings.Contains(id, "-")
}

// poolIDOf returns the pool ID of a blackup folder ID ("bk-<id>" with an
// optional "-<kind>" suffix), or "" for other folders.
func poolIDOf(folderID string) string {
	rest, ok := strings.CutPrefix(folderID, "bk-")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, "-")
	return id
}

func CtlDir(poolsDir, id string) string     { return filepath.Join(poolsDir, id) }
func JoinDir(poolsDir, id string) string    { return filepath.Join(poolsDir, id+"-join") }
func RemovedDir(poolsDir, id string) string { return filepath.Join(poolsDir, id+"-removed") }

// RemovedFolderID is offered (empty, no data) to removed devices so that they
// learn about their removal even though they no longer get the control folder.
func RemovedFolderID(id string) string { return "bk-" + id + "-removed" }

// validPoolID reports whether id has the pool ID format, so it is safe to
// use as a path element.
func validPoolID(id string) bool { return invite.ValidPoolID(id) }
