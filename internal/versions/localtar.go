package versions

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// errBehindLink marks a path whose folders include a symlink: it is not
// part of the pool's own tree, and nothing is read through it.
var errBehindLink = errors.New("lies behind a symlink")

// realParents checks that every folder on the way to rel (pool-relative,
// slash-separated) is a real folder, so nothing is read through a symlink.
// lstat looks at a pool-relative path without following its last name.
func realParents(lstat func(string) (fs.FileInfo, error), rel string) error {
	dir := path.Dir(rel)
	if dir == "." || dir == "/" {
		return nil
	}
	p := ""
	for _, seg := range strings.Split(dir, "/") {
		p = path.Join(p, seg)
		fi, err := lstat(p)
		switch {
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s %w (%s)", shortPath(rel), errBehindLink, shortPath(p))
		case !fi.IsDir():
			return &fs.PathError{Op: "lstat", Path: rel, Err: fs.ErrNotExist}
		}
	}
	return nil
}

// localEntry is a file or folder of the pool to restore under name; src is
// its pool-relative path ("" is the pool root), name the path it gets in the
// restore.
type localEntry struct {
	src  string
	name string
}

// localTar packs entries of the pool into a tar. Every access goes through
// root (the pool folder), so nothing outside the pool is ever read; folders
// on the way must be real folders, symlinks are packed as symlinks and never
// followed.
type localTar struct {
	root    *os.Root
	tw      *tar.Writer
	skipped []model.SkippedEntry
}

// writeLocalTar streams the entries as tar: regular files, symlinks and
// folders with everything below them. Below a folder it leaves out
// Syncthing's own files (borg.IsInternal) and anything that is neither file,
// folder nor symlink. Entries that cannot be read are left out and returned
// (with the reason) instead of failing the restore, like borg's warnings;
// the error is a broken stream. The headers are in PAX format, the only one
// that keeps the nanoseconds of a time (Go rounds them otherwise).
func writeLocalTar(w io.Writer, root *os.Root, es []localEntry) ([]model.SkippedEntry, error) {
	t := &localTar{root: root, tw: tar.NewWriter(w), skipped: []model.SkippedEntry{}}
	for _, e := range es {
		if err := t.entry(e.src, e.name, true); err != nil {
			return t.skipped, err
		}
	}
	return t.skipped, t.tw.Close()
}

func (t *localTar) skip(name string, err error) {
	t.skipped = append(t.skipped, refusal(orRoot(name), because(err)))
}

func rootPath(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

// entry packs src as name; folders recursively. top is an entry the user
// named (its folders are checked; below it, the walk only enters real
// folders).
func (t *localTar) entry(src, name string, top bool) error {
	if top && src != "" {
		if err := realParents(t.root.Lstat, src); err != nil {
			t.skip(name, err)
			return nil
		}
	}
	fi, err := t.root.Lstat(rootPath(src))
	if err != nil {
		t.skip(name, err)
		return nil
	}
	switch {
	case fi.Mode().IsRegular():
		return t.file(src, name, fi)
	case fi.Mode()&fs.ModeSymlink != 0:
		link, err := t.root.Readlink(src)
		if err != nil {
			t.skip(name, err)
			return nil
		}
		return t.tw.WriteHeader(&tar.Header{Format: tar.FormatPAX, Typeflag: tar.TypeSymlink, Name: name, Linkname: link, ModTime: fi.ModTime(), Mode: int64(fi.Mode().Perm())})
	case !fi.IsDir():
		return nil // FIFOs, sockets, devices: like borg, never opened
	}
	if name != "" {
		if err := t.tw.WriteHeader(&tar.Header{Format: tar.FormatPAX, Typeflag: tar.TypeDir, Name: name + "/", ModTime: fi.ModTime(), Mode: int64(fi.Mode().Perm())}); err != nil {
			return err
		}
	}
	d, err := t.root.Open(rootPath(src))
	if err != nil {
		t.skip(name, err)
		return nil
	}
	des, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		t.skip(name, err)
		return nil
	}
	slices.SortFunc(des, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, de := range des {
		s, n := path.Join(src, de.Name()), path.Join(name, de.Name())
		if borg.IsInternal(s) {
			continue
		}
		if err := t.entry(s, n, false); err != nil {
			return err
		}
	}
	return nil
}

// file packs a regular file. The size comes from the opened file, which
// must still be the one fi describes (not something swapped in since).
func (t *localTar) file(src, name string, fi fs.FileInfo) error {
	f, err := t.root.Open(src)
	if err != nil {
		t.skip(name, err)
		return nil
	}
	defer f.Close()
	cur, err := f.Stat()
	if err != nil {
		t.skip(name, err)
		return nil
	}
	if !os.SameFile(fi, cur) || !cur.Mode().IsRegular() {
		t.skip(name, errors.New("changed while it was read"))
		return nil
	}
	h := &tar.Header{Format: tar.FormatPAX, Typeflag: tar.TypeReg, Name: name, Size: cur.Size(), ModTime: cur.ModTime(), Mode: int64(cur.Mode().Perm())}
	if err := t.tw.WriteHeader(h); err != nil {
		return err
	}
	// Exactly the announced size: a file that grows meanwhile must not
	// overrun its entry; one that shrinks (or fails to read) breaks the
	// stream, since the header is out.
	if _, err := io.CopyN(t.tw, f, h.Size); err != nil {
		return fmt.Errorf("reading %s: %w", name, err)
	}
	return nil
}
