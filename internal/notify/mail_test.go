package notify

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type smtpLog struct {
	mu       sync.Mutex
	authUser string
	authPass string
	plainPw  bool // a password arrived before TLS
	from     string
	rcpt     []string
	data     string
}

func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// fakeSMTP serves one session. mode: "starttls", "tls", "plain" (no STARTTLS offered)
// or "authfail" (like starttls, but AUTH is refused with a reply that echoes the password).
func fakeSMTP(t *testing.T, mode string) (port int, roots *x509.CertPool, log *smtpLog) {
	t.Helper()
	cert, roots := testCert(t)
	tcfg := &tls.Config{Certificates: []tls.Certificate{cert}}
	var ln net.Listener
	var err error
	if mode == "tls" {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", tcfg)
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	log = &smtpLog{}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		secure := mode == "tls"
		r, w := bufio.NewReader(conn), conn
		say := func(s string) { w.Write([]byte(s + "\r\n")) }
		say("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.TrimRight(line, "\r\n")
			up := strings.ToUpper(cmd)
			switch {
			case strings.HasPrefix(up, "EHLO"):
				ext := []string{"250-fake"}
				if (mode == "starttls" || mode == "authfail") && !secure {
					ext = append(ext, "250-STARTTLS")
				}
				ext = append(ext, "250-AUTH PLAIN", "250 HELP") // no 8BITMIME: MAIL FROM stays bare
				say(strings.Join(ext, "\r\n"))
			case up == "STARTTLS":
				say("220 go ahead")
				tc := tls.Server(conn, tcfg)
				if tc.Handshake() != nil {
					return
				}
				conn, w, r, secure = tc, tc, bufio.NewReader(tc), true
			case strings.HasPrefix(up, "AUTH PLAIN"):
				b, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(cmd[len("AUTH PLAIN"):]))
				parts := strings.Split(string(b), "\x00")
				log.mu.Lock()
				log.authUser, log.authPass, log.plainPw = parts[1], parts[2], !secure
				log.mu.Unlock()
				if mode == "authfail" {
					say("535 rejected credentials " + parts[2] + " " + strings.TrimSpace(cmd[len("AUTH PLAIN"):]))
					continue
				}
				say("235 ok")
			case strings.HasPrefix(up, "MAIL FROM:"):
				log.mu.Lock()
				log.from = cmd[len("MAIL FROM:"):]
				log.mu.Unlock()
				say("250 ok")
			case strings.HasPrefix(up, "RCPT TO:"):
				log.mu.Lock()
				log.rcpt = append(log.rcpt, cmd[len("RCPT TO:"):])
				log.mu.Unlock()
				say("250 ok")
			case up == "DATA":
				say("354 go")
				var sb strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					sb.WriteString(l)
				}
				log.mu.Lock()
				log.data = sb.String()
				log.mu.Unlock()
				say("250 queued")
			case up == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, roots, log
}

func testMail(port int, roots *x509.CertPool, mode string) *Mail {
	return &Mail{Host: "127.0.0.1", Port: port, TLS: mode, User: "blackup@example.org", Password: "pw-secret",
		From: "blackup@example.org", To: []string{"alerts@example.org"}, TLSConfig: &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"}}
}

func TestMailStartTLSAuthAndContent(t *testing.T) {
	port, roots, log := fakeSMTP(t, "starttls")
	m := testMail(port, roots, "starttls")
	if err := m.Send(context.Background(), Message{Kind: KindAlarm, Title: "Backup of Pröjekt is failing", Text: "since 2026-10-09: timed out"}); err != nil {
		t.Fatal(err)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if log.authUser != "blackup@example.org" || log.authPass != "pw-secret" || log.plainPw || log.from != "<blackup@example.org>" ||
		len(log.rcpt) != 1 || log.rcpt[0] != "<alerts@example.org>" {
		t.Fatalf("%+v", log)
	}
	for _, want := range []string{"Subject: =?utf-8?q?[blackup]_Backup_of_Pr=C3=B6jekt_is_failing?=", "To: alerts@example.org",
		"Content-Type: text/plain; charset=utf-8", "since 2026-10-09: timed out", "-- \r\nblackup"} {
		if !strings.Contains(log.data, want) {
			t.Errorf("lacks %q:\n%s", want, log.data)
		}
	}
	if strings.Contains(strings.ReplaceAll(log.data, "\r\n", ""), "\n") {
		t.Fatal("bare LF in message")
	}
}

func TestMailImplicitTLS(t *testing.T) {
	port, roots, log := fakeSMTP(t, "tls")
	if err := testMail(port, roots, "tls").Send(context.Background(), Message{Kind: KindTest, Title: "test"}); err != nil {
		t.Fatal(err)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if log.authPass != "pw-secret" || log.plainPw {
		t.Fatalf("%+v", log)
	}
}

func TestMailRefusesWithoutStartTLS(t *testing.T) {
	port, roots, log := fakeSMTP(t, "plain")
	err := testMail(port, roots, "starttls").Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatal(err)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if log.authPass != "" || log.data != "" {
		t.Fatalf("sent without TLS: %+v", log)
	}
}

func TestMailTitleCannotInjectHeaders(t *testing.T) {
	port, roots, log := fakeSMTP(t, "starttls")
	if err := testMail(port, roots, "starttls").Send(context.Background(), Message{Kind: KindAlarm, Title: "x\r\nBcc: evil@example.org"}); err != nil {
		t.Fatal(err)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	for _, l := range strings.Split(log.data, "\r\n") {
		if strings.HasPrefix(l, "Bcc:") {
			t.Fatal("header injected")
		}
	}
}

func TestMailErrorsHidePassword(t *testing.T) {
	port, roots, _ := fakeSMTP(t, "authfail")
	err := testMail(port, roots, "starttls").Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "535") {
		t.Fatal(err)
	}
	plain := base64.StdEncoding.EncodeToString([]byte("\x00blackup@example.org\x00pw-secret"))
	if strings.Contains(err.Error(), "pw-secret") || strings.Contains(err.Error(), plain) {
		t.Fatal("password leaked:", err)
	}
}

func TestMailRejectsUnknownTLSMode(t *testing.T) {
	port, roots, log := fakeSMTP(t, "starttls")
	err := testMail(port, roots, "").Send(context.Background(), Message{Kind: KindTest, Title: "t"})
	if err == nil {
		t.Fatal("sent without a TLS mode")
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if log.authPass != "" || log.data != "" {
		t.Fatalf("%+v", log)
	}
}

// silentServer accepts connections and never answers.
func silentServer(t *testing.T) (port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	})
	return ln.Addr().(*net.TCPAddr).Port
}

func TestMailHonorsContextDeadline(t *testing.T) {
	port := silentServer(t)
	for _, mode := range []string{"starttls", "tls"} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		start := time.Now()
		err := testMail(port, nil, mode).Send(ctx, Message{Kind: KindTest, Title: "t"})
		cancel()
		if err == nil || time.Since(start) > 5*time.Second {
			t.Fatalf("%s: %v after %v", mode, err, time.Since(start))
		}
	}
}

func TestMailHonorsCancelWithoutDeadline(t *testing.T) {
	port := silentServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	err := testMail(port, nil, "starttls").Send(ctx, Message{Kind: KindTest, Title: "t"})
	if err == nil || !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}

// A TLSConfig without ServerName works for STARTTLS as it does for implicit TLS.
func TestMailDefaultsServerNameAndKeepsTLSConfig(t *testing.T) {
	for _, mode := range []string{"starttls", "tls"} {
		port, roots, _ := fakeSMTP(t, mode)
		m := testMail(port, roots, mode)
		cfg := &tls.Config{RootCAs: roots}
		m.TLSConfig = cfg
		if err := m.Send(context.Background(), Message{Kind: KindTest, Title: "t"}); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if cfg.ServerName != "" {
			t.Fatalf("%s: the injected config was modified", mode)
		}
	}
}
