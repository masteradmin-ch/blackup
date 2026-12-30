package versions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// folderThere is an error if the folder of a pool is not there: its disk is not
// mounted, or it was moved. A mount point stays behind as an empty folder, so
// the marker that Syncthing puts into each folder has to be there too. Without
// this check all files would look deleted, and a restore would write them to
// the disk below the mount point.
func folderThere(p model.BackupPool) error {
	fi, err := os.Stat(p.Path)
	if err == nil && !fi.IsDir() {
		err = fs.ErrNotExist
	}
	if err == nil && !p.MarkerPending {
		_, err = os.Stat(filepath.Join(p.Path, ".stfolder"))
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrPermission) {
		return err
	}
	return model.ErrorWithCode(model.KindConflict, model.CodePoolFolderMissing, "the pool folder %s is not there (disk not connected?)", p.Path)
}

// needsFolder reports whether a restore writes into the pool folder or takes
// something from it.
func needsFolder(req model.RestoreRequest) bool {
	return req.InPlace || req.Beside || req.Version == model.SourceCurrent || strings.HasPrefix(req.Version, model.SourceLocal+":")
}
