package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestKumaPush(t *testing.T) {
	var q string
	ok := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.RawQuery
		if ok {
			w.Write([]byte(`{"ok":true}`))
		} else {
			w.Write([]byte(`{"ok":false,"msg":"Monitor not found or not active."}`))
		}
	}))
	defer srv.Close()
	k := &Kuma{PushURL: srv.URL + "/api/push/TOKEN?status=up&msg=OK&ping="}
	if err := k.Push(context.Background(), false, "Backup of p is failing"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, "status=down") || !strings.Contains(q, "msg=Backup+of+p+is+failing") || strings.Count(q, "status=") != 1 {
		t.Fatal(q)
	}
	ok = false
	if err := k.Push(context.Background(), true, "OK"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal(err)
	}
}

func TestKumaRefusesPlainHTTPToOtherHosts(t *testing.T) {
	err := (&Kuma{PushURL: "http://kuma.example.org/api/push/SECRETTOKEN"}).Push(context.Background(), true, "OK")
	if err == nil || !strings.Contains(err.Error(), "https") || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatalf("%v", err)
	}
}

func TestKumaErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", http.StatusBadGateway) }))
	defer srv.Close()
	if err := (&Kuma{PushURL: srv.URL + "/api/push/TOKEN"}).Push(context.Background(), true, "OK"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatal(err)
	}
}

func TestKumaErrorHidesToken(t *testing.T) {
	err := (&Kuma{PushURL: "http://127.0.0.1:1/api/push/SECRETTOKEN"}).Push(context.Background(), true, "OK")
	if err == nil || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	// an invalid URL: url.Parse puts the URL into its error
	err = (&Kuma{PushURL: "http://[::1/api/push/SECRETTOKEN"}).Push(context.Background(), true, "OK")
	if err == nil || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	// the server echoes the token into its answer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":false,"msg":"no monitor for SECRETTOKEN"}`))
	}))
	defer srv.Close()
	err = (&Kuma{PushURL: srv.URL + "/api/push/SECRETTOKEN"}).Push(context.Background(), true, "OK")
	if err == nil || !strings.Contains(err.Error(), "no monitor") || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
}

func TestKumaHonorsContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := (&Kuma{PushURL: srv.URL + "/api/push/T"}).Push(ctx, true, "OK")
	if err == nil || time.Since(start) > 5*time.Second || strings.Contains(err.Error(), "/api/push") {
		t.Fatal(err, time.Since(start))
	}
}

// Uptime Kuma answers an unknown monitor with 404 and a JSON reason.
func TestKumaReasonFromJSONWithErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"ok":false,"msg":"Monitor not found or not active."}`))
	}))
	defer srv.Close()
	err := (&Kuma{PushURL: srv.URL + "/api/push/TOKEN"}).Push(context.Background(), true, "OK")
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "Monitor not found") {
		t.Fatal(err)
	}
}

func TestKumaReasonIsCappedAndMasked(t *testing.T) {
	const token = "SECRETTOKEN12345"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":false,"msg":"` + strings.Repeat("y", 190) + token + strings.Repeat("z", 1000) + `"}`))
	}))
	defer srv.Close()
	err := (&Kuma{PushURL: srv.URL + "/api/push/" + token}).Push(context.Background(), true, "OK")
	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(err.Error(), "SECRET") || len(err.Error()) > maxServerText+30 {
		t.Fatalf("%d: %v", len(err.Error()), err)
	}
}
