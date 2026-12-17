package probe

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/gen"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// openTestStore opens an in-memory monitor-db for a test.
func openTestStore(t *testing.T) store.Store {
	t.Helper()
	s, err := store.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// probeNode builds a record whose onion_url points at host (a plain host:port,
// as the prober prepends http:// and appends control_path).
func probeNode(id, host string) model.NodeRecord {
	return model.NodeRecord{ProvisioningRecord: gen.ProvisioningRecord{ContractVersion: 1, ID: gen.Uuid(id), OnionURL: gen.OnionURL(host), ControlPath: "/" + id, Lifecycle: "active"}}
}

// hostOf strips the scheme from an httptest URL, leaving host:port.
func hostOf(url string) string { return strings.TrimPrefix(url, "http://") }

func newProberFor(t *testing.T, s store.Store, telHub *hub.Hub) *Prober {
	t.Helper()
	// A plain client (no SOCKS) so tests reach the httptest server directly. nil
	// controller: these tests only observe, they do not reconcile.
	return NewProber(s, &http.Client{Timeout: 2 * time.Second}, telHub, nil, nil, time.Hour, func(string, ...any) {})
}

func TestProbeRecordsReachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/n1" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	s := openTestStore(t)
	s.UpsertNodes(context.Background(), []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})
	telHub := hub.NewHub()
	sub := telHub.Subscribe()
	defer telHub.Unsubscribe(sub)

	newProberFor(t, s, telHub).probeAll(context.Background())

	sample, ok, err := s.LatestSample(context.Background(), "n1")
	if err != nil || !ok {
		t.Fatalf("no sample recorded: ok=%v err=%v", ok, err)
	}
	if !sample.Reachable {
		t.Fatalf("expected reachable, got %+v", sample)
	}
	select {
	case ev := <-sub:
		if ev.ID != "n1" || ev.Reachability != "reachable" {
			t.Fatalf("unexpected event %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no telemetry event published")
	}
}

func TestProbeMarksNon200Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	s := openTestStore(t)
	s.UpsertNodes(context.Background(), []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})

	newProberFor(t, s, hub.NewHub()).probeAll(context.Background())

	sample, ok, _ := s.LatestSample(context.Background(), "n1")
	if !ok || sample.Reachable {
		t.Fatalf("a 500 must be unreachable, got ok=%v %+v", ok, sample)
	}
	if !strings.Contains(sample.Detail, "500") {
		t.Errorf("detail should record the status, got %q", sample.Detail)
	}
}

func TestProbeDialFailureUnreachable(t *testing.T) {
	s := openTestStore(t)
	// Nothing listening: the dial fails.
	s.UpsertNodes(context.Background(), []model.NodeRecord{probeNode("n1", "127.0.0.1:1")})

	newProberFor(t, s, hub.NewHub()).probeAll(context.Background())

	sample, ok, _ := s.LatestSample(context.Background(), "n1")
	if !ok {
		t.Fatal("a failed probe should still record a sample")
	}
	if sample.Reachable {
		t.Fatalf("dial failure must be unreachable, got %+v", sample)
	}
}

func probeOnce(t *testing.T, body string) store.Store {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	s := openTestStore(t)
	s.UpsertNodes(context.Background(), []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})
	newProberFor(t, s, hub.NewHub()).probeAll(context.Background())
	return s
}

func TestProberRecordsStats(t *testing.T) {
	s := probeOnce(t, `{"ports":{},"user":"node","stats":{"uptime_s":42,"mem_total_bytes":4096}}`)
	si, ok, err := s.SysInfoFor(context.Background(), "n1")
	if err != nil || !ok {
		t.Fatalf("sysinfo not cached: ok=%v err=%v", ok, err)
	}
	if si.UptimeS == nil || *si.UptimeS != 42 || si.MemTotalBytes == nil || *si.MemTotalBytes != 4096 {
		t.Fatalf("sysinfo = %+v", si)
	}
	if si.Load1 != nil || si.User != "node" {
		t.Fatalf("load1 = %v, user = %q", si.Load1, si.User)
	}
}

// A node that sends raw files and no stats stays reachable and keeps its ports.
func TestProberKeepsNodeWithoutStats(t *testing.T) {
	s := probeOnce(t, `{"ports":{"22":"127.0.0.1:22"},"inventory":["/etc/hostname"],"user":"root","host":{"/proc/uptime":"5.0 1.0"}}`)
	ctx := context.Background()
	if sample, ok, _ := s.LatestSample(ctx, "n1"); !ok || !sample.Reachable {
		t.Fatalf("sample = %+v ok=%v, want reachable", sample, ok)
	}
	if cfg, ok, _ := s.ConfigFor(ctx, "n1"); !ok || cfg.Ports["22"] != "127.0.0.1:22" {
		t.Fatalf("config = %+v ok=%v", cfg, ok)
	}
	si, ok, err := s.SysInfoFor(ctx, "n1")
	if err != nil || !ok || si.User != "root" || si.UptimeS != nil {
		t.Fatalf("sysinfo = %+v ok=%v err=%v", si, ok, err)
	}
}

