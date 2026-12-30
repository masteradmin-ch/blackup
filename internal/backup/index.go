package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// ErrNotIndexed is returned by Items when the archive has no index file.
var ErrNotIndexed = errors.New("archive is not in the index")

// ErrCorrupt is wrapped by Items when an index file exists but is damaged
// (truncated, bad checksum, missing trailer). Reindex treats such an archive
// as missing: Cleanup removes the file and Write replaces it.
var ErrCorrupt = errors.New("index file is corrupt")

const (
	indexSuffix = ".jsonl.gz"
	// trailerPrefix starts the last line of every index file. The line sits
	// after the gzip member, so Archives can validate a file by reading its
	// last bytes instead of decompressing it.
	trailerPrefix = "#blackup-index-end "
	// maxTrailer bounds the tail Archives reads to find the trailer.
	maxTrailer = 128
	// staleTemp is the age after which a leftover ".tmp-" file of an
	// interrupted write is removed.
	staleTemp = time.Hour
)

// Index keeps every archive's file list locally (spec §7a.3), so listing
// versions never has to ask the Storage Box. Layout:
// <Dir>/<pool-id>/<sha256(archive)[:16]>.jsonl.gz (0600). The file is one gzip
// member (first line the head {"archive","time"}, then one borg.Item per
// line) followed by a plain trailer line
// "#blackup-index-end items=<n> gz=<bytes of the gzip member>". A file
// without a matching trailer was cut off and does not count as indexed.
type Index struct {
	Dir string
	// Logf, if set, receives a line for every file that is skipped or removed
	// because it is unreadable. Optional.
	Logf func(format string, args ...any)
}

func (x *Index) logf(format string, args ...any) {
	if x.Logf != nil {
		x.Logf(format, args...)
	}
}

// indexHead is the first line of an index file.
type indexHead struct {
	Archive string    `json:"archive"`
	Time    time.Time `json:"time"`
}

func (x *Index) poolDir(id string) (string, error) {
	if !ValidPoolID(id) {
		return "", fmt.Errorf("invalid pool id %q", id)
	}
	return filepath.Join(x.Dir, id), nil
}

// validArchiveName rejects names that are empty, "." / "..", or contain a path
// separator or NUL. The file name is a hash anyway; this keeps garbage out of
// the index.
func validArchiveName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00") {
		return fmt.Errorf("invalid archive name %q", n)
	}
	return nil
}

// fileName maps an archive name to its index file; the hash keeps any name
// from forming a path.
func fileName(archive string) string {
	h := sha256.Sum256([]byte(archive))
	return hex.EncodeToString(h[:8]) + indexSuffix
}

func trailerLine(items, gzBytes int) string {
	return fmt.Sprintf("\n%sitems=%d gz=%d\n", trailerPrefix, items, gzBytes)
}

// parseTrailer extracts the item count and gzip length from the tail of a file.
func parseTrailer(tail []byte) (items, gzBytes int, err error) {
	s := string(tail)
	i := strings.LastIndex(s, "\n"+trailerPrefix)
	if i < 0 || !strings.HasSuffix(s, "\n") {
		return 0, 0, errors.New("no trailer")
	}
	line := strings.TrimSuffix(s[i+1:], "\n")
	var a, b string
	if _, err := fmt.Sscanf(strings.TrimPrefix(line, trailerPrefix), "items=%s gz=%s", &a, &b); err != nil {
		return 0, 0, fmt.Errorf("bad trailer: %w", err)
	}
	if items, err = strconv.Atoi(a); err != nil {
		return 0, 0, fmt.Errorf("bad trailer: %w", err)
	}
	if gzBytes, err = strconv.Atoi(b); err != nil {
		return 0, 0, fmt.Errorf("bad trailer: %w", err)
	}
	return items, gzBytes, nil
}

func encodeIndex(a borg.Archive, items []borg.Item) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	enc := json.NewEncoder(zw)
	if err := enc.Encode(indexHead{Archive: a.Name, Time: a.Time}); err != nil {
		return nil, err
	}
	for _, it := range items {
		if err := enc.Encode(it); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	gzLen := buf.Len()
	buf.WriteString(trailerLine(len(items), gzLen))
	return buf.Bytes(), nil
}

