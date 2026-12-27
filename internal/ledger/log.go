package ledger

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// LogDirName is the subfolder of a control folder holding device logs.
const LogDirName = "log"

var deviceFileRE = regexp.MustCompile(`^[A-Z2-7]{7}(-[A-Z2-7]{7}){7}$`)

// MaxLamport and MaxSeq bound the lamport and seq values of an event. Lines
// above them are ignored, and Append refuses to go past them instead of
// wrapping around: otherwise one member could write a line with the largest
// uint64 and make every later append of the others wrap to 0 (and vanish).
// 2^40 events are far beyond any honest pool.
const (
	MaxLamport uint64 = 1 << 40
	MaxSeq     uint64 = 1 << 40
)

// ErrOwnLogBehind is returned by Append when the seq it would write is not
// above Ledger.OwnSeqMark: the own log is missing or shorter than what this
// device already wrote. Writing anyway would restart the own log, and
// Syncthing would replace the complete, longer copy on every member with it.
var ErrOwnLogBehind = errors.New("this device's own pool log is missing or behind what it already wrote")

// ErrLogLimit is returned by Append when the pool log reached one of its
// limits (MaxSeq, MaxLamport, or the own log close to maxLogBytes). No
// further event can be written to this pool by this device; the pool must be
// recreated. Leaving must still work (the caller forgets the pool without
// announcing it).
var ErrLogLimit = errors.New("pool log reached a limit")

// ErrLineTooLong is returned by Append when the event would not fit into one
// log line of at most MaxLineBytes: every reader would skip it.
var ErrLineTooLong = errors.New("event too large for one pool log line")

// CheckOwnSeq compares the highest seq read from the own log with mark, the
// highest seq this device is known to have written (0 = unknown), and
// returns an error wrapping ErrOwnLogBehind when the log is behind.
func CheckOwnSeq(logSeq, mark uint64) error {
	if logSeq < mark {
		return fmt.Errorf("%w (log ends at seq %d, this device wrote up to %d)", ErrOwnLogBehind, logSeq, mark)
	}
	return nil
}

// maxLogBytes bounds how much of one device log is read; the rest is
// ignored with a warning, so a member cannot exhaust the memory of the
// others with a huge log. A variable for tests.
var maxLogBytes int64 = 16 << 20

// ReadLog parses one device log. Malformed or torn lines, lines of another
// format version, lines not authored by device, lines longer than
// MaxLineBytes and lines with seq or lamport above MaxSeq/MaxLamport are
// skipped (the latter two with a warning). Only the first maxLogBytes of the
// log are read.
//
// For seq ordering: a duplicate or regressed seq (<= the highest seq accepted
// so far) is dropped, since it cannot be trusted to supersede what was
// already accepted. A forward gap (seq more than one past the highest
// accepted seq) is accepted rather than dropped: rejecting it would strand
// every later, otherwise-valid line from that device behind the one lost or
// garbled line forever. Both cases are reported via slog.Warn so the gap is
// visible even though only the single missing line is lost.
//
// Lamport must rise strictly with seq, as Append writes it: a line whose
// lamport is not above that of the device's previous accepted line is
// dropped with a warning. This only rules out inconsistent lines within one
// version of a log file. It is no protection against a malicious device:
// Syncthing lets it rewrite its whole log (the peers' copy is replaced), so
// a removed device can inject events at any lamport while some member still
// shares the control folder with it (spec §10; the real fix is signed
// events).
func ReadLog(r io.Reader, device string) ([]Event, error) {
	var out []Event
	var lastSeq, lastLamport uint64
	lr := &io.LimitedReader{R: r, N: maxLogBytes}
	br := bufio.NewReaderSize(lr, 64*1024)
	for {
		raw, tooLong, readErr := readLine(br, MaxLineBytes)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return out, readErr
		}
		cut := readErr != nil && lr.N == 0 && moreData(r)
		if cut {
			slog.Warn("ledger: log too large, ignoring the rest", "device", device, "limit", maxLogBytes)
		}
		switch e, ok := parseLine(raw, device); {
		case tooLong:
			slog.Warn("ledger: skipping over-long line", "device", device, "limit", MaxLineBytes)
		case !ok || (cut && !bytes.HasSuffix(raw, []byte{'\n'})):
			// garbage, torn, or cut short by the size limit
		case e.Seq > MaxSeq || e.Lamport > MaxLamport:
			slog.Warn("ledger: skipping line above the ceiling", "device", device, "seq", e.Seq, "lamport", e.Lamport)
		case e.Seq <= lastSeq:
			slog.Warn("ledger: skipping duplicate or out-of-order line", "device", device, "seq", e.Seq)
		case e.Lamport <= lastLamport:
			slog.Warn("ledger: skipping line with lamport not above the device's previous line", "device", device, "seq", e.Seq, "lamport", e.Lamport, "previous", lastLamport)
		default:
			if e.Seq > lastSeq+1 {
				slog.Warn("ledger: sequence gap", "device", device, "expected", lastSeq+1, "got", e.Seq)
			}
			lastSeq, lastLamport = e.Seq, e.Lamport
			out = append(out, e)
		}
		if readErr != nil { // io.EOF
			return out, nil
		}
	}
}

