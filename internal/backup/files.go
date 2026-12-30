// Package backup backs pool folders up with borg (Phase-3 spec §3–§5): the
// settings, the scheduler, the runner, the archive index and the manager
// that the daemon runs.
package backup

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/masteradmin-ch/blackup/internal/invite"
)

// Files are the backup state below <state>/backup.
type Files struct{ Dir string }

func (f Files) Config() string       { return filepath.Join(f.Dir, "backup.json") }
func (f Files) Passphrase() string   { return filepath.Join(f.Dir, "passphrase") }
func (f Files) StatusDir() string    { return filepath.Join(f.Dir, "status") }
func (f Files) RunsDir() string      { return filepath.Join(f.Dir, "runs") }
func (f Files) IndexDir() string     { return filepath.Join(f.Dir, "index") }
func (f Files) CatalogueDir() string { return filepath.Join(f.Dir, "catalogue") }
func (f Files) BorgBase() string     { return filepath.Join(f.Dir, "borg") }

// RemoteSettings is remote-settings.json, the members' switch (Phase-4 spec §4.3).
func (f Files) RemoteSettings() string { return filepath.Join(f.Dir, "remote-settings.json") }

// Ensure creates all directories with mode 0700 (also tightening existing ones).
func (f Files) Ensure() error {
	for _, d := range []string{f.Dir, f.StatusDir(), f.RunsDir(), f.IndexDir(), f.CatalogueDir(), f.BorgBase()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

var ErrPassphraseExists = errors.New("a backup passphrase already exists")

// GeneratePassphrase returns 32 random bytes, base64url without padding (43 characters).
func GeneratePassphrase() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// syncFile is replaced in tests to simulate a failing disk.
var syncFile = func(f *os.File) error { return f.Sync() }

// WritePassphrase creates path with mode 0600; it never overwrites. A failed
// write leaves no file behind, so that a retry is not blocked by an empty or
// truncated passphrase file.
func WritePassphrase(path, p string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return ErrPassphraseExists
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(p + "\n")
	if err == nil {
		err = syncFile(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// ValidPoolID guards file names derived from pool IDs. It is the single
// pool-ID rule of the project (see invite.ValidPoolID: exactly the form
// invite.NewPoolID produces).
func ValidPoolID(id string) bool { return invite.ValidPoolID(id) }

// poolFile returns dir/<id><ext> for a valid pool ID; it is the single place
// where the status store and the run log derive a path from an ID.
func poolFile(dir, id, ext string) (string, error) {
	if !ValidPoolID(id) {
		return "", fmt.Errorf("invalid pool id %q", id)
	}
	return filepath.Join(dir, id+ext), nil
}
