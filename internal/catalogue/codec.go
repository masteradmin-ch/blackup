package catalogue

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// The encoded form is one gzip member. Unpacked it is
//
//	"blackup-catalogue <format number>\n", body, SHA-256 of both
//
// and the body, with numbers as varints and strings after their length:
//
//	flags (1: incomplete), highest Seq ever given
//	number of states; each: Seq, unknown (0 or 1), archive, time
//	number of paths; each: path, number of versions; each version:
//	  type; unless a folder: size, time, target
//	  number of ranges; each: first state, number of further states
//
// A time is seconds since 1970 (signed) and nanoseconds. Ranges count the known
// states from 0, so apart from the Seq numbers the body depends on the content
// only; without them it is what Revision hashes.
const (
	magic  = "blackup-catalogue "
	format = 1

	// Limits for what is decoded. Memory is bounded by them, not by what the
	// sender claims: a range takes 2 bytes there and over 100 here.
	maxUnpacked = 256 << 20
	maxStates   = 1 << 20
	maxRanges   = 2_000_000
)

var head = magic + strconv.Itoa(format) + "\n"

// gzipHeader is what Encode's gzip header always looks like. Its bytes are not
// covered by gzip's own checksum, so Decode compares them.
var gzipHeader = []byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0xff}

var (
	// ErrFormat is returned by Decode for an intact catalogue of another
	// format number.
	ErrFormat = errors.New("catalogue has another format")
	// ErrCorrupt is returned by Decode for everything else it refuses.
	ErrCorrupt = errors.New("catalogue is damaged")
	// ErrTooLarge is returned by Encode for a catalogue over the limits.
	ErrTooLarge = errors.New("catalogue is too large")
)

// Encode packs a catalogue for storing and sending. It fails if Decode would
// refuse the result: too large, or a size or time out of range.
func Encode(c *Catalogue) ([]byte, error) { return encode(c, maxUnpacked) }

