package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// watchHeartbeat is how often an idle watch stream gets a comment line, so a
// client can tell a live daemon from a dead connection (Phase-4 spec §4.1).
var watchHeartbeat = 15 * time.Second

// watchWriteStall bounds one write to a watcher: a client that stops reading
// must not keep the handler waiting forever (at shutdown, httpSrv.Close
// after apiShutdownTimeout is the backstop).
var watchWriteStall = 30 * time.Second

// watch serves GET /v1/watch as server-sent events until the client goes,
// the subscription ends (daemon shutdown) or a write fails.
func (s *Server) watch(w http.ResponseWriter, r *http.Request) {
	if err := need(s.svc.Watch, "watch"); err != nil {
		s.writeErr(w, r, err)
		return
	}
	sub, err := s.svc.Watch.Subscribe()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer sub.Close()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if rc.Flush() != nil {
		return
	}
	beat := time.NewTicker(watchHeartbeat)
	defer beat.Stop()
	warned := false
	write := func(text string) bool {
		if err := rc.SetWriteDeadline(time.Now().Add(watchWriteStall)); err != nil && !warned {
			warned = true
			s.log.Warn("watch stream without stall guard: cannot set a write deadline", "err", err)
		}
		if _, err := io.WriteString(w, text); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			if !write(": ping\n\n") {
				return
			}
		case _, open := <-sub.Ready():
			if !open {
				return
			}
			ev, ok := sub.Take()
			if !ok { // a wake-up left from an event already taken
				continue
			}
			b, err := json.Marshal(ev)
			if err != nil {
				s.log.Error("cannot encode a watch event", "err", err)
				return
			}
			if !write("event: change\ndata: " + string(b) + "\n\n") {
				return
			}
		}
	}
}

// Watch follows GET /v1/watch and calls fn for every event, in order. It
// returns ctx.Err() when ctx ends, fn's error when fn fails, the daemon's
// typed error when it refuses (e.g. too many watchers), and an error
// wrapping ErrUnreachable when the daemon cannot be reached or the stream
// ends (daemon shutdown).
func (c *Client) Watch(ctx context.Context, fn func(model.WatchEvent) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://blackup/v1/watch", nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return errorOf(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	var event, data string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if event == "change" && data != "" {
				var ev model.WatchEvent
				if err := json.Unmarshal([]byte(data), &ev); err != nil {
					return fmt.Errorf("%w: invalid watch event: %v", ErrUnreachable, err)
				}
				if err := fn(ev); err != nil {
					return err
				}
			}
			event, data = "", ""
		case strings.HasPrefix(line, ":"): // heartbeat
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data += strings.TrimPrefix(line, "data: ")
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w: the watch stream ended (%v)", ErrUnreachable, sc.Err())
}
