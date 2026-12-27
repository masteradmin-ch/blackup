package testnet

import (
	"bufio"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	return ln.Addr().String()
}

func roundTrip(addr, msg string) (string, error) {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(c, msg+"\n"); err != nil {
		return "", err
	}
	return bufio.NewReader(c).ReadString('\n')
}

func TestProxyForwards(t *testing.T) {
	p, err := NewProxy(echoServer(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := roundTrip(p.Addr(), "hallo")
	if err != nil || got != "hallo\n" {
		t.Fatalf("got %q err %v", got, err)
	}
	if p.Bytes() < 12 {
		t.Fatalf("bytes = %d", p.Bytes())
	}
}

func TestProxyCutBreaksExistingAndNewConnections(t *testing.T) {
	p, _ := NewProxy(echoServer(t))
	defer p.Close()
	c, _ := net.Dial("tcp", p.Addr())
	defer c.Close()
	io.WriteString(c, "x\n")
	bufio.NewReader(c).ReadString('\n')

	p.Cut()
	c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("existing connection survived Cut")
	}
	if _, err := roundTrip(p.Addr(), "y"); err == nil {
		t.Fatal("new connection worked while cut")
	}
	p.Restore()
	if got, err := roundTrip(p.Addr(), "z"); err != nil || got != "z\n" {
		t.Fatalf("after restore: %q %v", got, err)
	}
}

func TestProxyRateLimit(t *testing.T) {
	p, _ := NewProxy(echoServer(t))
	defer p.Close()
	p.SetRate(20_000) // 20 kB/s
	c, _ := net.Dial("tcp", p.Addr())
	defer c.Close()
	payload := make([]byte, 40_000)
	start := time.Now()
	go c.Write(payload)
	io.ReadFull(c, make([]byte, len(payload)))
	if d := time.Since(start); d < time.Second {
		t.Fatalf("40kB at 20kB/s took only %v", d)
	}
}

func TestProxyDrainsTrackedConnsOnDialFailure(t *testing.T) {
	// Find an address nobody listens on: bind, then close, so dials to it
	// are refused (rather than possibly picked up by an unrelated process).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := ln.Addr().String()
	ln.Close()

	p, err := NewProxy(closedAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	for i := 0; i < 5; i++ {
		c, err := net.DialTimeout("tcp", p.Addr(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}

	deadline := time.Now().Add(2 * time.Second)
	for p.connCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("tracked connections did not drain: %d", p.connCount())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestProxyCloseWaitsForGoroutinesAndRefusesNewConns(t *testing.T) {
	p, err := NewProxy(echoServer(t))
	if err != nil {
		t.Fatal(err)
	}

	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// Make sure the connection is actually proxied before closing, so the
	// handle/pipe goroutines are live when Close runs.
	if _, err := io.WriteString(c, "warm\n"); err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := bufio.NewReader(c).ReadString('\n'); err != nil {
		t.Fatal(err)
	}

	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if n := p.connCount(); n != 0 {
		t.Fatalf("connections still tracked after Close: %d", n)
	}
	if _, err := net.DialTimeout("tcp", p.Addr(), time.Second); err == nil {
		t.Fatal("connect succeeded after Close")
	}
}

func TestProxyCloseDuringConnectStormDoesNotPanic(t *testing.T) {
	for round := 0; round < 5; round++ {
		p, err := NewProxy(echoServer(t))
		if err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		stop := make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				c, err := net.DialTimeout("tcp", p.Addr(), 200*time.Millisecond)
				if err == nil {
					c.Close()
				}
			}
		}()

		// Let the hammering goroutine race Accept() for a moment before
		// Close() starts flipping `closed` under the lock.
		time.Sleep(2 * time.Millisecond)
		if err := p.Close(); err != nil {
			t.Fatalf("round %d: Close: %v", round, err)
		}
		close(stop)
		wg.Wait()
	}
}

func TestFlapEndsRestored(t *testing.T) {
	a, _ := NewProxy(echoServer(t))
	b, _ := NewProxy(echoServer(t))
	defer a.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	Flap(ctx, Link{AB: a, BA: b}, 20*time.Millisecond, 20*time.Millisecond)
	if _, err := roundTrip(a.Addr(), "ok"); err != nil {
		t.Fatalf("link not restored after Flap: %v", err)
	}
}
