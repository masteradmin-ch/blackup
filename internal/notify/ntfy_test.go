package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNtfyPublishesJSON(t *testing.T) {
	var got map[string]any
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	n := &Ntfy{URL: srv.URL, Topic: "blackup-SECRET", Token: "tk"}
	at := time.Date(2026, 10, 9, 12, 34, 56, 0, time.FixedZone("CEST", 2*3600))
	if err := n.Send(context.Background(), Message{Kind: KindAlarm, Title: "Backup of p is failing", Text: "since …", At: at}); err != nil {
		t.Fatal(err)
	}
	if path != "/" || auth != "Bearer tk" || got["topic"] != "blackup-SECRET" || got["title"] != "Backup of p is failing" ||
		got["message"] != "Backup of p is failing\n2026-10-09 10:34 UTC" || got["priority"] != float64(4) || got["tags"].([]any)[0] != "warning" {
		t.Fatalf("%s %s %v", path, auth, got)
	}
	n.Send(context.Background(), Message{Kind: KindRecovery, Title: "Resolved: x", At: at})
	if got["priority"] != float64(3) || got["message"] != "Resolved: x\n2026-10-09 10:34 UTC" || got["tags"].([]any)[0] != "white_check_mark" {
		t.Fatalf("%v", got)
	}
	n.Send(context.Background(), Message{Kind: KindHint, Title: "Hint", At: at})
	if got["priority"] != float64(3) || got["tags"].([]any)[0] != "information_source" {
		t.Fatalf("%v", got)
	}
}

// F24 (spec §6.2): the public ntfy server never gets file names, which live in Text.
func TestNtfyOmitsTextExceptForTest(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	n := &Ntfy{URL: srv.URL, Topic: "topic-abc"}
	for _, k := range []Kind{KindAlarm, KindRecovery, KindHint} {
		if err := n.Send(context.Background(), Message{Kind: k, Title: "T", Text: "secret-file-name.txt failed", At: time.Date(2026, 10, 9, 8, 5, 0, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got["message"].(string), "secret-file-name") || got["message"] != "T\n2026-10-09 08:05 UTC" {
			t.Fatalf("%s: %v", k, got)
		}
	}
	// no time known: just the title
	n.Send(context.Background(), Message{Kind: KindAlarm, Title: "T", Text: "x"})
	if got["message"] != "T" {
		t.Fatalf("%v", got)
	}
	n.Send(context.Background(), Message{Kind: KindTest, Title: "T", Text: "channel works"})
	if got["message"] != "channel works" {
		t.Fatalf("%v", got)
	}
	n.Send(context.Background(), Message{Kind: KindTest, Title: "Only title"})
	if got["message"] != "Only title" {
		t.Fatalf("%v", got)
	}
}

func TestNtfyErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "limit reached", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	err := (&Ntfy{URL: srv.URL, Topic: "topic-abc"}).Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "limit reached") {
		t.Fatal(err)
	}
}

func TestNtfyErrorsHideSecrets(t *testing.T) {
	const topic, token = "blackup-TOPICSECRET", "TOKENSECRET"
	// the server echoes the request into its error body
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad topic "+topic+" token "+token, http.StatusForbidden)
	}))
	defer srv.Close()
	err := (&Ntfy{URL: srv.URL, Topic: topic, Token: token}).Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "TOPICSECRET") || strings.Contains(err.Error(), token) {
		t.Fatal(err)
	}
	// a transport error carries the URL in *url.Error
	err = (&Ntfy{URL: "http://127.0.0.1:1/TOPICSECRET", Topic: topic, Token: token}).Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil || strings.Contains(err.Error(), "TOPICSECRET") || strings.Contains(err.Error(), token) {
		t.Fatal(err)
	}
	// an invalid URL
	err = (&Ntfy{URL: "http://[::1/TOPICSECRET", Topic: topic}).Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil || strings.Contains(err.Error(), "TOPICSECRET") {
		t.Fatal(err)
	}
}

func TestNtfyHonorsContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := (&Ntfy{URL: srv.URL, Topic: "topic-abc"}).Send(ctx, Message{Kind: KindTest, Title: "t"})
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

// The server echoes the topic across the 200 character cut of its answer: no
// part of it may reach the error, and a multi-byte character is not split.
func TestNtfyErrorMasksSecretBeforeCutting(t *testing.T) {
	const topic = "blackup-ABCDEFGHIJKLMNOPQRSTUVWX"
	for _, pad := range []string{strings.Repeat("x", 185), strings.Repeat("ä", 185), strings.Repeat("x", 199), strings.Repeat("x", 150)} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, pad+" "+topic+" and more text", http.StatusForbidden)
		}))
		err := (&Ntfy{URL: srv.URL, Topic: topic}).Send(context.Background(), Message{Kind: KindTest, Title: "t"})
		srv.Close()
		if err == nil || strings.Contains(err.Error(), "blackup-") || strings.Contains(err.Error(), "ABCDEF") || !utf8.ValidString(err.Error()) {
			t.Fatalf("%.30s…: %q", pad, err)
		}
		if n := utf8.RuneCountInString(strings.TrimPrefix(err.Error(), "403 Forbidden: ")); n > maxServerText+1 {
			t.Fatalf("answer not cut: %d runes", n)
		}
	}
}

// The window of the answer that is read ends inside the topic: the part of the
// topic before the edge must not remain.
func TestNtfyErrorDropsSecretPrefixAtWindowEdge(t *testing.T) {
	const topic = "Qz9-WXYZ-ABCDEFGHIJKLMNOPQRSTUV"
	for _, in := range []int{1, 6, len(topic) - 1} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(strings.Repeat(" ", bodyWindow-in) + topic + " end"))
		}))
		err := (&Ntfy{URL: srv.URL, Topic: topic}).Send(context.Background(), Message{Kind: KindTest, Title: "t"})
		srv.Close()
		if err == nil || strings.Contains(err.Error(), topic[:in]) {
			t.Fatalf("%d bytes of the topic inside the window: %q", in, err)
		}
	}
}

func TestMaskCatchesLowerCasePercentHex(t *testing.T) {
	const topic = "t/ABCDEF"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unknown topic t%2fABCDEF", http.StatusNotFound)
	}))
	defer srv.Close()
	err := (&Ntfy{URL: srv.URL, Topic: topic}).Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil || strings.Contains(err.Error(), "ABCDEF") || !strings.Contains(err.Error(), "unknown topic") {
		t.Fatal(err)
	}
}
