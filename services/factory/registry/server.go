package registry

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/hub"
	srv "github.com/fakeapate/rhiz0me/services/factory/registry/internal/server"
)

// runServe wires the in-process builder (credgen + node Cargo.toml + vault),
// opens the trust DB, and serves the node API over plain HTTP via Connect.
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

	return serve(cfg.Addr, mux)
}

// serve runs the registry over plain HTTP. The seam carries no transport auth: the
// registry and monitor are co-located (docs/architecture/07_deployment_view.md).
func serve(addr string, handler http.Handler) error {
	httpSrv := &http.Server{Addr: addr, Handler: handler}
	log.Printf("registry serving Connect on %s", addr)
	return httpSrv.ListenAndServe()
}
