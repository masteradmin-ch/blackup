package daemon

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pause"
	"github.com/masteradmin-ch/blackup/internal/watch"
)

type statusOnly struct {
	api.Service
	status func(context.Context) (model.StatusView, error)
}

func (s statusOnly) Status(ctx context.Context) (model.StatusView, error) { return s.status(ctx) }

// A watcher learns about every pause and resume, and the status tells.
func TestPauseReachesStatusAndWatchers(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	store := pause.Open(filepath.Join(t.TempDir(), "pause.json"), time.Now, log)
	status := func(context.Context) (model.StatusView, error) {
		return model.StatusView{PauseView: store.View(), Pools: []model.PoolSummary{}}, nil
	}
	hub := watch.New(watchSource(watchDeps{Status: status, Alarms: noAlarms,
		Conflicts: func() (map[string]model.ConflictCount, bool) { return nil, true }}), watch.Options{Coalesce: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go hub.Run(ctx)
	dir, err := os.MkdirTemp("", "bk") // t.TempDir is too long for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: api.NewServer(api.Services{Pool: statusOnly{status: status}, Watch: hub, OnChange: hub.Trigger,
		Pause: pause.Service{Store: store, Changed: func(context.Context) {}}}, log).Handler()}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	c := api.NewClient(ln.Addr().String())

	events := make(chan model.WatchEvent, 8)
	go c.Watch(ctx, func(ev model.WatchEvent) error { events <- ev; return nil })
	next := func() model.WatchEvent {
		t.Helper()
		select {
		case ev := <-events:
			return ev
		case <-time.After(3 * time.Second):
			t.Fatal("no watch event")
			return model.WatchEvent{}
		}
	}
	next() // the current state

	if _, err := c.Pause(ctx, nil); err != nil {
		t.Fatal(err)
	}
	ev := next()
	if ev.Summary.Overall != model.OverallPaused || !ev.Summary.Paused || ev.Summary.Since == nil || !slices.Contains(ev.Topics, model.TopicStatus) {
		t.Fatalf("after pause: %+v", ev)
	}
	if st, err := c.Status(ctx); err != nil || !st.Paused || st.Since == nil {
		t.Fatalf("status: %+v %v", st, err)
	}
	end := time.Now().Add(time.Hour)
	if _, err := c.Pause(ctx, &end); err != nil {
		t.Fatal(err)
	}
	if ev = next(); ev.Summary.Until == nil || !ev.Summary.Until.Equal(end) {
		t.Fatalf("after a new end: %+v", ev)
	}
	if _, err := c.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	if ev = next(); ev.Summary.Paused || ev.Summary.Overall != model.OverallOK {
		t.Fatalf("after resume: %+v", ev)
	}
}
