package update

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestParseCompare(t *testing.T) {
	for s, want := range map[string]Version{"v0.6.0": {0, 6, 0}, "1.20.3": {1, 20, 3}} {
		if v, ok := Parse(s); !ok || v != want {
			t.Errorf("%s = %v %v", s, v, ok)
		}
	}
	for _, s := range []string{"", "dev", "v1.2", "v1.2.3.4", "v0.5.2-3-gabc", "v0.5.2-dirty", "v0.6.0-rc1", "v01.2.3", " v1.2.3", "v1.2.3\n", "../v1.2.3", "v99999999999999999999.0.0"} {
		if v, ok := Parse(s); ok {
			t.Errorf("%q parsed as %v", s, v)
		}
	}
	order := []string{"0.9.9", "0.10.0", "0.10.1", "1.0.0"}
	for i, a := range order {
		for j, b := range order {
			va, _ := Parse(a)
			vb, _ := Parse(b)
			if got := va.Compare(vb); (got < 0) != (i < j) || (got == 0) != (i == j) {
				t.Errorf("%s vs %s = %d", a, b, got)
			}
		}
	}
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		want            bool
	}{{"v0.5.2", "v0.6.0", true}, {"v0.6.0", "v0.6.0", false}, {"v0.7.0", "v0.6.0", false}, {"dev", "v0.6.0", false}, {"v0.5.2-3-gabc", "v0.6.0", false}, {"v0.5.2", "", false}} {
		if got := Newer(tc.current, tc.latest); got != tc.want {
			t.Errorf("%+v = %v", tc, got)
		}
	}
}

func TestDefaultSource(t *testing.T) {
	env := map[string]string{"BLACKUP_UPDATE_URL": "http://127.0.0.1:1/x/"}
	get := func(k string) string { return env[k] }
	if s := DefaultSource(get); !strings.HasPrefix(s.APIURL, "https://api.github.com/") || !strings.HasPrefix(s.BaseURL, "https://github.com/") {
		t.Errorf("a stray variable redirects a real installation: %+v", s)
	}
	env["BLACKUP_HOME"] = "/x"
	if s := DefaultSource(get); s.APIURL != "http://127.0.0.1:1/x/latest" || s.BaseURL != "http://127.0.0.1:1/x/download" {
		t.Errorf("%+v", s)
	}
}

type rig struct {
	t       *testing.T
	d       CheckerDeps
	now     time.Time
	enabled bool
	changes int
	hits    atomic.Int32
	answer  func(w http.ResponseWriter, r *http.Request)
	srv     *httptest.Server
}

const found = `{"tag_name":"v0.6.0","draft":false,"prerelease":false}`

func newRig(t *testing.T) *rig {
	r := &rig{t: t, now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC), enabled: true}
	r.answer = func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, found) }
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.hits.Add(1)
		r.answer(w, q)
	}))
	t.Cleanup(r.srv.Close)
	r.d = CheckerDeps{Current: "v0.5.2", File: filepath.Join(t.TempDir(), "update.json"), Source: Source{APIURL: r.srv.URL, HTTP: r.srv.Client()},
		Log: slog.New(slog.DiscardHandler), Enabled: func() bool { return r.enabled },
		SetEnabled: func(on bool) error { r.enabled = on; return nil }, OnChange: func() { r.changes++ },
		now: func() time.Time { return r.now }, rand: func(m time.Duration) time.Duration { return m / 2 }}
	return r
}

func (r *rig) view(c *Checker) model.UpdateView {
	v, err := c.UpdateInfo(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return v
}

func TestCheck(t *testing.T) {
	r := newRig(t)
	var agent, query string
	r.answer = func(w http.ResponseWriter, q *http.Request) {
		agent, query = q.UserAgent(), q.URL.RawQuery
		io.WriteString(w, found)
	}
	c := NewChecker(r.d)
	if v := r.view(c); v.Latest != "" || v.Available || v.CheckedAt != nil || !v.Enabled || v.Current != "v0.5.2" {
		t.Fatalf("before: %+v", v)
	}
	v, err := c.UpdateCheck(context.Background())
	if err != nil || v.Latest != "v0.6.0" || !v.Available || !v.CheckedAt.Equal(r.now) || r.changes != 1 {
		t.Fatalf("%+v %v, %d changes", v, err, r.changes)
	}
	if agent != "blackup" || query != "" {
		t.Errorf("sent %q %q", agent, query)
	}
	if _, err := c.UpdateCheck(context.Background()); err != nil || r.changes != 1 {
		t.Errorf("the same result again is no change: %v, %d", err, r.changes)
	}
	if v := r.view(NewChecker(r.d)); v.Latest != "v0.6.0" || !v.CheckedAt.Equal(r.now) {
		t.Errorf("after a restart: %+v", v)
	}
	r.d.Current = "v0.6.0"
	if v := r.view(NewChecker(r.d)); v.Available {
		t.Errorf("after the update: %+v", v)
	}
}

func TestCheckErrorsKeepLastResult(t *testing.T) {
	for name, answer := range map[string]func(http.ResponseWriter, *http.Request){
		"rate limit": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) },
		"500":        func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
		"broken":     func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "{") },
		"empty":      func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "{}") },
		"draft":      func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"tag_name":"v9.0.0","draft":true}`) },
		"prerelease": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"tag_name":"v9.0.0","prerelease":true}`)
		},
		"odd tag": func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"tag_name":"v9.0.0-rc1"}`) },
		"huge": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"tag_name":"v9.0.0","body":"`+strings.Repeat("x", latestMax)+`"}`)
		},
		"offline": nil,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c := NewChecker(r.d)
			if _, err := c.UpdateCheck(context.Background()); err != nil {
				t.Fatal(err)
			}
			first := r.now
			r.now = r.now.Add(48 * time.Hour)
			if answer == nil {
				r.srv.Close()
			} else {
				r.answer = answer
			}
			if _, err := c.UpdateCheck(context.Background()); err == nil {
				t.Fatal("no error")
			}
			c.tick(context.Background())
			for _, c := range []*Checker{c, NewChecker(r.d)} {
				if v := r.view(c); v.Latest != "v0.6.0" || !v.CheckedAt.Equal(first) {
					t.Fatalf("%+v", v)
				}
			}
			if r.changes != 1 {
				t.Fatalf("%d changes", r.changes)
			}
		})
	}
}

