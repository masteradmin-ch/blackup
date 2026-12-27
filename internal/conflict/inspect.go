package conflict

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"syscall"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

// TextLimit is the size up to which a side is diffed as text.
const TextLimit = 1 << 20

// maxDiffLines is the most lines a side may have to be diffed. It bounds the
// memory of one diff request (the edit script and the answer grow with the
// line count; a 1 MiB side of one-character lines would give a million).
const maxDiffLines = 50_000

// List describes the given conflict copies (relative, slash-separated paths
// below root). It only calls Lstat, never opens a file, so it is cheap even
// for huge copies. Entries that are not conflict names, or whose copy is gone
// or unreadable by the time of the Lstat, are left out.
func List(root *os.Root, copies []string, members map[string]string) []model.ConflictItem {
	items := make([]model.ConflictItem, 0, len(copies))
	for _, c := range copies {
		if it, err := inspect(root, c, members); err == nil {
			items = append(items, it)
		}
	}
	return items
}

// inspect stats both sides of one copy. A missing copy is a KindNotFound
// error; a path that is not clean and relative, not a conflict copy, or a
// copy of one of Syncthing's own files is a KindUsage error (the same checks
// as resolve's).
func inspect(root *os.Root, copy string, members map[string]string) (model.ConflictItem, error) {
	clean, err := versions.CleanRel(copy)
	if err != nil {
		return model.ConflictItem{}, model.Errorf(model.KindUsage, "%s: %v", copy, err)
	}
	copy = clean
	current, shortID, ok := Parse(copy)
	if !ok {
		return model.ConflictItem{}, model.Errorf(model.KindUsage, "%s is not a conflict copy", copy)
	}
	if Internal(copy, current) {
		return model.ConflictItem{}, model.Errorf(model.KindUsage, "%s belongs to Syncthing's own files", copy)
	}
	it := model.ConflictItem{Path: copy, CurrentPath: current, Origin: OriginName(shortID, members)}
	info, err := root.Lstat(copy)
	if errors.Is(err, fs.ErrNotExist) {
		return it, model.Errorf(model.KindNotFound, "conflict copy %s not found", copy)
	}
	if err != nil {
		return it, err
	}
	it.Copy, it.Regular = side(info), info.Mode().IsRegular()
	if info, err := root.Lstat(current); err == nil {
		it.Current = side(info)
	}
	return it, nil
}

func side(info fs.FileInfo) model.ConflictSide {
	return model.ConflictSide{Exists: true, Size: info.Size(), MTime: info.ModTime()}
}

// Show returns the unified diff (3 lines of context) from the current file to
// the copy. A missing current file counts as empty. Text is false, and Lines
// empty, when a side is not a regular file, contains a NUL byte or is not
// valid UTF-8, or is too large (bigger than TextLimit or more than
// maxDiffLines lines; TooLarge is then set). At most TextLimit+1 bytes are
// read per side.
func Show(root *os.Root, copy string, members map[string]string) (model.ConflictDiffView, error) {
	it, err := inspect(root, copy, members)
	if err != nil {
		return model.ConflictDiffView{}, err
	}
	view := model.ConflictDiffView{Item: it, Lines: []model.DiffLine{}}
	if !it.Regular {
		return view, nil
	}
	cur, curOK, curBig, err := readSide(root, it.CurrentPath, it.Current.Exists)
	if err != nil || !curOK {
		view.TooLarge = curBig
		return view, err
	}
	cpy, cpyOK, cpyBig, err := readSide(root, it.Path, true)
	if err != nil || !cpyOK {
		view.TooLarge = cpyBig
		return view, err
	}
	view.Text = true
	view.Lines = Diff(cur, cpy, 3)
	return view, nil
}

// readSide reads one side if it exists and is a regular file; a side that does
// not exist is empty text. ok is false if the side cannot be shown as text,
// tooLarge tells that it is too big for a diff. The file is opened without
// blocking (a FIFO swapped in after the listing) and checked on the open file;
// os.Root follows a final symlink even with O_NOFOLLOW, so the open file must
// also be the very file at rel (os.SameFile with an Lstat after the open), so
// what is read is what was checked.
func readSide(root *os.Root, rel string, exists bool) (data []byte, ok, tooLarge bool, err error) {
	if !exists {
		return nil, true, false, nil
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
		return nil, false, false, nil // gone, or a symlink now: no text
	}
	if err != nil {
		return nil, false, false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, false, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, false, nil
	}
	if li, err := root.Lstat(rel); err != nil || !os.SameFile(info, li) {
		return nil, false, false, nil // a symlink, or replaced meanwhile
	}
	if info.Size() > TextLimit {
		return nil, false, true, nil
	}
	data, tooBig, err := readText(f)
	if err != nil || tooBig {
		return nil, false, tooBig, err
	}
	if bytes.Count(data, []byte{'\n'}) > maxDiffLines {
		return nil, false, true, nil
	}
	return data, isText(data), false, nil
}

// readText reads at most TextLimit+1 bytes; tooBig reports that the source is
// longer than TextLimit.
func readText(r io.Reader) (data []byte, tooBig bool, err error) {
	data, err = io.ReadAll(io.LimitReader(r, TextLimit+1))
	return data, len(data) > TextLimit, err
}

func isText(b []byte) bool {
	return utf8.Valid(b) && !bytes.Contains(b, []byte{0})
}
