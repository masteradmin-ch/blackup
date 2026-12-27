package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// Ntfy publishes to an ntfy server. On the public server the topic is the
// only protection, so the message carries no details (spec §6.2, F24).
type Ntfy struct {
	URL   string
	Topic string
	Token string
	HTTP  *http.Client
}

func (n *Ntfy) Name() string { return "ntfy" }

func ntfyLook(k Kind) (int, string) {
	switch k {
	case KindAlarm:
		return 4, "warning"
	case KindRecovery:
		return 3, "white_check_mark"
	}
	return 3, "information_source"
}

// ntfyMessage is the body: the title and the time (UTC, minute precision) for
// alarm, recovery and hint, never Text (it may hold file names). A test keeps
// its text.
func ntfyMessage(m Message) string {
	if m.Kind == KindTest {
		if m.Text != "" {
			return m.Text
		}
		return m.Title
	}
	if m.At.IsZero() {
		return m.Title
	}
	return m.Title + "\n" + m.At.UTC().Format("2006-01-02 15:04") + " UTC"
}

func (n *Ntfy) Send(ctx context.Context, m Message) error {
	prio, tag := ntfyLook(m.Kind)
	body, _ := json.Marshal(map[string]any{"topic": n.Topic, "title": m.Title, "message": ntfyMessage(m), "priority": prio, "tags": []string{tag}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(n.URL, "/")+"/", bytes.NewReader(body))
	if err != nil {
		return errors.New("ntfy: the url is invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	if n.Token != "" {
		req.Header.Set("Authorization", "Bearer "+n.Token)
	}
	return doHTTP(n.HTTP, req, n.Topic, n.Token)
}
