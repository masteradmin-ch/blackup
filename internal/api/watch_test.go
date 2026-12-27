package api

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/watch"
)

// watchFake is a Source whose pools fingerprint the test can change.
type watchFake struct {
	mu    sync.Mutex
	pools string
}

func (w *watchFake) set(v string) { w.mu.Lock(); w.pools = v; w.mu.Unlock() }
func (w *watchFake) src(context.Context) (watch.Snapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	fps := map[string]string{}
	for _, t := range model.AllTopics {
		fps[t] = "x"
	}
	fps[model.TopicPools] = w.pools
	return watch.Snapshot{Summary: model.WatchSummary{Overall: model.OverallOK, Problems: []model.WatchProblem{}}, Fingerprints: fps}, nil
}

type watchServer struct {
	hub    *watch.Hub
	srv    *http.Server
	client *Client
	fake   *watchFake
	stop   context.CancelFunc
}

func startWatch(t *testing.T, o watch.Options, onChange func()) *watchServer {
	t.Helper()
	if o.Coalesce == 0 {
		o.Coalesce = 10 * time.Millisecond
	}
	f := &watchFake{pools: "0"}
	hub := watch.New(f.src, o)
	ctx, cancel := context.WithCancel(context.Background())
	go hub.Run(ctx)
	ln, err := net.Listen("unix", shortSocket(t))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewServer(Services{Pool: &fakeService{}, Watch: hub, OnChange: onChange},
		slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()}
	go srv.Serve(ln)
	t.Cleanup(func() { cancel(); srv.Close() })
	return &watchServer{hub: hub, srv: srv, client: NewClient(ln.Addr().String()), fake: f, stop: cancel}
}

// collect runs Client.Watch in the background and passes events on.
func collect(t *testing.T, c *Client) (<-chan model.WatchEvent, <-chan error, context.CancelFunc) {
	t.Helper()
	evs, done := make(chan model.WatchEvent, 16), make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { done <- c.Watch(ctx, func(ev model.WatchEvent) error { evs <- ev; return nil }) }()
	return evs, done, cancel
}

func recv(t *testing.T, evs <-chan model.WatchEvent) model.WatchEvent {
	t.Helper()
	select {
	case ev := <-evs:
		return ev
	case <-time.After(3 * time.Second):
		t.Fatal("no watch event within 3s")
		return model.WatchEvent{}
	}
}

func TestWatchStreamsEvents(t *testing.T) {
	ws := startWatch(t, watch.Options{Boot: "b00700000000000a"}, nil)
	evs, _, _ := collect(t, ws.client)
	first := recv(t, evs)
	if !slices.Equal(first.Topics, model.AllTopics) || first.Boot != "b00700000000000a" || first.Summary.Problems == nil {
		t.Fatalf("first = %+v", first)
	}
	ws.fake.set("1")
	ws.hub.Trigger()
	ev := recv(t, evs)
	if ev.Rev != first.Rev+1 || !slices.Equal(ev.Topics, []string{model.TopicPools}) {
		t.Fatalf("change = %+v", ev)
	}
}

func TestWatchHeartbeatAndHeaders(t *testing.T) {
	old := watchHeartbeat
	watchHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() { watchHeartbeat = old })
	ws := startWatch(t, watch.Options{}, nil)
	req, _ := http.NewRequest(http.MethodGet, "http://blackup/v1/watch", nil)
	resp, err := ws.client.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("headers %v", resp.Header)
	}
	sc := bufio.NewScanner(resp.Body)
	var lines []string
	deadline := time.Now().Add(2 * time.Second)
	for sc.Scan() && time.Now().Before(deadline) {
		lines = append(lines, sc.Text())
		if slices.Contains(lines, ": ping") {
			break
		}
	}
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "event: change") || !strings.HasPrefix(lines[1], "data: {") || !slices.Contains(lines, ": ping") {
		t.Fatalf("stream lines %q", lines)
	}
}

func TestWatchTooManySubscribers(t *testing.T) {
	ws := startWatch(t, watch.Options{MaxSubscribers: 1}, nil)
	evs, _, _ := collect(t, ws.client)
	recv(t, evs)
	err := ws.client.Watch(context.Background(), func(model.WatchEvent) error { return nil })
	if model.KindOf(err) != model.KindConflict {
		t.Fatalf("second watcher: %v", err)
	}
}

func TestWatchUnavailableWithoutService(t *testing.T) {
	c := startServer(t, &fakeService{})
	err := c.Watch(context.Background(), func(model.WatchEvent) error { return nil })
	if model.KindOf(err) != model.KindNotFound {
		t.Fatalf("got %v", err)
	}
}

func TestWatchCallbackErrorEndsWatch(t *testing.T) {
	ws := startWatch(t, watch.Options{}, nil)
	stop := errors.New("enough")
	if err := ws.client.Watch(context.Background(), func(model.WatchEvent) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("got %v", err)
	}
}

func TestShutdownClosesWatchStreams(t *testing.T) {
	ws := startWatch(t, watch.Options{}, nil)
	evs, done, _ := collect(t, ws.client)
	recv(t, evs)
	ws.hub.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := ws.srv.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown waited for the watch stream: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("shutdown took %v", d)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnreachable) {
			t.Fatalf("Watch ended with %v, want ErrUnreachable", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Client.Watch did not return after the stream closed")
	}
}

func TestOnChangeAfterMutationsOnly(t *testing.T) {
	var n atomic.Int32
	ws := startWatch(t, watch.Options{}, func() { n.Add(1) })
	ctx := context.Background()
	if _, err := ws.client.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.client.ListPools(ctx); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 0 {
		t.Fatalf("GET triggered OnChange %d times", n.Load())
	}
	if err := ws.client.OpenPool(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if err := ws.client.SetDeviceName(ctx, "neu"); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 2 {
		t.Fatalf("OnChange = %d after two mutations, want 2", n.Load())
	}
}

func TestOnChangeNotAfterFailedMutation(t *testing.T) {
	var n atomic.Int32
	f := &fakeService{err: model.Errorf(model.KindConflict, "busy")}
	ln, _ := net.Listen("unix", shortSocket(t))
	srv := &http.Server{Handler: NewServer(Services{Pool: f, OnChange: func() { n.Add(1) }},
		slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	if err := NewClient(ln.Addr().String()).OpenPool(context.Background(), "p"); err == nil {
		t.Fatal("expected the fake's error")
	}
	if n.Load() != 0 {
		t.Fatal("failed mutation triggered OnChange")
	}
}
