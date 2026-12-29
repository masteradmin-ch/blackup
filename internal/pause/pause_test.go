package pause

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

var t0 = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func open(t *testing.T, file string, c *clock) (*Store, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	return Open(file, c.now, slog.New(slog.NewTextHandler(logs, nil))), logs
}

func same(a, b *time.Time) bool { return (a == nil) == (b == nil) && (a == nil || a.Equal(*b)) }

func check(t *testing.T, got model.PauseView, paused bool, since, until time.Time) {
	t.Helper()
	ptr := func(x time.Time) *time.Time {
		if x.IsZero() {
			return nil
		}
		return &x
	}
	if got.Paused != paused || !same(got.Since, ptr(since)) || !same(got.Until, ptr(until)) {
		t.Fatalf("view = %+v (since %v, until %v), want %v %v %v", got, got.Since, got.Until, paused, since, until)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestStore(t *testing.T) {
	setup := func(t *testing.T) (string, *clock, *Store) {
		file, c := filepath.Join(t.TempDir(), "pause.json"), &clock{t0}
		s, logs := open(t, file, c)
		if logs.Len() != 0 {
			t.Fatalf("a missing file is normal: %s", logs)
		}
		check(t, s.View(), false, time.Time{}, time.Time{})
		return file, c, s
	}

	t.Run("without end", func(t *testing.T) {
		file, c, s := setup(t)
		must(t, s.Pause(nil))
		c.t = t0.Add(1000 * time.Hour)
		check(t, s.View(), true, t0, time.Time{})
		if !s.Active() || s.Expire() {
			t.Fatal("a pause without end does not end")
		}
		if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("file: %v %v", fi, err)
		}
	})

	t.Run("with end", func(t *testing.T) {
		_, c, s := setup(t)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		check(t, s.View(), true, t0, end)
		c.t = end.Add(-time.Nanosecond)
		if !s.Active() || s.Expire() {
			t.Fatal("ended too early")
		}
		c.t = end
		check(t, s.View(), false, time.Time{}, time.Time{})
		if s.Active() {
			t.Fatal("active at its end")
		}
		c.t = end.Add(time.Second)
		if !s.Expire() || s.Expire() {
			t.Fatal("Expire is true exactly once")
		}
		if !s.ResumedAt().Equal(c.t) {
			t.Fatalf("resumed at %v", s.ResumedAt())
		}
	})

	t.Run("an end that is not in the future", func(t *testing.T) {
		_, _, s := setup(t)
		for _, end := range []time.Time{t0, t0.Add(-time.Hour), {}} {
			if err := s.Pause(&end); model.KindOf(err) != model.KindUsage {
				t.Errorf("%v: %v", end, err)
			}
		}
		check(t, s.View(), false, time.Time{}, time.Time{})
	})

	t.Run("a second pause replaces the end", func(t *testing.T) {
		_, c, s := setup(t)
		first, second := t0.Add(time.Hour), t0.Add(3*time.Hour)
		must(t, s.Pause(&first))
		c.t = t0.Add(time.Minute)
		must(t, s.Pause(&second))
		check(t, s.View(), true, t0, second)
		must(t, s.Pause(nil))
		check(t, s.View(), true, t0, time.Time{})
	})

	t.Run("a pause after an ended one starts anew", func(t *testing.T) {
		_, c, s := setup(t)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		c.t = t0.Add(2 * time.Hour)
		must(t, s.Pause(nil))
		check(t, s.View(), true, c.t, time.Time{})
	})

	t.Run("resume twice", func(t *testing.T) {
		_, c, s := setup(t)
		must(t, s.Resume()) // not paused: nothing to do
		if !s.ResumedAt().IsZero() {
			t.Fatal("never paused, never resumed")
		}
		must(t, s.Pause(nil))
		c.t = t0.Add(time.Hour)
		must(t, s.Resume())
		c.t = t0.Add(2 * time.Hour)
		must(t, s.Resume())
		check(t, s.View(), false, time.Time{}, time.Time{})
		if !s.ResumedAt().Equal(t0.Add(time.Hour)) || s.Expire() {
			t.Fatalf("resumed at %v", s.ResumedAt())
		}
	})

	t.Run("reopening gives the same view", func(t *testing.T) {
		file, c, s := setup(t)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		s2, logs := open(t, file, c)
		check(t, s2.View(), true, t0, end)
		must(t, s2.Resume())
		s3, _ := open(t, file, c)
		check(t, s3.View(), false, time.Time{}, time.Time{})
		if !s3.ResumedAt().Equal(t0) || logs.Len() != 0 {
			t.Fatalf("resumed at %v, log %s", s3.ResumedAt(), logs)
		}
	})

	t.Run("end passed while closed", func(t *testing.T) {
		file, c, s := setup(t)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		c.t = t0.Add(24 * time.Hour)
		s2, _ := open(t, file, c)
		if s2.Active() || !s2.Expire() || s2.Expire() {
			t.Fatal("want not active and Expire true once")
		}
		s3, _ := open(t, file, c)
		if s3.Expire() || !s3.ResumedAt().Equal(c.t) {
			t.Fatal("the end was not stored")
		}
	})

	t.Run("RanOut saves nothing and leaves the end to Expire", func(t *testing.T) {
		file, c, s := setup(t)
		if s.RanOut() {
			t.Fatal("never paused")
		}
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		if s.RanOut() {
			t.Fatal("still paused")
		}
		before, err := os.ReadFile(file)
		must(t, err)
		c.t = t0.Add(24 * time.Hour)
		s2, _ := open(t, file, c)
		if s2.Active() || !s2.RanOut() || !s2.RanOut() {
			t.Fatal("want ran out")
		}
		if after, err := os.ReadFile(file); err != nil || !bytes.Equal(before, after) {
			t.Fatalf("%q %v, want %q", after, err, before)
		}
		if !s2.Expire() || s2.RanOut() {
			t.Fatal("Expire ends it")
		}
	})

	t.Run("ResumedAt knows an end before anyone called Expire", func(t *testing.T) {
		file, c, s := setup(t)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		c.t = t0.Add(5 * time.Hour)
		if !s.ResumedAt().Equal(c.t) {
			t.Fatalf("resumed at %v", s.ResumedAt())
		}
		c.t = c.t.Add(time.Hour)
		s2, _ := open(t, file, c)
		if !s2.ResumedAt().Equal(t0.Add(5 * time.Hour)) {
			t.Fatal("the time is kept")
		}
		if !s.Expire() || s.Expire() {
			t.Fatal("Expire still reports the end once")
		}
	})

	t.Run("a new pause forgets an end not yet told", func(t *testing.T) {
		_, c, s := setup(t)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		c.t = end
		s.ResumedAt() // settles the end
		must(t, s.Pause(nil))
		if s.Expire() {
			t.Fatal("Expire while paused")
		}
	})

	t.Run("clock set back a day and corrected", func(t *testing.T) {
		_, c, s := setup(t)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		c.t = t0.Add(-24 * time.Hour)
		if !s.Active() || s.Expire() {
			t.Fatal("still paused with the clock set back")
		}
		c.t = end.Add(time.Minute)
		if s.Active() || !s.Expire() {
			t.Fatal("ends once the corrected time passes the end")
		}
	})

	// The pause began with the clock running ahead and that was corrected, or
	// the clock was set back since: it counts from now, a timed one lasts as
	// long as it was meant to.
	t.Run("start in the future", func(t *testing.T) {
		for _, timed := range []bool{false, true} {
			file, c, s := setup(t)
			var until *time.Time
			var end time.Time
			now := t0.Add(-24 * time.Hour)
			if timed {
				x := t0.Add(time.Hour)
				until, end = &x, now.Add(time.Hour)
			}
			must(t, s.Pause(until))
			c.t = now
			s2, _ := open(t, file, c) // stored with the wrong time
			for _, x := range []*Store{s, s2} {
				check(t, x.View(), true, now, end)
			}
			c.t = now.Add(30 * time.Minute)
			s3, _ := open(t, file, c)
			for _, x := range []*Store{s, s2, s3} {
				check(t, x.View(), true, now, end)
			}
			c.t = now.Add(time.Hour)
			if s3.Active() == timed || s3.Expire() != timed {
				t.Fatal("the end of a timed pause")
			}
		}
	})

	for name, content := range map[string]string{"broken file": "{nonsense", "empty file": ""} {
		t.Run(name, func(t *testing.T) {
			file, c := filepath.Join(t.TempDir(), "pause.json"), &clock{t0}
			must(t, os.WriteFile(file, []byte(content), 0o600))
			s, logs := open(t, file, c)
			check(t, s.View(), false, time.Time{}, time.Time{})
			if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
				t.Fatalf("%d warnings: %s", n, logs)
			}
			must(t, s.Pause(nil))
			s2, _ := open(t, file, c)
			check(t, s2.View(), true, t0, time.Time{})
		})
	}

	t.Run("stored times carry no monotonic part", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "pause.json")
		s := Open(file, time.Now, slog.New(slog.DiscardHandler))
		wall := func(what string, x time.Time) {
			t.Helper()
			if x.IsZero() || x != x.Round(0) { // struct compare: Round strips the monotonic part
				t.Fatalf("%s: %v", what, x)
			}
		}
		end := time.Now().Add(time.Hour)
		must(t, s.Pause(&end))
		v := s.View()
		wall("since", *v.Since)
		wall("until", *v.Until)
		must(t, s.Resume())
		wall("resumed_at", s.ResumedAt())
	})

	// unwritable makes every later write of file fail, also for root.
	unwritable := func(t *testing.T, file string) {
		must(t, os.Remove(file))
		must(t, os.MkdirAll(filepath.Join(file, "x"), 0o700))
	}

	t.Run("resume that cannot be stored stays paused", func(t *testing.T) {
		file, _, s := setup(t)
		must(t, s.Pause(nil))
		unwritable(t, file)
		if err := s.Resume(); err == nil {
			t.Fatal("no error")
		}
		check(t, s.View(), true, t0, time.Time{})
		if !s.ResumedAt().IsZero() {
			t.Fatal("not resumed")
		}
	})

	t.Run("expiry that cannot be stored still ends the pause", func(t *testing.T) {
		file, c := filepath.Join(t.TempDir(), "pause.json"), &clock{t0}
		s, logs := open(t, file, c)
		end := t0.Add(time.Hour)
		must(t, s.Pause(&end))
		unwritable(t, file)
		c.t = end
		if !s.Expire() || s.Active() || !s.ResumedAt().Equal(end) {
			t.Fatal("the pause did not end")
		}
		if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
			t.Fatalf("%d warnings: %s", n, logs)
		}
	})

	t.Run("a failed write changes nothing", func(t *testing.T) {
		c, parent := &clock{t0}, filepath.Join(t.TempDir(), "file")
		must(t, os.WriteFile(parent, nil, 0o600)) // a folder cannot be made below a file
		s, _ := open(t, filepath.Join(parent, "pause.json"), c)
		if err := s.Pause(nil); err == nil {
			t.Fatal("no error")
		}
		check(t, s.View(), false, time.Time{}, time.Time{})
	})
}

func TestService(t *testing.T) {
	c := &clock{t0}
	s, _ := open(t, filepath.Join(t.TempDir(), "pause.json"), c)
	changed := 0
	svc := Service{Store: s, Changed: func(context.Context) { changed++ }}
	ctx := context.Background()
	v, err := svc.Pause(ctx, nil)
	if err != nil || !v.Paused || changed != 1 {
		t.Fatalf("%+v %v %d", v, err, changed)
	}
	if v, err = svc.Resume(ctx); err != nil || v.Paused || changed != 2 {
		t.Fatalf("%+v %v %d", v, err, changed)
	}
	past := t0.Add(-time.Minute)
	if _, err = svc.Pause(ctx, &past); model.KindOf(err) != model.KindUsage || changed != 2 {
		t.Fatalf("%v %d", err, changed)
	}
}
