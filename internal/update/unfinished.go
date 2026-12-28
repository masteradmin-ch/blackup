package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

// mark is what the next run needs to finish or undo an update that was cut
// off (power loss, SIGKILL). It exists from just before the first file is
// replaced until the update is accepted or the old files are back.
type mark struct {
	From, To string
	// Started: the new version was started and may have changed the config.
	Started bool
	// Pid and Born are the new daemon, if the update itself started it.
	Pid    int
	Born   string
	Files  []markFile
	Config *file
}

type markFile struct{ Dest, Previous, Link string }

func (s *Swap) markPath() string { return filepath.Join(s.previousDir(), "update.json") }

func (s *Swap) writeMark(m mark) error {
	m.Files = nil
	for _, p := range s.files {
		m.Files = append(m.Files, markFile{Dest: p.dest, Previous: p.previous, Link: p.link})
	}
	s.mark = m
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(s.markPath(), b, 0o600)
}

// readMark is the update that was cut off, nil if there is none.
func readMark(t Target) (*Swap, error) {
	s := &Swap{t: t}
	b, err := os.ReadFile(s.markPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(b, &s.mark) != nil || s.mark.Config == nil {
		return nil, nil // not ours to guess; Prepare clears it away
	}
	for _, f := range s.mark.Files {
		s.files = append(s.files, &placed{dest: f.Dest, previous: f.Previous, link: f.Link, swapped: true})
	}
	return s, nil
}

// finish takes up an update that was cut off. With the new program in place
// it goes on with the restart (finished); otherwise the old state comes back.
// Someone may also have installed another version since: then nothing is left
// to do.
func (o *Options) finish(ctx context.Context, say sayFunc) (finished *Result, err error) {
	swap, err := readMark(o.Target)
	if err != nil || swap == nil {
		return nil, err
	}
	m := swap.mark
	if o.Current != m.From && o.Current != m.To {
		return nil, nil
	}
	ctx = context.WithoutCancel(ctx) // files have been replaced, there is no way to stop here
	if m.Pid != 0 && !gone(m.Pid, m.Born) && (o.Current == m.From || o.waitVersion(ctx, m.To, nil) != nil) {
		// it never answers, but holds the lock
		if err := o.stopPID(m.Pid, m.Born, true); err != nil {
			return nil, err
		}
	}
	old, err := o.findDaemon(ctx)
	if err != nil {
		return nil, err
	}
	if o.Current == m.To {
		if v, err := o.Status(ctx); err == nil && v == m.To {
			swap.Close() // it was only the end that was missing
			return nil, nil
		}
	}
	run := old.running()
	if owed := o.owed(); !run && owed != nil {
		old, run = *owed, true
	}
	if o.Current == m.To {
		say("install", "Finishing the update to %s that was cut off", m.To)
		if !m.Started {
			if m.Config, err = remember(o.ConfigFile); err != nil {
				return nil, err
			}
			swap.mark = m
		}
		o.Current = m.From
		res, err := o.switchDaemon(ctx, swap, old, Result{From: m.From, To: m.To}, run, say)
		if err == nil {
			o.Current = m.To
		}
		return &res, err
	}
	say("rollback", "The last update was cut off. Going back to %s", o.Current)
	if err := swap.Rollback(); err != nil {
		return nil, err
	}
	if m.Started {
		if err := o.restoreConfig(m.Config); err != nil {
			return nil, err
		}
	}
	swap.Close()
	o.reload(ctx)
	return nil, nil
}

// owe notes that a daemon must run, until one answers. It is apart from the
// mark, because it can outlast it: the files may be settled long before.
func (o *Options) owe(r runner) error {
	how := "direct"
	if r.unit {
		how = "unit"
	}
	return fsutil.WriteFileAtomic(o.owedPath(), []byte(how+"\n"), 0o600)
}

func (o *Options) owedPath() string { return filepath.Join(o.Target.updateDir(), "start-daemon") }

func (o *Options) settled() { os.Remove(o.owedPath()) }

// owed is the daemon that must run, nil if there is none.
func (o *Options) owed() *runner {
	b, err := os.ReadFile(o.owedPath())
	if err != nil {
		return nil
	}
	return &runner{unit: strings.TrimSpace(string(b)) == "unit", env: o.env, cwd: "/"}
}

// payOwed starts the daemon that an earlier update left stopped. An error is
// why it does not run; the update goes on, it may repair that.
func (o *Options) payOwed(ctx context.Context, say sayFunc) error {
	r := o.owed()
	if r == nil {
		return nil
	}
	if old, err := o.findDaemon(ctx); err != nil {
		return nil // Run says so
	} else if old.pid != 0 {
		if _, err := o.Status(ctx); err == nil {
			o.settled()
			return nil
		}
	}
	say("restart", "Starting the daemon, it did not come back after the last update")
	ctx = context.WithoutCancel(ctx)
	c, err := o.start(ctx, *r)
	if err == nil {
		err = o.waitVersion(ctx, o.Current, c)
	}
	if err == nil {
		o.settled()
		return nil
	}
	if c != nil {
		c.end(o.stopTimeout) // it may hold the lock
	}
	return fmt.Errorf("the daemon does not start: %w. Start it with: %s", err, o.startHint(*r))
}

// restoreConfig brings the old config back. What it replaces is kept, it may
// have settings made since.
func (o *Options) restoreConfig(f *file) error {
	if b, err := os.ReadFile(f.Path); err == nil && !(f.Was && bytes.Equal(b, f.Data)) {
		if err := fsutil.WriteFileAtomic(filepath.Join(o.Target.updateDir(), "config-replaced-"+time.Now().Format("20060102-150405.000")+".json"), b, 0o600); err != nil {
			return err
		}
	}
	return f.restore()
}
