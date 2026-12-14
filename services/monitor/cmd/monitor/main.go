package main

// rhiz0me monitor daemon (Operation plane).
//
// Backend-only: it serves the monitor.v1 Connect seam (plus /healthz). It mirrors the
// Factory roster and build summaries, probes each node over Tor, reconciles desired
// config, and streams the estate to the operator.

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	monitorv1connect "github.com/fakeapate/rhiz0me/gen/monitor/v1/monitorv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/buildsync"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/gateway"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/probe"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/registry"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

func main() {
	addr := envOr("MONITOR_ADDR", "127.0.0.1:8090")
	dbPath := envOr("MONITOR_DB", "monitor.db")

	st, err := store.OpenStore(dbPath)
	if err != nil {
		log.Fatalf("monitor: open monitor-db: %v", err)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	eventHub := hub.NewEventHub()
	recorder := hub.NewRecorder(st, eventHub, log.Printf)
	rosterHub := hub.NewRosterHub()

	reg := newRegistry()
	syncInterval := durationEnv("MONITOR_SYNC_INTERVAL", 30*time.Second)
	probeInterval := durationEnv("MONITOR_PROBE_INTERVAL", 60*time.Second)
	startRosterSync(ctx, st, reg, recorder, rosterHub, syncInterval)
	startBuildSync(ctx, st, reg, syncInterval)

	torClient := buildTorClient()
	controller := probe.NewController(st, torClient)

	telHub := hub.NewHub()
	startProber(ctx, st, telHub, recorder, controller, torClient, probeInterval)

	mux := http.NewServeMux()
	monSrv := gateway.NewMonitorServer(st, reg != nil).
		WithStreams(telHub, snapshotFrom(st), eventHub).
		WithControl(controller, recorder).
		WithRoster(rosterHub)
	mpath, mhandler := monitorv1connect.NewMonitorServiceHandler(monSrv)
	mux.Handle(mpath, mhandler)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok\n"))
	})

	srv := &http.Server{Addr: addr, Handler: mux}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	log.Printf("monitor: monitor.v1 (Connect) on http://%s", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("monitor: %v", err)
	}
}

func newRegistry() registry.Client {
	url := os.Getenv("MONITOR_REGISTRY_URL")
	if url == "" {
		return nil
	}
	return registry.NewClient(url)
}

func startRosterSync(ctx context.Context, st store.Store, reg registry.Client, rec *hub.Recorder, roster *hub.RosterHub, interval time.Duration) {
	if reg == nil {
		log.Print("monitor: MONITOR_REGISTRY_URL unset -- roster sync disabled")
		return
	}
	syncer := registry.NewSyncer(st, reg, rec, roster, interval, log.Printf)
	go syncer.Run(ctx)
	go syncer.Watch(ctx)
	log.Printf("monitor: roster sync every %s (+ live WatchNodes push)", interval)
}

func startBuildSync(ctx context.Context, st store.Store, reg registry.Client, interval time.Duration) {
	if reg == nil {
		return
	}
	syncer := buildsync.New(reg, st, interval, log.Printf)
	go syncer.Run(ctx)
	log.Printf("monitor: build history mirror every %s", interval)
}

func buildTorClient() *http.Client {
	socks := envOr("MONITOR_SOCKS5", "127.0.0.1:9050")
	tr, err := probe.NewTransport(socks)
	if err != nil {
		log.Fatalf("monitor: tor transport: %v", err)
	}
	log.Printf("monitor: node access via SOCKS5 %s", socks)
	return tr.Client(20 * time.Second)
}

func startProber(ctx context.Context, st store.Store, telHub *hub.Hub, rec *hub.Recorder, ctrl *probe.Controller, client *http.Client, interval time.Duration) *probe.Prober {
	prober := probe.NewProber(st, client, telHub, rec, ctrl, interval, log.Printf)
	log.Printf("monitor: probing every %s", interval)
	go prober.Run(ctx)
	return prober
}

func snapshotFrom(st store.Store) gateway.TelemetrySource {
	return func() []hub.TelemetryEvent {
		ctx := context.Background()
		recs, err := st.ListNodes(ctx)
		if err != nil {
			log.Printf("snapshot: list: %v", err)
			return nil
		}
		samples, err := st.LatestSamples(ctx)
		if err != nil {
			log.Printf("snapshot: samples: %v", err)
			return nil
		}
		out := make([]hub.TelemetryEvent, 0, len(recs))
		for _, r := range recs {
			id := string(r.ID)
			ev := hub.TelemetryEvent{ID: id, Reachability: "unknown"}
			if s, ok := samples[id]; ok {
				ev.Reachability = hub.Reachability(s.Reachable)
				ev.RTTMs = s.RTTMs
				ev.CheckedAt = s.CheckedAt
			}
			out = append(out, ev)
		}
		return out
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func durationEnv(key string, def time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		log.Fatalf("monitor: invalid %s %q: need a positive duration", key, raw)
	}
	return d
}
