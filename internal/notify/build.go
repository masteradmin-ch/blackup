package notify

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
)

// maxSecret bounds a secret file: a topic, token, password or push URL is
// short.
const maxSecret = 64 << 10

// ReadSecret reads a secret file that only its owner may read: a regular
// file (no FIFO or device) of at most maxSecret bytes.
func ReadSecret(path string) ([]byte, error) {
	// O_NONBLOCK: opening a FIFO without a writer would block; the fstat
	// below then refuses everything but a regular file.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// check and read the same file, so it cannot be swapped in between
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by others; run chmod 600 %s", path, path)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSecret+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSecret {
		return nil, fmt.Errorf("%s is too large for a secret (more than %d bytes)", path, maxSecret)
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return nil, errors.New(path + " is empty")
	}
	return []byte(s), nil
}

// Build creates the enabled channels. A channel whose secret cannot be read
// is left out and reported in problems (channel name -> reason).
func Build(c Config, read func(string) ([]byte, error), httpc *http.Client, mailTLS *tls.Config) ([]Route, *Kuma, map[string]string) {
	var routes []Route
	problems := map[string]string{}
	if n := c.Ntfy; n.Enabled {
		topic, err := read(n.TopicFile)
		var token []byte
		if err == nil && n.TokenFile != "" {
			token, err = read(n.TokenFile)
		}
		if err != nil {
			problems["ntfy"] = err.Error()
		} else {
			routes = append(routes, Route{Channel: &Ntfy{URL: n.URL, Topic: string(topic), Token: string(token), HTTP: httpc}, Kinds: n.Events})
		}
	}
	if m := c.Mail; m.Enabled {
		var pw []byte
		var err error
		if m.PasswordFile != "" {
			pw, err = read(m.PasswordFile)
		}
		if err != nil {
			problems["mail"] = err.Error()
		} else {
			routes = append(routes, Route{Channel: &Mail{Host: m.Host, Port: m.Port, TLS: m.TLS, User: m.User, Password: string(pw),
				From: m.From, To: m.To, TLSConfig: mailTLS}, Kinds: m.Events})
		}
	}
	var kuma *Kuma
	if k := c.Kuma; k.Enabled {
		u, err := read(k.PushURLFile)
		if err == nil {
			err = CheckPushURL(string(u))
		}
		if err != nil {
			problems["kuma"] = err.Error()
		} else {
			kuma = &Kuma{PushURL: string(u), HTTP: httpc}
		}
	}
	return routes, kuma, problems
}
