package mtls

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"time"
)

// Guard closes open connections whose peer key is no longer pinned, so revocation does not
// wait for a stream to end.
type Guard struct {
	allowed func() (Pins, error)
	logf    func(string, ...any)

	mu    sync.Mutex
	conns map[*tls.Conn]string
	last  Pins
}

// NewGuard returns a Guard that consults allowed for the current pin set.
func NewGuard(allowed func() (Pins, error), logf func(string, ...any)) *Guard {
	return &Guard{allowed: allowed, logf: logf, conns: map[*tls.Conn]string{}}
}

// ConnState plugs into http.Server.ConnState. It tracks TLS connections from StateActive (the
// handshake is complete by then) until they close or are hijacked.
func (g *Guard) ConnState(c net.Conn, s http.ConnState) {
	tc, ok := c.(*tls.Conn)
	if !ok {
		return
	}
	switch s {
	case http.StateActive:
		g.mu.Lock()
		_, seen := g.conns[tc]
		g.mu.Unlock()
		if seen {
			return
		}
		name := "unknown"
		if pins, err := g.allowed(); err == nil { // read outside the lock so sweeps are not delayed
			cs := tc.ConnectionState()
			if n, ok := PeerName(&cs, pins); ok {
				name = n
				g.logf("mtls: peer %s connected", name)
			}
		}
		g.mu.Lock()
		g.conns[tc] = name
		g.mu.Unlock()
	case http.StateClosed, http.StateHijacked:
		g.mu.Lock()
		delete(g.conns, tc)
		g.mu.Unlock()
	}
}

// Run re-reads the pin set every tick and closes tracked connections whose key is gone. A read
// error keeps the last good set. It returns when ctx ends.
func (g *Guard) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			g.sweep()
		}
	}
}

func (g *Guard) sweep() {
	pins, err := g.allowed()
	g.mu.Lock()
	if err != nil {
		g.logf("mtls: guard: reading pins: %v", err)
		pins = g.last
	} else {
		g.last = pins
	}
	if pins == nil {
		g.mu.Unlock()
		return
	}
	revoked := map[*tls.Conn]string{}
	for tc, name := range g.conns {
		cs := tc.ConnectionState()
		if _, ok := PeerName(&cs, pins); !ok {
			revoked[tc] = name
			delete(g.conns, tc)
		}
	}
	g.mu.Unlock()
	// Close concurrently: tls.Conn.Close can block for seconds on an unresponsive peer.
	var wg sync.WaitGroup
	for tc, name := range revoked {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.logf("mtls: peer %s revoked, closing connection", name)
			tc.Close()
		}()
	}
	wg.Wait()
}
