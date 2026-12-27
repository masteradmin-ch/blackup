package notify

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

type Mail struct {
	Host      string
	Port      int
	TLS       string // "starttls" or "tls"
	User      string
	Password  string
	From      string
	To        []string
	TLSConfig *tls.Config // nil: system roots, ServerName = Host
	Hostname  string      // EHLO name; "" = os.Hostname()
}

func (m *Mail) Name() string { return "mail" }

var oneLine = strings.NewReplacer("\r", " ", "\n", " ")

// mailTimeout bounds a send whose context has no deadline.
const mailTimeout = 2 * time.Minute

func (m *Mail) tlsConfig() *tls.Config {
	if m.TLSConfig == nil {
		return &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}
	}
	c := m.TLSConfig.Clone()
	if c.ServerName == "" {
		c.ServerName = m.Host
	}
	return c
}

// Send delivers msg. It never sends anything, least of all the password,
// before the connection is encrypted. It ends when ctx ends.
func (m *Mail) Send(ctx context.Context, msg Message) (err error) {
	if m.TLS != "tls" && m.TLS != "starttls" {
		return fmt.Errorf("mail: unknown tls mode %q (use starttls or tls)", m.TLS)
	}
	defer func() {
		if err != nil {
			if ctx.Err() != nil {
				err = fmt.Errorf("mail: %w", ctx.Err())
				return
			}
			plainAuth := base64.StdEncoding.EncodeToString([]byte("\x00" + m.User + "\x00" + m.Password))
			err = scrub(err, m.Password, plainAuth)
		}
	}()
	addr := net.JoinHostPort(m.Host, strconv.Itoa(m.Port))
	d := &net.Dialer{Timeout: 20 * time.Second}
	var conn net.Conn
	if m.TLS == "tls" {
		conn, err = (&tls.Dialer{NetDialer: d, Config: m.tlsConfig()}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	// Every read and write ends at the deadline; a cancel closes the connection.
	dl, ok := ctx.Deadline()
	if !ok {
		dl = time.Now().Add(mailTimeout)
	}
	conn.SetDeadline(dl)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	name := m.Hostname
	if name == "" {
		name, _ = os.Hostname()
	}
	if err := c.Hello(name); err != nil {
		return err
	}
	if m.TLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the mail server does not offer STARTTLS; refusing to send without encryption")
		}
		if err := c.StartTLS(m.tlsConfig()); err != nil {
			return err
		}
	}
	if m.User != "" {
		if err := c.Auth(smtp.PlainAuth("", m.User, m.Password, m.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(m.From); err != nil {
		return err
	}
	for _, to := range m.To {
		if err := c.Rcpt(to); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(m.compose(msg, name))); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	c.Quit() // the server has accepted the message; a failed goodbye must not cause a resend
	return nil
}

func (m *Mail) compose(msg Message, host string) string {
	id := make([]byte, 8)
	rand.Read(id)
	at := msg.At
	if at.IsZero() {
		at = time.Now()
	}
	text := msg.Text
	if text == "" {
		text = oneLine.Replace(msg.Title)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\n", oneLine.Replace(m.From))
	fmt.Fprintf(&b, "To: %s\n", oneLine.Replace(strings.Join(m.To, ", ")))
	fmt.Fprintf(&b, "Subject: %s\n", mime.QEncoding.Encode("utf-8", "[blackup] "+oneLine.Replace(msg.Title)))
	fmt.Fprintf(&b, "Date: %s\n", at.Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@blackup>\n", hex.EncodeToString(id))
	b.WriteString("MIME-Version: 1.0\nContent-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: 8bit\n\n")
	b.WriteString(text + "\n\n-- \nblackup on " + host + "\n")
	return b.String()
}
