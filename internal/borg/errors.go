package borg

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrInterrupted is returned when the context ended a borg run (blackup
// sent SIGINT); it is not a failure of the backup (spec §4.2).
var ErrInterrupted = errors.New("borg was interrupted")

// Error is a failed borg run (rc >= 2). MsgID is borg's message id of the
// last error line that has one; Msg is a short summary of the error for
// people (see Summary) that goes into status files, alarms and
// notifications; Output is borg's whole log of the run (secret redacted,
// at most maxOutput bytes), which Exec logs once per failed run.
type Error struct {
	Op     string
	RC     int
	MsgID  string
	Msg    string
	Output string
}

func (e *Error) Error() string { return fmt.Sprintf("borg %s failed (rc %d): %s", e.Op, e.RC, e.Msg) }

// configMsgIDs are errors that a retry cannot fix (spec §5 "CONFIG ERROR").
var configMsgIDs = map[string]bool{
	"PassphraseWrong": true, "PasscommandFailure": true, "NoPassphraseFailure": true,
	"Repository.DoesNotExist": true, "Repository.InvalidRepository": true, "Repository.AlreadyExists": true,
	"Repository.ParentPathDoesNotExist": true, "Repository.PathPermissionDenied": true,
	"InvalidPlaceholder": true,
	// ssh refused our key or the host key changed (set by Exec, not by borg).
	"SSHAuth": true,
}

func (e *Error) ConfigProblem() bool { return configMsgIDs[e.MsgID] }

func (e *Error) LockProblem() bool {
	return e.MsgID == "LockTimeout" || e.MsgID == "LockFailed" || e.MsgID == "LockError" || e.MsgID == "LockErrorT"
}

func IsConfigProblem(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.ConfigProblem()
}

func IsLockProblem(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.LockProblem()
}

// IsAlreadyExists reports borg init on an existing repository (spike P15).
func IsAlreadyExists(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.MsgID == "Repository.AlreadyExists"
}

const maxMsg = 500

// Clean removes the secret (if any) from msg and cuts it to 500 runes, so
// error texts can be stored in status files and shown (Global Constraints).
func Clean(msg, secret string) string {
	return capRunes(strings.TrimSpace(redact(msg, secret)), maxMsg)
}

func redact(msg, secret string) string {
	if secret == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "[redacted]")
}

func capRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// maxSummary caps an error summary; with its prefix ("borg create failed
// (rc 2): ") it still fits a notification.
const maxSummary = 300

const tracebackHead = "Traceback (most recent call last):"

// exceptionLine is the last line of a Python traceback: the exception class
// (with its module path) and its text, if any.
var exceptionLine = regexp.MustCompile(`^(?:[A-Za-z_]\w*\.)*([A-Za-z_]\w*)(?:: (.*))?$`)

// osErrno is how Python starts the text of an OSError.
var osErrno = regexp.MustCompile(`^\[Errno \d+\] `)

// Summary turns a borg error message into one short line for people (G11).
// A Python traceback becomes its final exception line ("Permission denied:
// '/repo/config'" for an OSError, "LockTimeout: …" without the module path
// otherwise), everything after it (borg's system info) is dropped; other
// lines are joined. The result is capped at maxSummary runes, and Summary of
// a summary is the same summary.
func Summary(msg string) string {
	lines := strings.Split(strings.ReplaceAll(msg, "\r\n", "\n"), "\n")
	s := ""
	if i := lastIndex(lines, tracebackHead); i >= 0 {
		s = summarizeTraceback(lines[i+1:])
	} else {
		var parts []string
		for _, l := range lines {
			if l = strings.TrimSpace(l); l != "" {
				parts = append(parts, l)
			}
		}
		s = strings.Join(parts, " ")
		if s == "" {
			s = "borg gave no error message (see the daemon log)"
		}
	}
	return capRunes(s, maxSummary)
}

func lastIndex(lines []string, head string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == head {
			return i
		}
	}
	return -1
}

// summarizeTraceback reads the lines after "Traceback …:": indented frame
// lines, then the exception line.
func summarizeTraceback(lines []string) string {
	for _, l := range lines {
		if l == "" || l[0] == ' ' || l[0] == '\t' {
			continue
		}
		l = strings.TrimSpace(l)
		m := exceptionLine.FindStringSubmatch(l)
		switch {
		case m == nil:
			return l
		case m[2] == "":
			return m[1]
		case osErrno.MatchString(m[2]):
			return osErrno.ReplaceAllString(m[2], "")
		default:
			return m[1] + ": " + m[2]
		}
	}
	return "borg failed with an internal error (see the daemon log)"
}
