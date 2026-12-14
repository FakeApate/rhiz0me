package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/mtls"
	"github.com/fakeapate/rhiz0me/operator/internal/factorytest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func TestClientRejectsUnpinnedOperator(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		ListFn: func(*factoryv1.ListNodesRequest) (*factoryv1.ListNodesResponse, error) {
			return &factoryv1.ListNodesResponse{}, nil
		},
	})
	if _, err := New(addr, mtlstest.ID).ListNodes(context.Background()); err != nil {
		t.Fatalf("pinned operator: %v", err)
	}
	stranger := mtlstest.ID
	_, stranger.Key, _ = ed25519.GenerateKey(rand.Reader)
	if _, err := New(addr, stranger).ListNodes(context.Background()); err == nil {
		t.Fatal("operator whose key is not listed was served")
	}
}

func TestClientRejectsWrongServerKey(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{})
	wrong := mtlstest.ID
	wrong.FactoryPub, _, _ = ed25519.GenerateKey(rand.Reader)
	if _, err := New(addr, wrong).ListNodes(context.Background()); err == nil {
		t.Fatal("client talked to a server that does not match the pin")
	}
}

// TestRevokedOperatorStreamEndsWithError covers Review Focus 5: revoking an operator while
// its stream is open ends the stream with an error instead of hanging.
func TestRevokedOperatorStreamEndsWithError(t *testing.T) {
	var revoked atomic.Bool
	allowed := func() (mtls.Pins, error) {
		if revoked.Load() {
			return mtls.Pins{}, nil
		}
		return mtls.Pins{"test": mtlstest.ID.Key.Public().(ed25519.PublicKey)}, nil
	}
	guard := mtls.NewGuard(allowed, t.Logf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go guard.Run(ctx, 20*time.Millisecond)

	started := make(chan struct{}, 1)
	mux := http.NewServeMux()
	p, h := factoryv1connect.NewFactoryServiceHandler(blockingWatch{started: started})
	mux.Handle(p, h)
	url := mtlstest.StartWith(t, mux, allowed, guard).URL

	ch, wait, err := New(url, mtlstest.ID).WatchJob(ctx, "j")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	revoked.Store(true)
	select {
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end after revocation")
	case <-drain(ch):
	}
	if err := wait(); err == nil {
		t.Fatal("stream ended without an error")
	}
}

func drain[T any](ch <-chan T) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		for range ch {
		}
		close(done)
	}()
	return done
}

type blockingWatch struct {
	factoryv1connect.UnimplementedFactoryServiceHandler
	started chan struct{}
}

func (b blockingWatch) WatchJob(ctx context.Context, _ *connect.Request[factoryv1.WatchJobRequest], s *connect.ServerStream[factoryv1.JobEvent]) error {
	_ = s.Send(&factoryv1.JobEvent{})
	b.started <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}
