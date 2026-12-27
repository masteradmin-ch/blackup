// Package testnet provides network fault injection for integration tests.
package testnet

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Proxy forwards TCP connections to target and can cut or throttle them.
type Proxy struct {
	ln     net.Listener
	target string

	wg sync.WaitGroup

	mu     sync.Mutex
	up     bool
	closed bool
	rate   int64
	conns  map[net.Conn]struct{}
	bytes  atomic.Int64
}

// NewProxy listens on 127.0.0.1:0 and forwards accepted connections to target.
func NewProxy(target string) (*Proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &Proxy{ln: ln, target: target, up: true, conns: map[net.Conn]struct{}{}}
	go p.serve()
	return p, nil
}

// Addr returns the proxy's listen address.
func (p *Proxy) Addr() string { return p.ln.Addr().String() }

// Bytes returns the total number of bytes forwarded through the proxy.
func (p *Proxy) Bytes() int64 { return p.bytes.Load() }

// Close cuts all connections, stops the listener and waits for all
// in-flight handle/pipe goroutines to exit before returning.
func (p *Proxy) Close() error {
	p.Cut()
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	err := p.ln.Close()
	p.wg.Wait()
	return err
}

// Cut closes all current connections and refuses new ones until Restore.
func (p *Proxy) Cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.up = false
	for c := range p.conns {
		c.Close()
	}
	clear(p.conns)
}

// Restore allows new connections again after Cut.
func (p *Proxy) Restore() {
	p.mu.Lock()
	p.up = true
	p.mu.Unlock()
}

// SetRate limits each direction of each connection to bytesPerSec (0 = unlimited).
func (p *Proxy) SetRate(bytesPerSec int64) {
	p.mu.Lock()
	p.rate = bytesPerSec
	p.mu.Unlock()
}

func (p *Proxy) currentRate() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rate
}

func (p *Proxy) track(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.up {
		return false
	}
	p.conns[c] = struct{}{}
	return true
}

func (p *Proxy) untrack(conns ...net.Conn) {
	p.mu.Lock()
	for _, c := range conns {
		delete(p.conns, c)
	}
	p.mu.Unlock()
}

// connCount returns the number of connections currently tracked by the
// proxy. It exists for tests that need to observe that connections are
// cleaned up after they end.
func (p *Proxy) connCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.conns)
}

func (p *Proxy) serve() {
	for {
		in, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			in.Close()
			continue
		}
		p.wg.Add(1)
		p.mu.Unlock()
		go func() {
			defer p.wg.Done()
			p.handle(in)
		}()
	}
}

func (p *Proxy) handle(in net.Conn) {
	if !p.track(in) {
		in.Close()
		return
	}
	out, err := net.DialTimeout("tcp", p.target, 5*time.Second)
	if err != nil || !p.track(out) {
		p.untrack(in)
		in.Close()
		if out != nil {
			out.Close()
		}
		return
	}
	done := make(chan struct{}, 2)
	go func() { p.pipe(out, in); done <- struct{}{} }()
	go func() { p.pipe(in, out); done <- struct{}{} }()
	<-done // one direction ended: force-close both ends
	in.Close()
	out.Close()
	<-done // wait for the other pipe goroutine to observe the close and exit
	p.untrack(in, out)
}

func (p *Proxy) pipe(dst io.Writer, src io.Reader) {
	buf := make([]byte, 16*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if r := p.currentRate(); r > 0 {
				time.Sleep(time.Duration(float64(n) / float64(r) * float64(time.Second)))
			}
			// Count before writing: once dst.Write returns, the peer on the
			// other end of dst can already read the bytes and (in tests)
			// observe Bytes() before this goroutine gets to update it,
			// making the count appear short.
			p.bytes.Add(int64(n))
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// Link is the pair of proxies between two nodes (one per dialing direction).
type Link struct{ AB, BA *Proxy }

func (l Link) Cut()              { l.AB.Cut(); l.BA.Cut() }
func (l Link) Restore()          { l.AB.Restore(); l.BA.Restore() }
func (l Link) SetRate(bps int64) { l.AB.SetRate(bps); l.BA.SetRate(bps) }

// Flap alternates the link between down and up until ctx ends, then restores it.
func Flap(ctx context.Context, l Link, down, up time.Duration) {
	defer l.Restore()
	for {
		l.Cut()
		select {
		case <-ctx.Done():
			return
		case <-time.After(down):
		}
		l.Restore()
		select {
		case <-ctx.Done():
			return
		case <-time.After(up):
		}
	}
}
