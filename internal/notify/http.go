package notify

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// errInsecureURL never names the URL: a Kuma push URL is a secret.
var errInsecureURL = errors.New("must be https:// (plain http:// only to this machine: localhost, 127.0.0.1, ::1)")

// secureURL accepts https, and http only to a loopback host: a topic, token
// or push URL must never cross the network in clear text (security review
// L1). The error never contains the URL.
func secureURL(u *url.URL) error {
	switch {
	case u.Host == "":
		return errInsecureURL
	case u.Scheme == "https":
		return nil
	case u.Scheme != "http":
		return errInsecureURL
	}
	h := u.Hostname()
	if ip := net.ParseIP(h); h == "localhost" || (ip != nil && ip.IsLoopback()) {
		return nil
	}
	return errInsecureURL
}

func client(c *http.Client) *http.Client {
	if c == nil {
		return defaultHTTP
	}
	return c
}

var defaultHTTP = &http.Client{Timeout: 30 * time.Second}

// maxServerText is how much of a server's answer reaches an error text.
const maxServerText = 200

// bodyWindow is how much of an answer is read before masking and cutting.
// It is larger than maxServerText, so a secret that the server echoes across
// the cut is masked before the text is shortened.
const bodyWindow = 4096

// serverText turns a body window into a short, safe error text: secrets are
// masked first, then the text is cut to maxServerText runes. If the window was
// full (the answer may go on), a secret may begin right at its end; any such
// partial secret is dropped.
func serverText(b []byte, secrets ...string) string {
	t := mask(string(b), secrets...)
	if len(b) >= bodyWindow {
		t = dropSecretPrefix(t, secrets...)
	}
	return capText(strings.ToValidUTF8(t, "?"))
}

// capText trims s and cuts it to maxServerText runes.
func capText(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxServerText {
		s = string([]rune(s)[:maxServerText]) + "…"
	}
	return s
}

// doHTTP sends req and fails on a non-2xx status. secrets are scrubbed from
// the error (see scrub).
func doHTTP(c *http.Client, req *http.Request, secrets ...string) error {
	resp, err := client(c).Do(req)
	if err != nil {
		return scrub(err, secrets...)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, bodyWindow))
	if resp.StatusCode/100 != 2 {
		return scrub(fmt.Errorf("%s: %s", resp.Status, serverText(b, secrets...)), secrets...)
	}
	return nil
}

// secretForms are the ways a server may echo a secret: as it is (exact) and
// URL-escaped (matched ignoring case, since percent-hex may be lower case).
func secretForms(secrets []string) (exact, escaped []string) {
	for _, s := range secrets {
		if s == "" {
			continue
		}
		exact = append(exact, s)
		for _, v := range []string{url.QueryEscape(s), url.PathEscape(s)} {
			if v != s {
				escaped = append(escaped, v)
			}
		}
	}
	return
}

// mask replaces every secret, also URL-escaped, with "***".
func mask(msg string, secrets ...string) string {
	exact, escaped := secretForms(secrets)
	for _, v := range exact {
		msg = strings.ReplaceAll(msg, v, "***")
	}
	for _, v := range escaped {
		msg = regexp.MustCompile("(?i)"+regexp.QuoteMeta(v)).ReplaceAllLiteralString(msg, "***")
	}
	return msg
}

// dropSecretPrefix removes the longest trailing part of msg that starts a
// secret (any form), for text that was cut and so may end inside one.
func dropSecretPrefix(msg string, secrets ...string) string {
	exact, escaped := secretForms(secrets)
	cut := 0
	check := func(v string, fold bool) {
		for k := min(len(v)-1, len(msg)); k > cut; k-- {
			tail, head := msg[len(msg)-k:], v[:k]
			if tail == head || (fold && strings.EqualFold(tail, head)) {
				cut = k
				return
			}
		}
	}
	for _, v := range exact {
		check(v, false)
	}
	for _, v := range escaped {
		check(v, true)
	}
	return msg[:len(msg)-cut]
}

// scrubbed is an error whose text had secrets removed. It still answers
// errors.Is for the original (context errors), but exposes nothing else.
type scrubbed struct {
	msg string
	err error
}

func (e *scrubbed) Error() string        { return e.msg }
func (e *scrubbed) Is(target error) bool { return errors.Is(e.err, target) }

// scrub makes err safe for logs and the status output: it drops the URL of a
// *url.Error (it holds the topic or the push token) and replaces every
// secret, also URL-escaped, with "***".
func scrub(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	orig := err
	var ue *url.Error
	if errors.As(err, &ue) {
		err = fmt.Errorf("%s request failed: %w", ue.Op, ue.Err)
	}
	msg := err.Error()
	msg = mask(msg, secrets...)
	if msg == orig.Error() {
		return orig
	}
	return &scrubbed{msg: msg, err: err}
}
