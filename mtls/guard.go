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
	conns map[*tls.Conn]struct{}
	last  Pins
}

// NewGuard returns a Guard that consults allowed for the current pin set.
func NewGuard(allowed func() (Pins, error), logf func(string, ...any)) *Guard {
	return &Guard{allowed: allowed, logf: logf, conns: map[*tls.Conn]struct{}{}}
}

// ConnState plugs into http.Server.ConnState. It tracks TLS connections from StateActive (the
// handshake is complete by then) until they close or are hijacked.
func (g *Guard) ConnState(c net.Conn, s http.ConnState) {
	tc, ok := c.(*tls.Conn)
	if !ok {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch s {
	case http.StateActive:
		if _, seen := g.conns[tc]; seen {
			return
		}
		g.conns[tc] = struct{}{}
		if pins, err := g.allowed(); err == nil {
			cs := tc.ConnectionState()
			if name, ok := PeerName(&cs, pins); ok {
				g.logf("mtls: peer %s connected", name)
			}
		}
	case http.StateClosed, http.StateHijacked:
		delete(g.conns, tc)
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
	defer g.mu.Unlock()
	if err != nil {
		g.logf("mtls: guard: reading pins: %v", err)
		pins = g.last
	} else {
		g.last = pins
	}
	if pins == nil {
		return
	}
	for tc := range g.conns {
		cs := tc.ConnectionState()
		if name, ok := PeerName(&cs, pins); !ok {
			g.logf("mtls: closing connection of revoked peer (was %s)", name)
			tc.Close()
			delete(g.conns, tc)
		}
	}
}