// moreData reports whether r has at least one more byte.
func moreData(r io.Reader) bool {
	var b [1]byte
	n, _ := io.ReadFull(r, b[:])
	return n == 1
}

// MaxLineBytes bounds a single log line (newline included); longer lines
// are skipped by ReadLog and refused by Append.
const MaxLineBytes = 1 << 20

// readLine reads up to and including the next newline (or EOF). A line
// longer than limit is consumed completely but reported as tooLong without
// its content, so one bad line never stops reading the rest of the log.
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

// parseLine decodes one log line and checks it belongs to device.
func parseLine(raw []byte, device string) (Event, bool) {
	line := bytes.TrimSpace(raw)
	if len(line) == 0 {
		return Event{}, false
	}
	var e Event
	if json.Unmarshal(line, &e) != nil {
		return Event{}, false
	}
	if e.V != FormatVersion || e.Device != device || e.Seq == 0 || e.Lamport == 0 || e.Type == "" {
		return Event{}, false
	}
	return e, true
}

// LoadDir reads every "<device-id>.jsonl" below dir/log. Other files
// (Syncthing temp or conflict copies) are ignored.
func LoadDir(dir string) (map[string][]Event, error) {
	logs := map[string][]Event{}
	entries, err := os.ReadDir(filepath.Join(dir, LogDirName))
	if errors.Is(err, fs.ErrNotExist) {
		return logs, nil
	}
	if err != nil {
		return nil, err
	}
	for _, en := range entries {
		dev, ok := strings.CutSuffix(en.Name(), ".jsonl")
		if !ok || !en.Type().IsRegular() || !deviceFileRE.MatchString(dev) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, LogDirName, en.Name()))
		if err != nil {
			return nil, err
		}
		evs, err := ReadLog(f, dev)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("read log %s: %w", en.Name(), err)
		}
		logs[dev] = evs
	}
	return logs, nil
}

// Ledger appends events of the local device to a pool control folder.
type Ledger struct {
	dir  string
	self string
	Now  func() time.Time
	// OwnSeqMark is the highest seq this device is known to have written to
	// its own log (kept outside the control folder); Append refuses to write
	// a seq at or below it (ErrOwnLogBehind). 0 means unknown.
	OwnSeqMark uint64
}

func Open(dir, self string) *Ledger {
	return &Ledger{dir: dir, self: self, Now: time.Now}
}

func (l *Ledger) Dir() string { return l.dir }

