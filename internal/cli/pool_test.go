package cli

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/api"
)

func TestCreateSoftwareFlag(t *testing.T) {
	f := &fake{}
	if code, _, errOut := run(t, f, "pool", "create", "p", "--path", "/p", "--software"); code != 0 {
		t.Fatalf("code %d: %s", code, errOut)
	}
	if !slices.Contains(f.calls, "CreatePool:p:/p:software") {
		t.Fatalf("calls = %v", f.calls)
	}
	// without the flag an older daemon is not even asked for its level
	f = &fake{apiLevel: 6}
	if code, _, errOut := run(t, f, "pool", "create", "p", "--path", "/p"); code != 0 {
		t.Fatalf("code %d: %s", code, errOut)
	}
	if !slices.Equal(f.calls, []string{"CreatePool:p:/p"}) {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestCreateSoftwareNeedsNewDaemon(t *testing.T) {
	f := &fake{apiLevel: 6}
	code, out, errOut := run(t, f, "pool", "create", "p", "--path", "/p", "--software")
	if code != 1 || out != "" || !strings.Contains(errOut, "daemon is older") || !strings.Contains(errOut, "--software") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
	if !slices.Equal(f.calls, []string{"Status"}) {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestCreateSoftwareHelp(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "create", "--help")
	if !strings.Contains(out, "--software") || !strings.Contains(out, "do not sync folders named build, dist and target") {
		t.Fatalf("help = %q", out)
	}
}

var askingCommands = []struct {
	args           []string
	question, call string
}{
	{[]string{"pool", "leave", "Documents"},
		`Leave pool "Documents" on this device? Its files stay here. [y/N] `,
		"LeavePool:Documents"},
	{[]string{"pool", "remove", "Documents", "desktop"},
		`Remove desktop from pool "Documents"? Its files stay on that device, and old invite codes stop working. [y/N] `,
		"RemoveMember:Documents:desktop"},
}

func TestLeaveAndRemoveAsk(t *testing.T) {
	for _, c := range askingCommands {
		for _, answer := range []string{"y\n", "YES\n", " y \n", "y"} {
			f := &fake{}
			code, out, errOut := runTTY(t, f, answer, true, c.args...)
			if code != 0 || errOut != c.question || out == "" || strings.Contains(out, "[y/N]") {
				t.Errorf("%v %q: code %d, out %q, err %q", c.args, answer, code, out, errOut)
			}
			if !slices.Equal(f.calls, []string{c.call}) {
				t.Errorf("%v %q: calls = %v", c.args, answer, f.calls)
			}
		}
		// no, just Enter, something else and the end of the input are all no
		for _, answer := range []string{"n\n", "\n", "maybe\n", ""} {
			f := &fake{}
			code, out, errOut := runTTY(t, f, answer, true, c.args...)
			if code != 1 || out != "" || errOut != c.question+"Aborted.\n" {
				t.Errorf("%v %q: code %d, out %q, err %q", c.args, answer, code, out, errOut)
			}
			if len(f.calls) != 0 {
				t.Errorf("%v %q: a refused question changed something: %v", c.args, answer, f.calls)
			}
		}
	}
}

func TestLeaveAndRemoveWithoutQuestion(t *testing.T) {
	for _, c := range askingCommands {
		for _, v := range []struct {
			name  string
			tty   bool
			extra []string
		}{
			{"--yes", true, []string{"--yes"}},
			{"--yes without terminal", false, []string{"--yes"}},
			{"no terminal", false, nil},
			{"--json", true, []string{"--json"}},
		} {
			f := &fake{}
			code, _, errOut := runTTY(t, f, "n\n", v.tty, append(slices.Clone(c.args), v.extra...)...)
			if code != 0 || errOut != "" || !slices.Equal(f.calls, []string{c.call}) {
				t.Errorf("%v %s: code %d, err %q, calls %v", c.args, v.name, code, errOut, f.calls)
			}
		}
	}
}

func TestLeaveAndRemoveQuestionsEscapeNames(t *testing.T) {
	for _, args := range [][]string{
		{"pool", "leave", "a\x1b[2J"},
		{"pool", "remove", "a\x1b[2J", "b\x07"},
	} {
		_, _, errOut := runTTY(t, &fake{}, "n\n", true, args...)
		if strings.ContainsAny(errOut, "\x1b\x07") || !strings.Contains(errOut, `a\x1b[2J`) {
			t.Errorf("%q: question = %q", args, errOut)
		}
	}
}

func TestLeaveAndRemoveMessagesEscapeNames(t *testing.T) {
	for _, args := range [][]string{
		{"pool", "leave", "a\x1b[2J\u202e"},
		{"pool", "remove", "a\x1b[2J\u202e", "b\x07"},
	} {
		code, out, errOut := run(t, &fake{}, args...)
		if code != 0 || strings.ContainsAny(out, "\x1b\x07\u202e") || !strings.Contains(out, `a\x1b[2J\u202e`) {
			t.Errorf("%q: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
}

func TestLeaveAndRemoveHelpNamesYes(t *testing.T) {
	for _, cmd := range []string{"leave", "remove"} {
		_, out, _ := run(t, &fake{}, "pool", cmd, "--help")
		if !strings.Contains(out, "--yes") || !strings.Contains(out, "for scripts") {
			t.Errorf("%s help = %q", cmd, out)
		}
	}
}

// Scripts, cron jobs and services often have /dev/null as their input. That is
// a character device, but nobody there can answer.
func TestDevNullIsNoTerminal(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for _, c := range askingCommands {
		f := &fake{}
		var out, errb bytes.Buffer
		a := &App{Stdout: &out, Stderr: &errb, Stdin: null,
			Connect:   func() (api.Full, error) { return f, nil },
			RunDaemon: func(context.Context) error { return nil }}
		if code := a.Run(c.args); code != 0 || errb.Len() != 0 || !slices.Equal(f.calls, []string{c.call}) {
			t.Errorf("%v: code %d, err %q, calls %v", c.args, code, errb.String(), f.calls)
		}
	}
}

// The master side of a pseudo-terminal answers like a terminal.
func TestPseudoTerminalIsATerminal(t *testing.T) {
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer pty.Close()
	if a := (&App{Stdin: pty}); !a.terminal() {
		t.Fatal("a pseudo-terminal is not seen as a terminal")
	}
}