// Write stores the item list of one archive, replacing an earlier file for the
// same name. Checkpoint archives (leftovers of an interrupted create) are not
// indexed; Write does nothing for them. Stale temp files of interrupted writes
// in the pool folder are removed on the way.
func (x *Index) Write(poolID string, a borg.Archive, items []borg.Item) error {
	dir, err := x.poolDir(poolID)
	if err != nil {
		return err
	}
	if err := validArchiveName(a.Name); err != nil {
		return err
	}
	if borg.IsCheckpoint(a.Name) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := encodeIndex(a, items)
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(dir, fileName(a.Name)), data, 0o600); err != nil {
		return err
	}
	removeStaleTemps(dir, "index", x.logf)
	return nil
}

// removeStaleTemps deletes ".<name>.tmp-*" files older than staleTemp; what
// says in the log whose they are.
func removeStaleTemps(dir, what string, logf func(format string, args ...any)) int {
	es, err := os.ReadDir(dir)
	if err != nil {
		logf("%s: cannot scan %s for stale temp files: %v", what, dir, err)
		return 0
	}
	n := 0
	for _, e := range es {
		if !strings.HasPrefix(e.Name(), ".") || !strings.Contains(e.Name(), ".tmp-") {
			continue
		}
		if fi, err := e.Info(); err != nil || time.Since(fi.ModTime()) < staleTemp {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				logf("%s: cannot remove stale temp file %s: %v", what, e.Name(), err)
			}
			continue
		}
		logf("%s: removed stale temp file %s", what, e.Name())
		n++
	}
	return n
}

