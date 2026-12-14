package probe

// Transport is the only part of the monitor that knows Tor exists. It builds
// HTTP clients whose connections go through the Tor client's SOCKS5 proxy, with
// remote DNS (SOCKS5h) so the proxy (tor) resolves the .onion address, never
// this process. Everything above this sees a plain *http.Client. Nothing here,
// or anywhere in the monitor, touches the credential vault: the Tor client holds
// the credentials, the monitor stays credential-agnostic (ADR 0006).

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"golang.org/x/net/proxy"
)

// Transport hands out SOCKS5-backed HTTP clients.
type Transport struct {
	dialer proxy.ContextDialer
}

// NewTransport builds a transport against the SOCKS5 proxy at socksAddr (e.g.
// the tor-client's 127.0.0.1:9050). It does not dial: a proxy that is down only
// shows up as failing probes, not a startup error.
func NewTransport(socksAddr string) (*Transport, error) {
	d, err := proxy.SOCKS5("tcp", socksAddr, nil, proxy.Direct)
	if err != nil {
		return nil, fmt.Errorf("socks5 dialer for %s: %w", socksAddr, err)
	}
	cd, ok := d.(proxy.ContextDialer)
	if !ok {
		return nil, fmt.Errorf("socks5 dialer does not support contexts")
	}
	return &Transport{dialer: cd}, nil
}

// Client returns an HTTP client routed through the proxy, with the given
// per-request timeout. Keep-alives are disabled so probes do not hold Tor
// circuits open between polls and accounting stays per-request.
func (t *Transport) Client(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:       t.DialContext,
			DisableKeepAlives: true,
		},
	}
}

// DialContext opens a raw connection through the proxy; the HTTP client from
// Client uses it as its transport dialer. The returned conn pins a Tor circuit
// for its lifetime.
func (t *Transport) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return t.dialer.DialContext(ctx, network, addr)
}
