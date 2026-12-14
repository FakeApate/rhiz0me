package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/mtls"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/registry"
)

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// writeAtomic replaces path via rename so readers never see a half-written pin file.
func writeAtomic(t *testing.T, path, data string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func pub(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func httpClient(t *testing.T, key ed25519.PrivateKey, server ed25519.PublicKey) *http.Client {
	t.Helper()
	cfg, err := mtls.ClientConfig(key, "monitor", func() (ed25519.PublicKey, error) { return server, nil })
	if err != nil {
		t.Fatal(err)
	}
	return mtls.HTTPClient(cfg)
}

func TestServeAcceptsOperatorRejectsMonitorKey(t *testing.T) {
	dir := t.TempDir()
	op, mon, key := newKey(t), newKey(t), newKey(t)
	writeAtomic(t, filepath.Join(dir, "operators"), mtls.FormatPin("alice", pub(op))+"\n")
	writeAtomic(t, filepath.Join(dir, "factory.pub"), mtls.FormatPin("factory", pub(mon))+"\n")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ln, http.NewServeMux(), key, operatorsAllowed(dir))
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	})
	url := "https://" + ln.Addr().String() + "/healthz"

	resp, err := httpClient(t, op, pub(key)).Get(url)
	if err != nil {
		t.Fatalf("operator: %v", err)
	}
	resp.Body.Close()
	if _, err := httpClient(t, mon, pub(key)).Get(url); err == nil {
		t.Error("a key outside operators was accepted")
	}
}

func TestRegistryClientRejectsUnpinnedFactory(t *testing.T) {
	factory, client := newKey(t), newKey(t)
	mux := http.NewServeMux()
	p, h := factoryv1connect.NewFactoryServiceHandler(factoryv1connect.UnimplementedFactoryServiceHandler{})
	mux.Handle(p, h)
	ts := httptest.NewUnstartedServer(mux)
	tlsCfg, err := mtls.ServerConfig(factory, func() (mtls.Pins, error) {
		return mtls.Pins{"monitor": pub(client)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.TLS = tlsCfg
	ts.StartTLS()
	t.Cleanup(ts.Close)

	// Pinned to the wrong factory key: the handshake fails, so the call is unreachable.
	reg := registry.NewClient(ts.URL, httpClient(t, client, pub(newKey(t))))
	if _, err := reg.List(context.Background(), 0); err == nil {
		t.Fatal("dial to an unpinned factory succeeded")
	}
	// Pinned correctly: the handshake passes and the stub answers Unimplemented.
	reg = registry.NewClient(ts.URL, httpClient(t, client, pub(factory)))
	_, err = reg.List(context.Background(), 0)
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("pinned call: want Unimplemented, got %v", err)
	}
}

func TestFactoryKeyMissingFileErrors(t *testing.T) {
	if _, err := factoryKey(t.TempDir())(); err == nil {
		t.Error("missing factory.pub returned a key")
	}
}

func TestRequireHTTPS(t *testing.T) {
	if err := requireHTTPS("http://factory:8080"); err == nil {
		t.Error("http:// accepted")
	}
	if err := requireHTTPS("https://factory:8080"); err != nil {
		t.Errorf("https:// rejected: %v", err)
	}
}

// A peer that finishes the handshake and then sends nothing is dropped, so a connection that
// handshook before its key was revoked cannot idle untracked and later send a request.
func TestServeDropsIdleHandshookConnection(t *testing.T) {
	dir := t.TempDir()
	op, key := newKey(t), newKey(t)
	writeAtomic(t, filepath.Join(dir, "operators"), mtls.FormatPin("alice", pub(op))+"\n")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, http.NewServeMux(), key, operatorsAllowed(dir)) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	ccfg, err := mtls.ClientConfig(op, "monitor", func() (ed25519.PublicKey, error) { return pub(key), nil })
	if err != nil {
		t.Fatal(err)
	}
	c, err := tls.Dial("tcp", ln.Addr().String(), ccfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(6 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("idle connection not closed within 6s: %v", err)
	}
}
