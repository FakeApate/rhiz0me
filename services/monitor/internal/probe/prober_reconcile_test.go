package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// reconcileNode is a stateful fake node: GET returns its current config (so it reflects
// a push), POST replaces it (or, when reject is set, declines with 400). It counts
// pushes so a test can assert the reconciler pushed exactly when it should.
type reconcileNode struct {
	mu        sync.Mutex
	ports     map[string]string
	inventory []string
	posts     int
	reject    bool
}

func (n *reconcileNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(model.HealthPayload{NodeConfig: model.NodeConfig{
			Ports: n.ports, Inventory: n.inventory,
		}})
	case http.MethodPost:
		n.posts++
		if n.reject {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("bad target"))
			return
		}
		var cfg model.NodeConfig
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n.ports = cfg.Ports
		n.inventory = cfg.Inventory
		_ = json.NewEncoder(w).Encode(cfg)
	}
}

func (n *reconcileNode) inventoryList() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.inventory
}

func (n *reconcileNode) postCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.posts
}

func (n *reconcileNode) portMap() map[string]string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ports
}

func reconcileProber(t *testing.T, s store.Store, rec *hub.Recorder) *Prober {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	return NewProber(s, client, hub.NewHub(), rec, NewController(s, client), time.Hour, func(string, ...any) {})
}

// A reachable node that has drifted from the operator's intent (e.g. booted empty
// after a restart) is reconciled in the probe loop: the desired ports are pushed, the
// observed cache + applied_at are updated, an event is recorded, and once converged the
// reconciler stops pushing.
func TestProberReconcileAppliesDesired(t *testing.T) {
	node := &reconcileNode{ports: map[string]string{}} // booted empty
	srv := httptest.NewServer(node)
	defer srv.Close()

	s := openTestStore(t)
	ctx := context.Background()
	s.UpsertNodes(ctx, []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})
	if err := s.SetDesired(ctx, "n1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}}); err != nil {
		t.Fatal(err)
	}
	rec := hub.NewRecorder(s, nil, func(string, ...any) {})
	p := reconcileProber(t, s, rec)

	p.probeAll(ctx) // drift detected -> reconcile pushes desired

	if node.postCount() != 1 {
		t.Fatalf("expected one reconcile push, got %d", node.postCount())
	}
	if got := node.portMap(); got["8080"] != "127.0.0.1:3000" {
		t.Fatalf("node not reconciled: %+v", got)
	}
	if cfg, ok, _ := s.ConfigFor(ctx, "n1"); !ok || cfg.Ports["8080"] != "127.0.0.1:3000" {
		t.Fatalf("observed cache not updated: %+v", cfg)
	}
	if d, _, _ := s.DesiredConfig(ctx, "n1"); d.AppliedAt == "" {
		t.Fatal("applied_at not stamped after a successful reconcile")
	}
	if evs, _, _ := s.ListEvents(ctx, 0, 100); !hasEventType(evs, model.EvConfigPushed) {
		t.Fatalf("expected a config_pushed event, got %+v", evs)
	}

	// Converged: a second probe sees observed == desired and does not re-push.
	p.probeAll(ctx)
	if node.postCount() != 1 {
		t.Fatalf("expected no re-push once converged, got %d posts", node.postCount())
	}
}

// Inventory drift reconciles like port drift: a node whose observed inventory differs
// from the operator's desired list (e.g. booted empty after a restart) is pushed the
// desired inventory and then stops being re-pushed once converged.
func TestProberReconcileAppliesDesiredInventory(t *testing.T) {
	node := &reconcileNode{ports: map[string]string{}} // booted empty: no inventory
	srv := httptest.NewServer(node)
	defer srv.Close()

	s := openTestStore(t)
	ctx := context.Background()
	s.UpsertNodes(ctx, []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})
	if err := s.SetDesired(ctx, "n1", model.NodeConfig{Inventory: []string{"/proc/cpuinfo"}}); err != nil {
		t.Fatal(err)
	}
	p := reconcileProber(t, s, nil)

	p.probeAll(ctx) // inventory drift detected -> reconcile pushes desired
	if node.postCount() != 1 {
		t.Fatalf("expected one reconcile push, got %d", node.postCount())
	}
	if got := node.inventoryList(); len(got) != 1 || got[0] != "/proc/cpuinfo" {
		t.Fatalf("node inventory not reconciled: %+v", got)
	}

	// Converged: a second probe sees observed == desired inventory and does not re-push.
	p.probeAll(ctx)
	if node.postCount() != 1 {
		t.Fatalf("expected no re-push once converged, got %d posts", node.postCount())
	}
}

func TestProberReconcileBacksOffOnReject(t *testing.T) {
	node := &reconcileNode{ports: map[string]string{}, reject: true}
	srv := httptest.NewServer(node)
	defer srv.Close()

	s := openTestStore(t)
	ctx := context.Background()
	s.UpsertNodes(ctx, []model.NodeRecord{probeNode("n1", hostOf(srv.URL))})
	s.SetDesired(ctx, "n1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3000"}})
	p := reconcileProber(t, s, nil)

	p.probeAll(ctx) // push attempted, node rejects
	if node.postCount() != 1 {
		t.Fatalf("expected one push attempt, got %d", node.postCount())
	}
	if d, _, _ := s.DesiredConfig(ctx, "n1"); d.LastError == "" {
		t.Fatal("a rejected desired must record last_error")
	}

	p.probeAll(ctx) // backed off: rejected, unedited desired is not retried
	if node.postCount() != 1 {
		t.Fatalf("rejected desired must not be retried, got %d posts", node.postCount())
	}

	s.SetDesired(ctx, "n1", model.NodeConfig{Ports: map[string]string{"8080": "127.0.0.1:3001"}}) // edit re-arms
	p.probeAll(ctx)
	if node.postCount() != 2 {
		t.Fatalf("an edit should re-arm the reconcile, got %d posts", node.postCount())
	}
}

func hasEventType(evs []model.Event, typ string) bool {
	for _, e := range evs {
		if e.Type == typ {
			return true
		}
	}
	return false
}