func encode(c *Catalogue, limit int) ([]byte, error) {
	if err := checkSize(c, limit); err != nil {
		return nil, err
	}
	raw := append([]byte(head), body(c, true)...)
	sum := sha256.Sum256(raw)
	raw = append(raw, sum[:]...)
	if len(raw) > limit {
		return nil, fmt.Errorf("%w: %d bytes unpacked", ErrTooLarge, len(raw))
	}
	for i := range c.versions {
		v := &c.versions[i]
		if v.Size < 0 || !validTime(v.Mtime) {
			return nil, fmt.Errorf("catalogue: size or time of %q is out of range", v.Path)
		}
	}
	for _, st := range c.States {
		if st.Archive == "" || len(st.Archive) > MaxArchive || !validTime(st.Time) {
			return nil, fmt.Errorf("catalogue: name or time of archive %q is not valid", st.Archive)
		}
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// checkSize refuses what is over the limits before it is packed: that takes as
// much memory again.
func checkSize(c *Catalogue, limit int) error {
	size, ranges, folders, prev := 0, 0, 0, ""
	for i := range c.versions {
		v := &c.versions[i]
		if v.Path != prev {
			size += len(v.Path)
			folders += syncname.NewFolders(prev, v.Path)
			prev = v.Path
		}
		size += len(v.Target)
		ranges += len(v.In)
	}
	if size > limit || ranges > maxRanges || folders > syncname.MaxFolders || len(c.States) > maxStates {
		return fmt.Errorf("%w: %d archives, %d ranges, %d folders, %d bytes of names", ErrTooLarge, len(c.States), ranges, folders, size)
	}
	return nil
}

// Revision names the content in 16 hex digits: the states with their order,
// names, times and Unknown, Incomplete, and all versions with the states they
// occur in. Seq numbers do not count, so it does not matter whether a catalogue
// was built at once or step by step.
func (c *Catalogue) Revision() string {
	sum := sha256.Sum256(body(c, false))
	return hex.EncodeToString(sum[:8])
}

func body(c *Catalogue, seqs bool) []byte {
	b := []byte{flag(c.Incomplete)}
	if seqs {
		b = appendInt(b, c.last)
	}
	b = appendInt(b, len(c.States))
	for _, st := range c.States {
		if seqs {
			b = appendInt(b, st.Seq)
		}
		b = append(b, flag(st.Unknown))
		b = appendString(b, st.Archive)
		b = appendTime(b, st.Time)
	}
	known := c.known()
	paths := 0
	for i := range c.versions {
		if i == 0 || c.versions[i].Path != c.versions[i-1].Path {
			paths++
		}
	}
	b = appendInt(b, paths)
	for i := 0; i < len(c.versions); {
		n := i + 1
		for n < len(c.versions) && c.versions[n].Path == c.versions[i].Path {
			n++
		}
		b = appendString(b, c.versions[i].Path)
		b = appendInt(b, n-i)
		for ; i < n; i++ {
			v := &c.versions[i]
			b = append(b, v.Type[0])
			if v.Type != "d" {
				b = binary.AppendUvarint(b, uint64(v.Size))
				b = appendTime(b, v.Mtime)
				b = appendString(b, v.Target)
			}
			b = appendInt(b, len(v.In))
			for _, r := range v.In {
				first, _ := slices.BinarySearch(known, r[0])
				last, _ := slices.BinarySearch(known, r[1])
				b = appendInt(b, first)
				b = appendInt(b, last-first)
			}
		}
	}
	return b
}

func flag(on bool) byte {
	if on {
		return 1
	}
	return 0
}

func appendInt(b []byte, n int) []byte { return binary.AppendUvarint(b, uint64(n)) }

func appendString(b []byte, s string) []byte { return append(appendInt(b, len(s)), s...) }

func appendTime(b []byte, t time.Time) []byte {
	return appendInt(binary.AppendVarint(b, t.Unix()), t.Nanosecond())
}

// validTime accepts the years JSON can express.
func validTime(t time.Time) bool { return t.Year() >= 0 && t.Year() <= 9999 }

// Decode unpacks what Encode packed. The data may come from another device, so
// everything is checked: a catalogue it returns has only clean paths outside
// Syncthing's own folders, known types, and ranges inside its states. It never
// gives back half a catalogue.
func Decode(b []byte) (*Catalogue, error) { return decode(b, maxUnpacked) }

func decode(b []byte, limit int) (*Catalogue, error) {
	raw, err := unpack(b, limit)
	if err != nil {
		return nil, corrupt(err.Error())
	}
	line, _, ok := bytes.Cut(raw[:min(len(raw), len(magic)+20)], []byte("\n"))
	number, isOurs := strings.CutPrefix(string(line), magic)
	n, err := strconv.ParseUint(number, 10, 32)
	if !ok || !isOurs || err != nil {
		return nil, corrupt("not a catalogue")
	}
	if n != format {
		return nil, fmt.Errorf("%w: %d instead of %d", ErrFormat, n, format)
	}
	end := len(raw) - sha256.Size
	if end < len(head) || string(raw[:len(head)]) != head {
		return nil, corrupt("cut off")
	}
	if sum := sha256.Sum256(raw[:end]); !bytes.Equal(sum[:], raw[end:]) {
		return nil, corrupt("checksum does not match")
	}
	r := &reader{b: raw[len(head):end]}
	c := r.catalogue()
	if r.err == nil && len(r.b) > 0 {
		r.fail("data after the end")
	}
	if r.err != nil {
		return nil, r.err
	}
	return c, nil
}

// shorten cuts received text for an error message.
func shorten(s string) string {
	const limit = 80
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}

func corrupt(why string) error { return fmt.Errorf("%w: %s", ErrCorrupt, why) }

func unpack(b []byte, limit int) ([]byte, error) {
	if !bytes.HasPrefix(b, gzipHeader) {
		return nil, errors.New("not packed as expected")
	}
	in := bytes.NewReader(b)
	zr, err := gzip.NewReader(in)
	if err != nil {
		return nil, err
	}
	zr.Multistream(false)
	raw, err := io.ReadAll(io.LimitReader(zr, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return nil, errors.New("too large")
	}
	if in.Len() > 0 {
		return nil, errors.New("data after the end")
	}
	return raw, nil
}

// reader takes a body apart. After the first error it gives zero values only;
// loops over a count check err.
type reader struct {
	b   []byte
	err error
}

func (r *reader) fail(why string) {
	if r.err == nil {
		r.err = corrupt(why)
	}
	r.b = nil
}

func (r *reader) uint() uint64 {
	n, size := binary.Uvarint(r.b)
	if size <= 0 {
		r.fail("bad number")
		return 0
	}
	r.b = r.b[size:]
	return n
}

// upTo reads a number that must not exceed limit.
func (r *reader) upTo(limit int, what string) int {
	n := r.uint()
	if n > uint64(max(limit, 0)) {
		r.fail(what + " is out of range")
		return 0
	}
	return int(n)
}

func (r *reader) byte() byte {
	if len(r.b) == 0 {
		r.fail("cut off")
		return 0
	}
	c := r.b[0]
	r.b = r.b[1:]
	return c
}

func (r *reader) flag() bool {
	c := r.byte()
	if c > 1 {
		r.fail("bad flag")
	}
	return c == 1
}

func (r *reader) string(limit int) string {
	n := r.uint()
	if n > uint64(limit) {
		r.fail("text of " + strconv.FormatUint(n, 10) + " bytes, too long")
		return ""
	}
	if n > uint64(len(r.b)) { // what is left after the length itself
		r.fail("cut off")
		return ""
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	return s
}

func (r *reader) time() time.Time {
	sec, size := binary.Varint(r.b)
	if size <= 0 {
		r.fail("bad time")
		return time.Time{}
	}
	r.b = r.b[size:]
	t := time.Unix(sec, int64(r.upTo(999_999_999, "time"))).UTC()
	if !validTime(t) {
		r.fail("time is out of range")
	}
	return t
}

func (r *reader) catalogue() *Catalogue {
	c := &Catalogue{Incomplete: r.flag()}
	c.last = r.upTo(1<<31-1, "state number")
	r.states(c)
	known := c.known()
	ranges, folders := 0, 0
	prev := ""
	for paths := r.uint(); paths > 0 && r.err == nil; paths-- {
		path := r.string(syncname.MaxPath)
		if r.err == nil && (!syncname.ValidRel(path) || path <= prev) {
			r.fail(fmt.Sprintf("path %q is not clean, too deep or not in order", shorten(path)))
		}
		if folders += syncname.NewFolders(prev, path); folders > syncname.MaxFolders {
			r.fail("too many folders")
		}
		prev = path
		from := len(c.versions)
		n := r.uint()
		if n == 0 {
			r.fail("path without versions")
		}
		for ; n > 0 && r.err == nil; n-- {
			v := r.version(path, known)
			ranges += len(v.In)
			if ranges > maxRanges {
				r.fail("too many ranges")
			}
			c.versions = append(c.versions, v)
		}
		if r.err == nil {
			r.checkPath(c.versions[from:])
		}
	}
	return c
}

func (r *reader) states(c *Catalogue) {
	names, seqs := map[string]bool{}, map[int]bool{}
	newest := 0 // Seq of the newest known state so far
	for n := r.upTo(maxStates, "number of states"); n > 0 && r.err == nil; n-- {
		st := State{Seq: r.upTo(c.last, "state number"), Unknown: r.flag(), Archive: r.string(MaxArchive), Time: r.time()}
		if r.err != nil {
			return
		}
		if st.Seq == 0 || seqs[st.Seq] || st.Archive == "" || names[st.Archive] {
			r.fail("state without number or name, or one that occurs twice")
		}
		if k := len(c.States); k > 0 && compareArchives(c.States[k-1].archive(), st.archive()) >= 0 {
			r.fail("states are not in order")
		}
		if !st.Unknown {
			if st.Seq < newest {
				r.fail("state numbers are not in order")
			}
			newest = st.Seq
		}
		names[st.Archive], seqs[st.Seq] = true, true
		c.States = append(c.States, st)
	}
}

func (r *reader) version(path string, known []int) Version {
	v := Version{Path: path}
	switch t := r.byte(); t {
	case 'd':
		v.Type = "d"
	case '-', 'l':
		v.Type = "-"
		if t == 'l' {
			v.Type = "l"
		}
		size := r.uint()
		if size > 1<<63-1 {
			r.fail("size is out of range")
		}
		v.Size = int64(size)
		v.Mtime = r.time()
		if v.Target = r.string(syncname.MaxPath); !fitsTarget(v.Target) {
			r.fail("bad target")
		}
	default:
		r.fail("unknown type")
	}
	n := r.upTo(len(known), "number of ranges")
	if n == 0 {
		r.fail("version without a state")
	}
	next := 0 // the first known state the next range may start at
	for ; n > 0 && r.err == nil; n-- {
		first := r.upTo(len(known)-1, "range")
		last := first + r.upTo(len(known)-1-first, "range")
		if first < next {
			r.fail("ranges are not in order or not apart")
		}
		if r.err == nil {
			v.In = append(v.In, [2]int{known[first], known[last]})
		}
		next = last + 2
	}
	return v
}

// checkPath checks the versions of one path against each other: in order, no
// content twice, and at most one in every state.
func (r *reader) checkPath(vs []Version) {
	if len(vs) == 1 {
		return
	}
	var all [][2]int
	seen := make(map[content]bool)
	for i, v := range vs {
		if seen[v.content()] || i > 0 && compareVersions(vs[i-1], v) >= 0 {
			r.fail("versions of a path are not in order or not different")
			return
		}
		seen[v.content()] = true
		all = append(all, v.In...)
	}
	slices.SortFunc(all, func(a, b [2]int) int { return a[0] - b[0] })
	for i := 1; i < len(all); i++ {
		if all[i][0] <= all[i-1][1] {
			r.fail("two versions of a path in one state")
			return
		}
	}
}
