package update

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// placed is one file of the installation.
type placed struct {
	dest string
	mode fs.FileMode
	src  string // a downloaded file, or
	data []byte // the content

	previous string // the file as it was before the update, "" if there was none
	link     string // where dest pointed to, if it was a symlink
	swapped  bool
}

func (p *placed) next() string { return p.dest + ".new" }

// Swap replaces the files of an installation. Nothing the user runs changes
// before Commit.
type Swap struct {
	t     Target
	files []*placed
	mark  mark
	// beforeRename is a test hook.
	beforeRename func(i int) error
}

// Prepare writes all new files next to the old ones and keeps the old ones in
// <state>/update/previous. dir has the verified release files.
func Prepare(t Target, dir string, getenv func(string) string) (_ *Swap, err error) {
	s := &Swap{t: t}
	icon := filepath.Join(t.DataDir, "icons", "hicolor", "128x128", "apps", "blackup-gui.png")
	if t.GUI {
		exec := filepath.Join(t.BinDir, guiName)
		if noFuse(getenv) {
			exec = "env APPIMAGE_EXTRACT_AND_RUN=1 " + exec
		}
		entry, err := render(filepath.Join(dir, fileDesktop), "@EXEC@", exec, "@ICON@", icon)
		if err != nil {
			return nil, err
		}
		s.files = append(s.files,
			&placed{dest: icon, mode: 0o644, src: filepath.Join(dir, fileIcon)},
			&placed{dest: filepath.Join(t.DataDir, "applications", "blackup-gui.desktop"), mode: 0o644, data: entry},
			&placed{dest: filepath.Join(t.BinDir, guiName), mode: 0o755, src: filepath.Join(dir, fileGUI)})
	}
	if t.Unit && !masked(filepath.Join(t.UnitDir, unitName)) {
		unit, err := render(filepath.Join(dir, fileUnit), "@BINDIR@", t.BinDir)
		if err != nil {
			return nil, err
		}
		s.files = append(s.files, &placed{dest: filepath.Join(t.UnitDir, unitName), mode: 0o644, data: unit})
	}
	// The program itself comes last: if the machine stops in between, it is
	// still the old one, and the next `blackup update` does everything again.
	s.files = append(s.files, &placed{dest: t.Bin(), mode: 0o755, src: filepath.Join(dir, fileBin)})

	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	prev := s.previousDir()
	if err := os.RemoveAll(prev); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(prev, 0o700); err != nil {
		return nil, err
	}
	for i, p := range s.files {
		if err := p.keepPrevious(filepath.Join(prev, strconv.Itoa(i)+"-"+filepath.Base(p.dest))); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(p.dest), 0o755); err != nil {
			return nil, err
		}
		if err := p.write(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// masked: systemd marks a unit that must never run with a link to /dev/null.
func masked(unit string) bool {
	to, err := os.Readlink(unit)
	return err == nil && to == os.DevNull
}

func (s *Swap) previousDir() string { return filepath.Join(s.t.updateDir(), "previous") }

// render fills in a template of the release as install.sh does.
func render(path string, pairs ...string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(pairs); i += 2 {
		b = bytes.ReplaceAll(b, []byte(pairs[i]), []byte(pairs[i+1]))
	}
	return b, nil
}

// noFuse: without FUSE (e.g. in containers) an AppImage must unpack itself.
func noFuse(getenv func(string) string) bool {
	if v := getenv("BLACKUP_INSTALL_NO_FUSE"); v != "" {
		return v == "1"
	}
	_, err := os.Stat("/dev/fuse")
	return err != nil
}

func (p *placed) keepPrevious(to string) error {
	fi, err := os.Lstat(p.dest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		p.link, err = os.Readlink(p.dest)
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", p.dest)
	}
	// A second name for the same file needs no space, neither now nor when it
	// is brought back. Another file system: a copy.
	if os.Link(p.dest, to) != nil {
		if err := copyFile(p.dest, to, fi.Mode().Perm()); err != nil {
			return err
		}
	}
	p.previous = to
	return nil
}

func (p *placed) write() error {
	if p.src != "" {
		return copyFile(p.src, p.next(), p.mode)
	}
	return writeFile(bytes.NewReader(p.data), p.next(), p.mode)
}

func copyFile(from, to string, mode fs.FileMode) error {
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	return writeFile(r, to, mode)
}

// writeFile makes a new file that has reached the disk.
func writeFile(r io.Reader, to string, mode fs.FileMode) error {
	if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err // a leftover of an update that was cut off
	}
	w, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer w.Close()
	if _, err := io.Copy(w, r); err != nil {
		return err
	}
	if err := w.Chmod(mode); err != nil {
		return err
	}
	if err := w.Sync(); err != nil {
		return err
	}
	return w.Close()
}

// Commit puts the new files in place, each with one rename. On an error the
// caller must Rollback.
func (s *Swap) Commit() error {
	for i, p := range s.files {
		if s.beforeRename != nil {
			if err := s.beforeRename(i); err != nil {
				return err
			}
		}
		if err := os.Rename(p.next(), p.dest); err != nil {
			return err
		}
		p.swapped = true
		if err := fsutil.SyncDir(filepath.Dir(p.dest)); err != nil {
			return err
		}
	}
	return nil
}

// Rollback brings every replaced file back, the program first, and removes
// those that did not exist before. It goes on after an error; the copies then
// stay in <state>/update/previous. It may be called again.
func (s *Swap) Rollback() error {
	var errs []error
	for i := len(s.files) - 1; i >= 0; i-- {
		p := s.files[i]
		if !p.swapped {
			continue
		}
		if err := p.restore(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.dest, err))
			continue
		}
		p.swapped = false
	}
	return errors.Join(errs...)
}

func (p *placed) restore() error {
	if p.link != "" {
		if err := os.Remove(p.next()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Symlink(p.link, p.next()); err != nil {
			return err
		}
		if err := os.Rename(p.next(), p.dest); err != nil {
			return err
		}
		return fsutil.SyncDir(filepath.Dir(p.dest))
	}
	if p.previous == "" {
		if err := os.Remove(p.dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return fsutil.SyncDir(filepath.Dir(p.dest))
	}
	fi, err := os.Stat(p.previous)
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(p.dest); err == nil {
			return nil // brought back by a rollback that was cut off
		}
	}
	if err != nil {
		return err
	}
	if os.Rename(p.previous, p.dest) == nil {
		return fsutil.SyncDir(filepath.Dir(p.dest))
	}
	if err := copyFile(p.previous, p.next(), fi.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Rename(p.next(), p.dest); err != nil {
		return err
	}
	return fsutil.SyncDir(filepath.Dir(p.dest))
}

// Close removes what the update left lying around. Call it when the new
// version is accepted or after a complete Rollback.
func (s *Swap) Close() {
	os.Remove(s.markPath())
	for _, p := range s.files {
		os.Remove(p.next())
	}
	os.RemoveAll(s.previousDir())
}
