package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// Kuma pushes this device's overall state to an Uptime Kuma push monitor
// (spec §6.3): up while no alarm is unresolved, else down with its title.
type Kuma struct {
	PushURL string
	HTTP    *http.Client
}

// secrets are the parts of the push URL that must never reach an error: the
// whole URL and its token (last path segment).
func (k *Kuma) secrets(u *url.URL) []string {
	s := []string{k.PushURL}
	if u != nil {
		if tok := path.Base(u.Path); tok != "." && tok != "/" {
			s = append(s, tok)
		}
	}
	return s
}

// CheckPushURL checks a push URL as Push would use it; the error never
// contains the URL.
func CheckPushURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("the kuma push url is invalid")
	}
	if err := secureURL(u); err != nil {
		return fmt.Errorf("the kuma push url %w", err)
	}
	return nil
}

func (k *Kuma) Push(ctx context.Context, up bool, msg string) error {
	u, err := url.Parse(k.PushURL)
	if err != nil {
		return errors.New("kuma: the push url is invalid") // err would hold the URL
	}
	if err := secureURL(u); err != nil {
		return fmt.Errorf("kuma: the push url %w", err)
	}
	secrets := k.secrets(u)
	q := u.Query()
	status := "down"
	if up {
		status = "up"
	}
	q.Set("status", status)
	q.Set("msg", msg)
	q.Set("ping", "")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return errors.New("kuma: the push url is invalid")
	}
	resp, err := client(k.HTTP).Do(req)
	if err != nil {
		return scrub(err, secrets...)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, bodyWindow))
	// Uptime Kuma explains a refusal in JSON, also with a 404.
	var v struct {
		OK  bool   `json:"ok"`
		Msg string `json:"msg"`
	}
	parsed := json.Unmarshal(b, &v) == nil
	reason := ""
	if parsed && !v.OK {
		reason = capText(mask(strings.ToValidUTF8(v.Msg, "?"), secrets...))
	}
	switch {
	case resp.StatusCode/100 != 2 && reason != "":
		return scrub(errors.New(resp.Status+": "+reason), secrets...)
	case resp.StatusCode/100 != 2:
		return scrub(errors.New(resp.Status), secrets...)
	case parsed && !v.OK:
		return scrub(errors.New("kuma: "+reason), secrets...)
	}
	return nil
}
