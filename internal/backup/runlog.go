package backup

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

const (
	ResultOK          = "ok"
	ResultWarning     = "warning"
	ResultFailed      = "failed"
	ResultConfigError = "config_error"
	ResultSuspicious  = "suspicious"
	ResultInterrupted = "interrupted"
	// ResultSettings is not a run: a member changed the pool's settings
	// from its device (Phase-4 spec §4.3 rule 4).
	ResultSettings = "settings"
)

// RunEntry is one line of runs/<pool-id>.jsonl (spec §6.4a).
type RunEntry struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Result   string    `json:"result"`
	Archive  string    `json:"archive,omitempty"`
	Files    int       `json:"files"`
	NewBytes int64     `json:"new_bytes"`
	Pruned   int       `json:"pruned"`
	Partial  bool      `json:"partial,omitempty"`
	Message  string    `json:"message,omitempty"`
}

func (e RunEntry) failed() bool {
	return e.Result == ResultFailed || e.Result == ResultConfigError || e.Result == ResultSuspicious
}

type RunQuery struct {
	Since      time.Time
	FailedOnly bool
	Limit      int // <= 0: all
}

// DefaultMaxRuns is the number of runs kept per pool (spec §6.4a).
const DefaultMaxRuns = 2000

// maxMessage caps RunEntry.Message when it is appended, so that a line stays
// small and the log never becomes unreadable.
const maxMessage = 500

// RunLog keeps the last max runs per pool.
type RunLog struct {
	mu  sync.Mutex
	dir string
	max int
	// Logger receives warnings about damaged lines and a failed trim; nil
	// means slog.Default().
	Logger *slog.Logger
}

// NewRunLog returns a run log in dir; max <= 0 means DefaultMaxRuns.
func NewRunLog(dir string, max int) *RunLog {
	if max <= 0 {
		max = DefaultMaxRuns
	}
	return &RunLog{dir: dir, max: max}
}

func (l *RunLog) logger() *slog.Logger {
	if l.Logger != nil {
		return l.Logger
	}
	return slog.Default()
}

func (l *RunLog) path(id string) (string, error) { return poolFile(l.dir, id, ".jsonl") }

// capMessage shortens m to maxMessage bytes without cutting a UTF-8 sequence.
func capMessage(m string) string {
	if len(m) <= maxMessage {
		return m
	}
	return strings.ToValidUTF8(m[:maxMessage], "") + "…"
}

// Append adds e to the pool's log. An error means the entry was not saved.
// Trimming the log afterwards is best effort: if it fails, the entry is
// still saved, a warning is logged and Append returns nil, so that a caller
// never retries an entry that is already there.
func (l *RunLog) Append(id string, e RunEntry) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, err := l.path(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	e.Message = capMessage(e.Message)
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := l.trim(p); err != nil {
		l.logger().Warn("cannot trim the run log", "pool", id, "err", err)
	}
	return nil
}

// trim shortens the file to the last max entries once it has more than
// max*6/5, so that the file is not rewritten on every append.
func (l *RunLog) trim(p string) error {
	all, err := l.read(p)
	if err != nil || len(all) <= l.max*6/5 {
		return err
	}
	var buf bytes.Buffer
	for _, x := range all[len(all)-l.max:] {
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		buf.Write(append(b, '\n'))
	}
	return fsutil.WriteFileAtomic(p, buf.Bytes(), 0o600)
}

// read returns all entries, oldest first. Lines that are not valid JSON are
// skipped and reported in a warning; a line of any length is handled.
func (l *RunLog) read(p string) ([]RunEntry, error) {
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []RunEntry
	skipped := 0
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var e RunEntry
			if json.Unmarshal(line, &e) == nil {
				out = append(out, e)
			} else {
				skipped++
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if skipped > 0 {
		l.logger().Warn("skipped damaged run log lines", "file", filepath.Base(p), "lines", skipped)
	}
	return out, nil
}

// Read returns matching entries, newest first.
func (l *RunLog) Read(id string, q RunQuery) ([]RunEntry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, err := l.path(id)
	if err != nil {
		return nil, err
	}
	all, err := l.read(p)
	if err != nil {
		return nil, err
	}
	slices.Reverse(all)
	out := []RunEntry{}
	for _, e := range all {
		if e.Start.Before(q.Since) || (q.FailedOnly && !e.failed()) {
			continue
		}
		out = append(out, e)
		if q.Limit > 0 && len(out) == q.Limit {
			break
		}
	}
	return out, nil
}
