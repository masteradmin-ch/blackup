package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pause"
)

func TestPauseRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := pause.Open(filepath.Join(t.TempDir(), "pause.json"), time.Now, slog.New(slog.DiscardHandler))
	changed, onChange := 0, 0
	srv := httptest.NewServer(NewServer(Services{Pool: &fakeService{}, OnChange: func() { onChange++ },
		Pause: pause.Service{Store: store, Changed: func(context.Context) { changed++ }}}, slog.New(slog.DiscardHandler)).Handler())
	defer srv.Close()
	c := &Client{hc: &http.Client{Transport: toServer(srv.Listener.Addr().String())}}

	end := time.Now().Add(time.Hour).Round(0)
	first, err := c.Pause(ctx, &end)
	if err != nil || !first.Paused || first.Until == nil || !first.Until.Equal(end) || first.Since == nil {
		t.Fatalf("%+v %v", first, err)
	}
	again, err := c.Pause(ctx, &end)
	if err != nil || !again.Paused || !again.Since.Equal(*first.Since) || !again.Until.Equal(end) {
		t.Fatalf("again: %+v %v", again, err)
	}
	if v, err := c.Pause(ctx, nil); err != nil || !v.Paused || v.Until != nil {
		t.Fatalf("without end: %+v %v", v, err)
	}
	past := time.Now().Add(-time.Minute)
	if _, err := c.Pause(ctx, &past); model.KindOf(err) != model.KindUsage || !store.Active() {
		t.Fatalf("past end: %v", err)
	}
	for range 2 {
		if v, err := c.Resume(ctx); err != nil || v.Paused || v.Since != nil || v.Until != nil {
			t.Fatalf("resume: %+v %v", v, err)
		}
	}
	if changed != 5 || onChange != 5 {
		t.Fatalf("changed %d, OnChange %d, want one each per successful call", changed, onChange)
	}
}

// A bare POST, as with curl, pauses without end.
func TestPauseEmptyBody(t *testing.T) {
	store := pause.Open(filepath.Join(t.TempDir(), "pause.json"), time.Now, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(NewServer(Services{Pool: &fakeService{},
		Pause: pause.Service{Store: store, Changed: func(context.Context) {}}}, slog.New(slog.DiscardHandler)).Handler())
	defer srv.Close()
	for body, want := range map[string]int{"": http.StatusOK, "{": http.StatusBadRequest} {
		resp, err := http.Post(srv.URL+"/v1/pause", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("body %q: %d", body, resp.StatusCode)
		}
	}
	if v := store.View(); !v.Paused || v.Until != nil {
		t.Fatalf("%+v", v)
	}
}

func TestPauseUnavailable(t *testing.T) {
	c := startServer(t, &fakeService{})
	if _, err := c.Pause(context.Background(), nil); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("pause: %v", err)
	}
	if _, err := c.Resume(context.Background()); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("resume: %v", err)
	}
}