// run lets the clock run in steps of a minute and returns when requests came.
func (r *rig) run(c *Checker, d time.Duration) (at []time.Duration) {
	start, n := r.now, r.hits.Load()
	for r.now.Sub(start) < d {
		r.now = r.now.Add(time.Minute)
		c.tick(context.Background())
		if h := r.hits.Load(); h != n {
			n = h
			at = append(at, r.now.Sub(start))
		}
	}
	return at
}

func TestSchedule(t *testing.T) {
	for _, tc := range []struct {
		name         string
		rand         func(time.Duration) time.Duration
		first, after time.Duration
	}{
		{"earliest", func(time.Duration) time.Duration { return 0 }, time.Minute, 23 * time.Hour},
		{"latest", func(m time.Duration) time.Duration { return m }, time.Hour, 25 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.d.rand = tc.rand
			at := r.run(NewChecker(r.d), 3*24*time.Hour)
			if len(at) < 3 || at[0] != tc.first || at[1]-at[0] != tc.after || at[2]-at[1] != tc.after {
				t.Fatalf("requests at %v", at)
			}
		})
	}
}

func TestScheduleOffAndRestart(t *testing.T) {
	r := newRig(t)
	r.enabled = false
	c := NewChecker(r.d)
	if at := r.run(c, 72*time.Hour); at != nil {
		t.Fatalf("switched off, but asked at %v", at)
	}
	if v, err := c.UpdateSettings(context.Background(), model.UpdateSettingsRequest{Enabled: true}); err != nil || !v.Enabled {
		t.Fatalf("%+v %v", v, err)
	}
	if at := r.run(c, time.Hour); len(at) != 1 {
		t.Fatalf("switched on: %v", at)
	}
	// a restart does not start the day anew: it was asked within this hour
	if at := r.run(NewChecker(r.d), 25*time.Hour); len(at) != 1 || at[0] < 22*time.Hour {
		t.Fatalf("after a restart: %v", at)
	}
	// long asleep or off: soon, but not at once
	r.now = r.now.Add(30 * 24 * time.Hour)
	if at := r.run(NewChecker(r.d), 2*time.Hour); len(at) != 1 || at[0] < time.Minute || at[0] > time.Hour {
		t.Fatalf("after a month: %v", at)
	}
}

func TestStoredResultBrokenOrFromTheFuture(t *testing.T) {
	r := newRig(t)
	for _, body := range []string{"{", `{"latest":"v0.6.0","checked_at":"2030-01-01T00:00:00Z"}`} {
		if err := os.WriteFile(r.d.File, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		c := NewChecker(r.d)
		if v := r.view(c); v.CheckedAt != nil {
			t.Errorf("%s: %+v", body, v)
		}
		if at := r.run(c, 2*time.Hour); len(at) != 1 {
			t.Errorf("%s: asked at %v", body, at)
		}
	}
}

func TestManaged(t *testing.T) {
	r := newRig(t)
	r.d.Managed = func() string { return "setup.sh" }
	if v := r.view(NewChecker(r.d)); v.Managed != "setup.sh" {
		t.Fatalf("%+v", v)
	}
}

// Sleeping stops the monotonic clock but not the day.
func TestDueFollowsTheWallClock(t *testing.T) {
	r := newRig(t)
	r.d.now = func() time.Time { return time.Now().Add(r.now.Sub(time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC))) }
	c := NewChecker(r.d)
	if now := c.d.now(); c.due != c.due.Round(0) || now != now.Round(0) {
		t.Fatal("the due time has a monotonic part")
	}
}

func TestClockSetBack(t *testing.T) {
	r := newRig(t)
	c := NewChecker(r.d)
	r.run(c, time.Hour)
	r.now = r.now.Add(-60 * 24 * time.Hour)
	if at := r.run(c, 2*time.Hour); len(at) != 1 {
		t.Fatalf("asked at %v", at)
	}
}

func TestRestartsAfterErrorsDoNotAskMoreOften(t *testing.T) {
	r := newRig(t)
	r.answer = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) }
	for range 20 {
		r.run(NewChecker(r.d), time.Hour)
	}
	if n := r.hits.Load(); n != 1 {
		t.Fatalf("%d requests in 20 hours", n)
	}
}
