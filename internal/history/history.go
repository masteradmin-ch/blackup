// Package history keeps the local change history of each pool: one JSON
// line per change, only on this device (never synced). See Phase-2 spec §5a.2.
package history

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/invite"
)

const (
	ActionModified = "modified"
	ActionDeleted  = "deleted"
	ActionConflict = "conflict"
	ActionGap      = "gap"
	// ActionResolved is a conflict copy resolved on this device; Note says
	// which side was kept.
	ActionResolved = "resolved"
	OriginLocal    = "local"
	OriginRemote   = "remote"
)

// maxLine bounds one history line when reading (paths are far shorter).
const maxLine = 1 << 20

type Entry struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"`
	Kind   string    `json:"kind,omitempty"`
	Path   string    `json:"path,omitempty"`
	Device string    `json:"device,omitempty"`
	Origin string    `json:"origin,omitempty"`
	Note   string    `json:"note,omitempty"`
}

type Limits struct {
	MaxAge     time.Duration
	MaxEntries int
}

var DefaultLimits = Limits{MaxAge: 30 * 24 * time.Hour, MaxEntries: 10000}

// Store is safe for concurrent use. Appends are not fsynced: losing the
// last lines in a crash is acceptable for a history.
type Store struct {
	dir  string
	lim  Limits
	now  func() time.Time
	mu   sync.Mutex
	meta map[string]*fileMeta
}

type fileMeta struct {
	count  int
	oldest time.Time
	torn   bool // the file ends without a newline (crash mid-write): terminate it before appending
}

func Open(dir string, lim Limits, now func() time.Time) *Store {
	return &Store{dir: dir, lim: lim, now: now, meta: map[string]*fileMeta{}}
}

func (s *Store) path(pool string) (string, error) {
	if !invite.ValidPoolID(pool) {
		return "", fmt.Errorf("invalid pool id %q", pool)
	}
	return filepath.Join(s.dir, pool+".jsonl"), nil
}

// Append adds entries to pool's history and prunes it once it is 20 % over
// a limit.
func (s *Store) Append(pool string, es ...Entry) error {
	if len(es) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(pool)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	m, err := s.metaOf(pool, p)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, e := range es {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		buf.Write(append(b, '\n'))
		if m.oldest.IsZero() || e.At.Before(m.oldest) {
			m.oldest = e.At
		}
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	out := buf.Bytes()
	if m.torn {
		// Otherwise the first new entry would be glued to the torn line and lost.
		out = append([]byte{'\n'}, out...)
	}
	_, werr := f.Write(out)
	if err := errors.Join(werr, f.Close()); err != nil {
		delete(s.meta, pool) // recount on the next append
		return err
	}
	m.torn = false
	m.count += len(es)
	if m.count > s.lim.MaxEntries*6/5 || s.now().Sub(m.oldest) > s.lim.MaxAge*6/5 {
		return s.compact(pool, p)
	}
	return nil
}

func (s *Store) metaOf(pool, p string) (*fileMeta, error) {
	if m, ok := s.meta[pool]; ok {
		return m, nil
	}
	es, err := readAll(p)
	if err != nil {
		return nil, err
	}
	m := &fileMeta{count: len(es), torn: endsTorn(p)}
	for _, e := range es {
		if m.oldest.IsZero() || e.At.Before(m.oldest) {
			m.oldest = e.At
		}
	}
	s.meta[pool] = m
	return m, nil
}

// endsTorn reports whether the file at p is non-empty and does not end with
// a newline.
func endsTorn(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return false
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], fi.Size()-1); err != nil {
		return false
	}
	return last[0] != '\n'
}

// compact keeps the entries younger than MaxAge, at most MaxEntries of the
// newest, and rewrites the file atomically.
func (s *Store) compact(pool, p string) error {
	es, err := readAll(p)
	if err != nil {
		return err
	}
	cutoff := s.now().Add(-s.lim.MaxAge)
	kept := es[:0]
	for _, e := range es {
		if !e.At.Before(cutoff) {
			kept = append(kept, e)
		}
	}
	if len(kept) > s.lim.MaxEntries {
		kept = kept[len(kept)-s.lim.MaxEntries:]
	}
	var buf bytes.Buffer
	m := &fileMeta{count: len(kept)}
	for _, e := range kept {
		b, _ := json.Marshal(e)
		buf.Write(append(b, '\n'))
		if m.oldest.IsZero() || e.At.Before(m.oldest) {
			m.oldest = e.At
		}
	}
	if err := fsutil.WriteFileAtomic(p, buf.Bytes(), 0o600); err != nil {
		delete(s.meta, pool)
		return err
	}
	s.meta[pool] = m
	return nil
}

// readAll reads a history file in file order; a missing file is empty and
// unreadable or overlong lines are skipped (the next compaction drops them).
func readAll(p string) ([]Entry, error) {
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Entry
	br := bufio.NewReaderSize(f, 64<<10)
	for {
		line, tooLong, err := readLine(br, maxLine)
		var e Entry
		if !tooLong && len(line) > 0 && json.Unmarshal(line, &e) == nil && e.Action != "" {
			out = append(out, e)
		}
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// readLine reads up to and including the next newline (or EOF). A line
// longer than limit is consumed completely but reported as tooLong without
// its content, so one bad line never hides the rest of the history.
func readLine(br *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, tooLong, err
		}
	}
}

type Query struct {
	Since      time.Time
	Device     string
	PathPrefix string
	Limit      int
}

// Query returns matching entries, newest first. Gap entries ignore the
// device and path filters: a filtered view must still show that it may be
// incomplete.
func (s *Store) Query(pool string, q Query) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(pool)
	if err != nil {
		return nil, err
	}
	es, err := readAll(p)
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for i := len(es) - 1; i >= 0; i-- {
		e := es[i]
		if !q.Since.IsZero() && e.At.Before(q.Since) {
			continue
		}
		if e.Action != ActionGap && (q.Device != "" && e.Device != q.Device || q.PathPrefix != "" && !strings.HasPrefix(e.Path, q.PathPrefix)) {
			continue
		}
		out = append(out, e)
		if q.Limit > 0 && len(out) == q.Limit {
			break
		}
	}
	return out, nil
}

type DayCount struct {
	Day    string `json:"day"`
	Local  int    `json:"local"`
	Remote int    `json:"remote"`
}

// CountByDay counts changes per local calendar day over the last days days
// (today included), oldest first. Gap markers and resolved annotations are
// not counted: Syncthing's own delete/modify events already count the change.
func (s *Store) CountByDay(pool string, days int) ([]DayCount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(pool)
	if err != nil {
		return nil, err
	}
	es, err := readAll(p)
	if err != nil {
		return nil, err
	}
	today := s.now().Local()
	out := make([]DayCount, days)
	idx := map[string]int{}
	for i := range out {
		d := today.AddDate(0, 0, i-days+1).Format("2006-01-02")
		out[i].Day, idx[d] = d, i
	}
	for _, e := range es {
		i, ok := idx[e.At.Local().Format("2006-01-02")]
		if !ok || e.Action == ActionGap || e.Action == ActionResolved {
			continue
		}
		if e.Origin == OriginLocal {
			out[i].Local++
		} else {
			out[i].Remote++
		}
	}
	return out, nil
}

// Remove deletes pool's history; a missing file is fine.
func (s *Store) Remove(pool string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(pool)
	if err != nil {
		return err
	}
	delete(s.meta, pool)
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
