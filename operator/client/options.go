package client

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"time"

	"connectrpc.com/connect"

	"github.com/fakeapate/rhiz0me/mtls"
	"github.com/fakeapate/rhiz0me/operator/internal/identity"
)

// httpClient dials over pinned mTLS: it presents id's key and accepts only the server key pin.
// A key that cannot form a certificate yields a client whose every call fails with that error.
func httpClient(id identity.Identity, serverName string, pin ed25519.PublicKey) *http.Client {
	cfg, err := mtls.ClientConfig(id.Key, serverName, func() (ed25519.PublicKey, error) { return pin, nil })
	if err != nil {
		return &http.Client{Transport: failTransport{err}}
	}
	return mtls.HTTPClient(cfg)
}

type failTransport struct{ err error }

func (f failTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

// clientOptions tune a factory or monitor client. The zero defaults preserve the
// operator's prior behaviour (64-frame stream buffer, no unary timeout).
type clientOptions struct {
	streamBuffer int
	timeout      time.Duration
}

// Option configures a factory or monitor client.
type Option func(*clientOptions)

// WithStreamBuffer sets the buffered capacity of a server-stream's delivery channel
// (default 64). A non-positive n is ignored, so the default stands.
func WithStreamBuffer(n int) Option {
	return func(o *clientOptions) {
		if n > 0 {
			o.streamBuffer = n
		}
	}
}

// WithTimeout sets a deadline applied to unary RPCs (default none). Streaming RPCs are
// left untouched, so a long-lived watch is never aborted by it. A non-positive d is
// ignored, so the default (no deadline) stands.
func WithTimeout(d time.Duration) Option {
	return func(o *clientOptions) {
		if d > 0 {
			o.timeout = d
		}
	}
}

func resolveOptions(opts []Option) clientOptions {
	o := clientOptions{streamBuffer: 64}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// connectOptions builds the Connect client options for o: a unary-only timeout
// interceptor when a timeout is set (nil otherwise, leaving the client unchanged).
func (o clientOptions) connectOptions() []connect.ClientOption {
	if o.timeout <= 0 {
		return nil
	}
	return []connect.ClientOption{connect.WithInterceptors(timeoutInterceptor(o.timeout))}
}

// timeoutInterceptor applies d as a deadline to unary calls only. connect's
// UnaryInterceptorFunc passes streaming calls through unchanged, so the operator's live
// telemetry/event/roster/job watches keep running past d.
func timeoutInterceptor(d time.Duration) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			ctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			return next(ctx, req)
		}
	}
}
