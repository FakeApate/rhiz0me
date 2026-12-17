package registry

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/mtls"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/hub"
	srv "github.com/fakeapate/rhiz0me/services/factory/registry/internal/server"
)

// runServe wires the in-process builder (credgen + node Cargo.toml + vault),
// opens the trust DB, and serves the node API over pinned mTLS via Connect.
func runServe(cfg Config) error {
	gen := NewBuilderGenerator(cfg.Credgen, cfg.Cargo)
	if err := os.MkdirAll(cfg.DataRoot, 0o755); err != nil {
		return fmt.Errorf("create data root: %w", err)
	}
	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer store.Close()

	// The node-event hub is the factory side of the push channel: the mint worker
	// publishes ADDED, DeleteNode publishes UPDATED, and WatchNodes fans both to the
	// monitor. Set on the Jobs manager before it can run a build (its worker reads it).
	nodeHub := hub.NewNodeHub()
	jobs := NewJobManager(gen, store, cfg.DataRoot, cfg.AuthDir).WithNodeHub(nodeHub)
	svc := srv.NewFactoryServer(store, jobs, cfg.AuthDir, cfg.DataRoot).WithNodeHub(nodeHub)

	mux := http.NewServeMux()
	path, handler := factoryv1connect.NewFactoryServiceHandler(svc)
	mux.Handle(path, handler)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	key, err := mtls.LoadOrCreateKey(cfg.KeyPath)
	if err != nil {
		return fmt.Errorf("factory key: %w", err)
	}
	if err := mtls.WritePub(filepath.Join(cfg.PubDir, "factory.pub"), "factory", key.Public().(ed25519.PublicKey)); err != nil {
		return fmt.Errorf("write factory.pub: %w", err)
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, ln, mux, key, func() (mtls.Pins, error) {
		return mtls.ReadPins(operatorsPath(cfg), cfg.MonitorPub)
	})
}

// serve runs the registry over pinned mutual TLS; see ADR 0009. It returns when ctx ends.
func serve(ctx context.Context, ln net.Listener, handler http.Handler, key ed25519.PrivateKey, allowed func() (mtls.Pins, error)) error {
	tlsCfg, err := mtls.ServerConfig(key, allowed)
	if err != nil {
		return err
	}
	guard := mtls.NewGuard(allowed, log.Printf)
	httpSrv := &http.Server{Handler: monitorReadsOnly(handler, allowed), TLSConfig: tlsCfg, ConnState: guard.ConnState, ReadHeaderTimeout: 5 * time.Second}
	go guard.Run(ctx, 5*time.Second)
	go func() {
		<-ctx.Done()
		_ = httpSrv.Close()
	}()
	log.Printf("registry serving Connect over mTLS on %s", ln.Addr())
	if err := httpSrv.ServeTLS(ln, "", ""); err != http.ErrServerClosed {
		return err
	}
	return nil
}

// monitorReads are the only RPCs the Monitor's key may call: it mirrors the roster and builds.
var monitorReads = map[string]bool{
	factoryv1connect.FactoryServiceListNodesProcedure:  true,
	factoryv1connect.FactoryServiceWatchNodesProcedure: true,
	factoryv1connect.FactoryServiceListJobsProcedure:   true,
}

// monitorReadsOnly refuses every other request from the Monitor's key, so a compromised
// Monitor cannot mint, revoke or download nodes.
func monitorReadsOnly(next http.Handler, allowed func() (mtls.Pins, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !monitorReads[r.URL.Path] {
			pins, err := allowed()
			if err != nil {
				http.Error(w, "reading pins failed", http.StatusServiceUnavailable)
				return
			}
			if name, _ := mtls.PeerName(r.TLS, pins); name == "monitor" {
				http.Error(w, "the monitor may only read", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
