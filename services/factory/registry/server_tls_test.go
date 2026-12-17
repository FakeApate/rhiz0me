package registry

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/mtls"
)

type listStub struct {
	factoryv1connect.UnimplementedFactoryServiceHandler
}

func (listStub) ListNodes(context.Context, *connect.Request[factoryv1.ListNodesRequest]) (*connect.Response[factoryv1.ListNodesResponse], error) {
	return connect.NewResponse(&factoryv1.ListNodesResponse{}), nil
}

// writeAtomic replaces path via rename so the server never reads a half-written pin file.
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

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// startTLS runs serve with the real pin plumbing and returns its address and the factory key.
func startTLS(t *testing.T, cfg Config) (string, ed25519.PrivateKey) {
	t.Helper()
	key := newKey(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	p, h := factoryv1connect.NewFactoryServiceHandler(listStub{})
	mux.Handle(p, h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ln, mux, key, func() (mtls.Pins, error) {
			return mtls.ReadPins(operatorsPath(cfg), cfg.MonitorPub)
		})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	})
	return ln.Addr().String(), key
}

func callListNodes(addr string, factory ed25519.PublicKey, client ed25519.PrivateKey) error {
	cfg, err := mtls.ClientConfig(client, "factory", func() (ed25519.PublicKey, error) { return factory, nil })
	if err != nil {
		return err
	}
	c := factoryv1connect.NewFactoryServiceClient(mtls.HTTPClient(cfg), "https://"+addr)
	_, err = c.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{}))
	return err
}

func TestServeAcceptsPinnedOperatorAndMonitor(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{PubDir: dir, MonitorPub: filepath.Join(dir, "monitor.pub")}
	op, mon, stranger := newKey(t), newKey(t), newKey(t)
	writeAtomic(t, operatorsPath(cfg), mtls.FormatPin("alice", op.Public().(ed25519.PublicKey))+"\n")
	writeAtomic(t, cfg.MonitorPub, mtls.FormatPin("monitor", mon.Public().(ed25519.PublicKey))+"\n")
	addr, fk := startTLS(t, cfg)
	fpub := fk.Public().(ed25519.PublicKey)

	if err := callListNodes(addr, fpub, op); err != nil {
		t.Errorf("operator: %v", err)
	}
	if err := callListNodes(addr, fpub, mon); err != nil {
		t.Errorf("monitor: %v", err)
	}
	if err := callListNodes(addr, fpub, stranger); err == nil {
		t.Error("unpinned key was accepted")
	}
	// Go answers a plain request with a 400, which Connect surfaces as an error.
	plain := factoryv1connect.NewFactoryServiceClient(&http.Client{Timeout: 3 * time.Second}, "http://"+addr)
	if _, err := plain.ListNodes(context.Background(), connect.NewRequest(&factoryv1.ListNodesRequest{})); err == nil {
		t.Error("plain HTTP call succeeded")
	}
}

func TestServeLetsTheMonitorOnlyRead(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{PubDir: dir, MonitorPub: filepath.Join(dir, "monitor.pub")}
	op, mon := newKey(t), newKey(t)
	writeAtomic(t, operatorsPath(cfg), mtls.FormatPin("alice", op.Public().(ed25519.PublicKey))+"\n")
	writeAtomic(t, cfg.MonitorPub, mtls.FormatPin("monitor", mon.Public().(ed25519.PublicKey))+"\n")
	addr, fk := startTLS(t, cfg)
	fpub := fk.Public().(ed25519.PublicKey)

	deleteAs := func(key ed25519.PrivateKey) error {
		tc, err := mtls.ClientConfig(key, "factory", func() (ed25519.PublicKey, error) { return fpub, nil })
		if err != nil {
			t.Fatal(err)
		}
		c := factoryv1connect.NewFactoryServiceClient(mtls.HTTPClient(tc), "https://"+addr)
		_, err = c.DeleteNode(context.Background(), connect.NewRequest(&factoryv1.DeleteNodeRequest{Id: "n1"}))
		return err
	}
	if code := connect.CodeOf(deleteAs(mon)); code != connect.CodePermissionDenied {
		t.Errorf("monitor DeleteNode: code %v, want permission_denied", code)
	}
	// The stub leaves DeleteNode unimplemented, so reaching it proves the operator got through.
	if code := connect.CodeOf(deleteAs(op)); code != connect.CodeUnimplemented {
		t.Errorf("operator DeleteNode: code %v, want unimplemented", code)
	}
	if err := callListNodes(addr, fpub, mon); err != nil {
		t.Errorf("monitor ListNodes: %v", err)
	}
}

func TestServeStartsAndRejectsWithNoPinFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{PubDir: dir, MonitorPub: filepath.Join(dir, "monitor.pub")}
	addr, fk := startTLS(t, cfg)
	if err := callListNodes(addr, fk.Public().(ed25519.PublicKey), newKey(t)); err == nil {
		t.Error("client accepted with empty pin set")
	}
}

func TestRunServeWritesFactoryPub(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		DBPath: ":memory:", DataRoot: filepath.Join(dir, "nodes"), Addr: "127.0.0.1:0",
		KeyPath: filepath.Join(dir, "key", "factory.key"), PubDir: filepath.Join(dir, "pub"),
		MonitorPub: filepath.Join(dir, "monitor.pub"),
	}
	for _, d := range []string{filepath.Dir(cfg.KeyPath), cfg.PubDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	errc := make(chan error, 1)
	go func() { errc <- runServe(cfg) }()
	pubPath := filepath.Join(cfg.PubDir, "factory.pub")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(pubPath); err == nil {
			break
		}
		select {
		case err := <-errc:
			t.Fatalf("runServe: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("factory.pub not written")
		}
		time.Sleep(20 * time.Millisecond)
	}
	key, err := mtls.LoadOrCreateKey(cfg.KeyPath)
	if err != nil {
		t.Fatal(err)
	}
	pins, err := mtls.ReadPins(pubPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pins["factory"], key.Public().(ed25519.PublicKey)) {
		t.Error("factory.pub does not match the key")
	}
}

// A peer that finishes the handshake and then sends nothing is dropped, so a connection that
// handshook before its key was revoked cannot idle untracked and later send a request.
func TestServeDropsIdleHandshookConnection(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{PubDir: dir, MonitorPub: filepath.Join(dir, "monitor.pub")}
	op := newKey(t)
	writeAtomic(t, operatorsPath(cfg), mtls.FormatPin("alice", op.Public().(ed25519.PublicKey))+"\n")
	addr, fk := startTLS(t, cfg)
	ccfg, err := mtls.ClientConfig(op, "factory", func() (ed25519.PublicKey, error) {
		return fk.Public().(ed25519.PublicKey), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := tls.Dial("tcp", addr, ccfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(6 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("idle connection not closed within 6s: %v", err)
	}
}
