package versions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/realdir"
)

// StashAs moves src into .stversions under the name VersionName(as, ...), for
// the first free second from now on, and returns the path it went to. src
// and as are paths below root; as is the file the version is "of" (resolving
// a conflict passes the copy's own name for keep current and the current
// file's name for take copy). Missing folders are created. Nothing is ever
// overwritten, and on an error nothing is moved and no folder made here
// remains.
//
// The move is one renameat2(RENAME_NOREPLACE) per tried name (spec v0.5.1
// §4), so src never has two names and no Remove can hit a file Syncthing
// put at src meanwhile. Where the kernel or file system lacks it, StashAs
// falls back to a hard link plus Remove(src) (or Lstat plus Rename without
// hard links), with the residual races of conflict spec §10.
func StashAs(root *os.Root, src, as string, now time.Time) (string, error) {
	dir := path.Join(".stversions", path.Dir(as))
	made := missingDirs(root, dir)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		realdir.Remove(root, made)
		return "", err
	}
	kept, err := stashMove(root, src, as, now)
	if errors.Is(err, fsmove.ErrUnsupported) {
		kept, err = stashLink(root, src, as, now)
	}
	if err != nil {
		realdir.Remove(root, made)
		return "", err
	}
	return kept, nil
}

// stashMove moves src to the first free version name with renameat2; a
// taken name moves the stamp on by a second.
func stashMove(root *os.Root, src, as string, now time.Time) (string, error) {
	for i := range maxVersionSeconds {
		kept := path.Join(".stversions", VersionName(as, now.Add(time.Duration(i)*time.Second)))
		err := noReplace(root, src, kept)
		switch {
		case err == nil:
			return kept, nil
		case errors.Is(err, fs.ErrExist):
			continue
		default:
			return "", err
		}
	}
	return "", fmt.Errorf("no free name in .stversions within %d seconds", maxVersionSeconds)
}

// stashLink is the fallback without renameat2: a second name via
// versionSlot, then src is removed (unless versionSlot already moved it).
func stashLink(root *os.Root, src, as string, now time.Time) (string, error) {
	kept, moved, err := versionSlot(root, src, as, now)
	if err != nil {
		return "", err
	}
	if !moved {
		if err := root.Remove(src); err != nil {
			_ = root.Remove(kept)
			return "", err
		}
	}
	return kept, nil
}