// Append writes one event authored by this device (fsynced, together with
// the directory entries of a newly created log dir or log file).
// Seq continues the own log, Lamport is one above every event seen so far.
// Nothing is written when either would exceed MaxSeq/MaxLamport or the own
// log is too close to maxLogBytes for a new line to be read by anyone
// (ErrLogLimit), when the seq is not above OwnSeqMark (ErrOwnLogBehind), or
// when the line would be longer than MaxLineBytes (ErrLineTooLong).
func (l *Ledger) Append(typ Type, data any) (Event, error) {
	logs, err := LoadDir(l.dir)
	if err != nil {
		return Event{}, err
	}
	st := Merge(logs)
	if err := l.CheckLimits(st); err != nil {
		return Event{}, err
	}
	maxSeq, maxLamport := st.LastSeq[l.self], st.MaxLamport
	if err := CheckOwnSeq(maxSeq, l.OwnSeqMark); err != nil {
		return Event{}, err
	}
	var raw json.RawMessage
	if data != nil {
		if raw, err = json.Marshal(data); err != nil {
			return Event{}, err
		}
	}
	e := Event{V: FormatVersion, Seq: maxSeq + 1, Lamport: maxLamport + 1, Device: l.self, At: l.Now().UTC(), Type: typ, Data: raw}
	line, err := json.Marshal(e)
	if err != nil {
		return Event{}, err
	}
	if len(line)+1 > MaxLineBytes {
		return Event{}, fmt.Errorf("%w (%d bytes, limit %d)", ErrLineTooLong, len(line)+1, MaxLineBytes)
	}
	logDir := filepath.Join(l.dir, LogDirName)
	newDir, err := missing(logDir)
	if err != nil {
		return Event{}, err
	}
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return Event{}, err
	}
	if newDir {
		if err := syncDir(l.dir); err != nil {
			return Event{}, err
		}
	}
	path := l.ownPath()
	newFile, err := missing(path)
	if err != nil {
		return Event{}, err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return Event{}, err
	}
	defer f.Close()
	if torn, err := endsWithoutNewline(path); err != nil {
		return Event{}, err
	} else if torn {
		line = append([]byte{'\n'}, line...)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return Event{}, err
	}
	if err := f.Sync(); err != nil {
		return Event{}, err
	}
	if newFile {
		// The event itself is durable; failing to persist the new directory
		// entry must not make the caller think it was not written.
		if err := syncDir(logDir); err != nil {
			slog.Warn("ledger: cannot sync the log directory after creating the log", "dir", logDir, "err", err)
		}
	}
	return e, nil
}

// CheckLimits reports (ErrLogLimit) whether this device can no longer
// append to the pool whose merged state is st: the own seq or the pool's
// lamport clock reached MaxSeq/MaxLamport, or the own log is so close to
// maxLogBytes that the next line might end beyond what readers accept.
// Append uses it too, so callers can check up front what Append would refuse.
func (l *Ledger) CheckLimits(st PoolState) error {
	switch {
	case st.LastSeq[l.self] >= MaxSeq:
		return fmt.Errorf("%w: own log seq reached %d", ErrLogLimit, MaxSeq)
	case st.MaxLamport >= MaxLamport:
		return fmt.Errorf("%w: lamport clock reached %d (a member wrote an oversized value)", ErrLogLimit, MaxLamport)
	}
	if fi, err := os.Stat(l.ownPath()); err == nil && fi.Size() >= maxLogBytes-MaxLineBytes {
		return fmt.Errorf("%w: own log reached the size limit (%d bytes read per log)", ErrLogLimit, maxLogBytes)
	}
	return nil
}

func (l *Ledger) ownPath() string { return filepath.Join(l.dir, LogDirName, l.self+".jsonl") }

// syncDir makes new directory entries durable; a variable for tests.
var syncDir = fsutil.SyncDir

// missing reports whether path does not exist yet.
func missing(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

func endsWithoutNewline(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return false, err
	}
	b := make([]byte, 1)
	if _, err := f.ReadAt(b, fi.Size()-1); err != nil {
		return false, err
	}
	return b[0] != '\n', nil
}