// Reachability transitions emit node_online/node_offline; a steady state does not.
func TestProbeEmitsTransitionEvents(t *testing.T) {
	up := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if up {
			w.Write([]byte(`{"ports":{}}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	s := openTestStore(t)
	rec := hub.NewRecorder(s, nil, func(string, ...any) {})
	s.UpsertNodes(context.Background(), []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})
	p := NewProber(s, &http.Client{Timeout: 2 * time.Second}, hub.NewHub(), rec, nil, time.Hour, func(string, ...any) {})
	ctx := context.Background()

	p.probeAll(ctx) // first probe: up -> node_online
	p.probeAll(ctx) // still up -> no new event
	up = false
	p.probeAll(ctx) // down -> node_offline
	p.probeAll(ctx) // still down -> no new event

	evs, _, _ := s.ListEvents(ctx, 0, 100)
	var types []string
	for _, e := range evs {
		types = append(types, e.Type)
	}
	if len(types) != 2 || types[0] != model.EvNodeOnline || types[1] != model.EvNodeOffline {
		t.Fatalf("expected [node_online, node_offline], got %v", types)
	}
}

// A revoked node is kept in the mirror but must never be probed: its (dead) onion is never
// dialed and no sample is recorded. Guards against the prober pointlessly hammering revoked
// nodes every cycle and spamming the log with failing probes.
func TestProbeSkipsRevoked(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := openTestStore(t)
	rev := probeNode("n1", hostOf(srv.URL))
	rev.Lifecycle = model.LifecycleRevoked
	s.UpsertNodes(context.Background(), []model.NodeRecord{rev})

	newProberFor(t, s, hub.NewHub()).probeAll(context.Background())

	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("revoked node was probed (%d hits); expected none", got)
	}
	if _, ok, _ := s.LatestSample(context.Background(), "n1"); ok {
		t.Fatal("revoked node should not record a sample")
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRunProbesAllNodesAndStopsOnCancel(t *testing.T) {
	const n = 20 // more than probeConcurrency, so the semaphore path runs
	s := openTestStore(t)
	var recs []model.NodeRecord
	hits := make([]atomic.Int32, n)
	for i := range n {
		recs = append(recs, probeNode(fmt.Sprintf("n%d", i), "fake.invalid:80"))
	}
	if err := s.UpsertNodes(context.Background(), recs); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		var i int
		fmt.Sscanf(r.URL.Path, "/n%d", &i)
		hits[i].Add(1)
		return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	p := NewProber(s, client, hub.NewHub(), nil, nil, 5*time.Millisecond, func(string, ...any) {})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()

	// Every node is probed again on the ticker, not only on the initial pass.
	deadline := time.Now().Add(5 * time.Second)
	for i := range hits {
		for hits[i].Load() < 2 {
			if time.Now().After(deadline) {
				t.Fatalf("node n%d probed %d times, want >= 2", i, hits[i].Load())
			}
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	for i := range n {
		if _, ok, _ := s.LatestSample(context.Background(), fmt.Sprintf("n%d", i)); !ok {
			t.Errorf("no sample for n%d", i)
		}
	}
}

// sampleReadFails is a store whose read of the last sample always fails.
type sampleReadFails struct{ store.Store }

func (sampleReadFails) LatestSample(context.Context, string) (model.HealthSample, bool, error) {
	return model.HealthSample{}, false, fmt.Errorf("db down")
}

func TestProbeEmitsNoTransitionWhenThePreviousSampleIsUnreadable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"ports":{}}`))
	}))
	defer srv.Close()

	s := openTestStore(t)
	rec := hub.NewRecorder(s, nil, func(string, ...any) {})
	s.UpsertNodes(context.Background(), []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})
	p := NewProber(sampleReadFails{s}, &http.Client{Timeout: 2 * time.Second}, hub.NewHub(), rec, nil, time.Hour, func(string, ...any) {})
	ctx := context.Background()
	p.probeAll(ctx)
	p.probeAll(ctx)

	if evs, _, _ := s.ListEvents(ctx, 0, 100); len(evs) != 0 {
		t.Fatalf("events = %+v, want none", evs)
	}
}