// Remove deletes the index files of the named archives; unknown names are
// ignored.
func (x *Index) Remove(poolID string, names ...string) error {
	dir, err := x.poolDir(poolID)
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := validArchiveName(n); err != nil {
			return err
		}
	}
	for _, n := range names {
		if err := os.Remove(filepath.Join(dir, fileName(n))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Drop deletes the whole index of a pool.
func (x *Index) Drop(poolID string) error {
	dir, err := x.poolDir(poolID)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// readHead validates the trailer of an index file (cheap: reads its last bytes)
// and decodes the head line from the start of the gzip stream (cheap: stops
// after one line). Damage inside the items shows only in readAll.
func readHead(p string) (borg.Archive, error) {
	f, err := os.Open(p)
	if err != nil {
		return borg.Archive{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return borg.Archive{}, err
	}
	tailLen := min(fi.Size(), maxTrailer)
	tail := make([]byte, tailLen)
	if _, err := f.ReadAt(tail, fi.Size()-tailLen); err != nil {
		return borg.Archive{}, err
	}
	items, gzBytes, err := parseTrailer(tail)
	if err != nil {
		return borg.Archive{}, err
	}
	if gzBytes <= 0 || int64(gzBytes) > fi.Size() {
		return borg.Archive{}, errors.New("bad trailer length")
	}
	// Same check as readAll: the trailer must be exactly the rest of the file.
	want := trailerLine(items, gzBytes)
	if fi.Size()-int64(gzBytes) != int64(len(want)) || !strings.HasSuffix(string(tail), want) {
		return borg.Archive{}, errors.New("trailer does not match the file")
	}
	zr, err := gzip.NewReader(io.LimitReader(f, int64(gzBytes)))
	if err != nil {
		return borg.Archive{}, err
	}
	defer zr.Close()
	line, err := bufio.NewReaderSize(zr, 4096).ReadBytes('\n')
	if err != nil {
		return borg.Archive{}, fmt.Errorf("index head: %w", err)
	}
	return decodeHead(line)
}

func decodeHead(line []byte) (borg.Archive, error) {
	var head indexHead
	if err := json.Unmarshal(line, &head); err != nil || head.Archive == "" {
		return borg.Archive{}, errors.New("bad index head")
	}
	return borg.Archive{Name: head.Archive, Time: head.Time}, nil
}

// readAll decodes a whole index file and verifies trailer, checksum and item
// count.
func readAll(p string) (borg.Archive, []borg.Item, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return borg.Archive{}, nil, err
	}
	tail := b[max(0, len(b)-maxTrailer):]
	wantItems, wantGz, err := parseTrailer(tail)
	if err != nil {
		return borg.Archive{}, nil, err
	}
	if wantGz <= 0 || wantGz > len(b) || string(b[wantGz:]) != trailerLine(wantItems, wantGz) {
		return borg.Archive{}, nil, errors.New("trailer does not match the file")
	}
	zr, err := gzip.NewReader(bytes.NewReader(b[:wantGz]))
	if err != nil {
		return borg.Archive{}, nil, err
	}
	defer zr.Close()
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return borg.Archive{}, nil, err
		}
		return borg.Archive{}, nil, errors.New("empty index file")
	}
	a, err := decodeHead(sc.Bytes())
	if err != nil {
		return borg.Archive{}, nil, err
	}
	out := []borg.Item{}
	for sc.Scan() {
		var it borg.Item
		if err := json.Unmarshal(sc.Bytes(), &it); err != nil {
			return borg.Archive{}, nil, fmt.Errorf("bad item: %w", err)
		}
		out = append(out, it)
	}
	if err := sc.Err(); err != nil {
		return borg.Archive{}, nil, err
	}
	if len(out) != wantItems {
		return borg.Archive{}, nil, fmt.Errorf("%d items, trailer says %d", len(out), wantItems)
	}
	return a, out, nil
}

// Archives lists the indexed archives, newest first (equal times by name).
// Files whose head or trailer is unreadable are skipped and logged; Cleanup
// removes them, and a reindex then writes them again.
func (x *Index) Archives(poolID string) ([]borg.Archive, error) {
	dir, err := x.poolDir(poolID)
	if err != nil {
		return nil, err
	}
	es, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []borg.Archive{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []borg.Archive{}
	for _, e := range es {
		if !strings.HasSuffix(e.Name(), indexSuffix) || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		a, err := readHead(filepath.Join(dir, e.Name()))
		if err != nil {
			x.logf("index: skipping %s/%s: %v", poolID, e.Name(), err)
			continue
		}
		if !borg.IsCheckpoint(a.Name) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b borg.Archive) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// Items returns the file list of one archive. It returns ErrNotIndexed when
// there is no file (or the archive is a checkpoint) and an error wrapping
// ErrCorrupt when the file is damaged.
func (x *Index) Items(poolID, archive string) ([]borg.Item, error) {
	dir, err := x.poolDir(poolID)
	if err != nil {
		return nil, err
	}
	if err := validArchiveName(archive); err != nil {
		return nil, err
	}
	if borg.IsCheckpoint(archive) {
		return nil, ErrNotIndexed
	}
	a, items, err := readAll(filepath.Join(dir, fileName(archive)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotIndexed
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, archive, err)
	}
	if a.Name != archive {
		return nil, ErrNotIndexed
	}
	return items, nil
}

// Cleanup deletes what Archives would skip: files that fail a full read
// (truncated, bad checksum, bad trailer, foreign), checkpoint entries, and
// leftover temp files of interrupted writes. It returns the number of removed
// files. Reindex calls it before comparing Archives with the repository, so
// damaged archives count as missing and get indexed again.
func (x *Index) Cleanup(poolID string) (int, error) {
	dir, err := x.poolDir(poolID)
	if err != nil {
		return 0, err
	}
	es, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := removeStaleTemps(dir, "index", x.logf)
	for _, e := range es {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		p := filepath.Join(dir, name)
		bad := !strings.HasSuffix(name, indexSuffix)
		var why error
		if !bad {
			a, _, err := readAll(p)
			switch {
			case err != nil:
				bad, why = true, err
			case borg.IsCheckpoint(a.Name), name != fileName(a.Name):
				bad, why = true, errors.New("not an index of a regular archive")
			}
		}
		if !bad {
			continue
		}
		if e.IsDir() {
			x.logf("index: skipping subdirectory %s/%s", poolID, name)
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return n, err
		}
		x.logf("index: removed %s/%s: %v", poolID, name, why)
		n++
	}
	return n, nil
}
