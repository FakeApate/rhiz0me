package regclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// fakeRegistry is a scripted ListNodes Connect server. Callers set resp before each
// sync and read lastSince after to check the cursor forwarded correctly.
type fakeRegistry struct {
	srv       *httptest.Server
	resp      model.RosterPage
	failWith  error // non-nil -> return this error instead of resp
	lastSince int64
}

// listNodesHandler implements only ListNodes; all other RPCs return Unimplemented.
type listNodesHandler struct {
	factoryv1connect.UnimplementedFactoryServiceHandler
	reg *fakeRegistry
}

func (h *listNodesHandler) ListNodes(_ context.Context, r *connect.Request[factoryv1.ListNodesRequest]) (*connect.Response[factoryv1.ListNodesResponse], error) {
	h.reg.lastSince = r.Msg.GetSince()
	if h.reg.failWith != nil {
		return nil, h.reg.failWith
	}
	resp := &factoryv1.ListNodesResponse{
		ContractVersion: int32(h.reg.resp.ContractVersion),
		Cursor:          h.reg.resp.Cursor,
	}
	for _, nr := range h.reg.resp.Nodes {
		resp.Nodes = append(resp.Nodes, nodeRecordToProto(nr))
	}
	return connect.NewResponse(resp), nil
}

// nodeRecordToProto converts a model.NodeRecord to the proto wire type for the
// fake registry's ListNodes response. Only the fields the syncer actually reads
// need to be set.
func nodeRecordToProto(r model.NodeRecord) *factoryv1.ProvisioningRecord {
	lc := factoryv1.Lifecycle_LIFECYCLE_ACTIVE
	if string(r.Lifecycle) == "revoked" {
		lc = factoryv1.Lifecycle_LIFECYCLE_REVOKED
	}
	return &factoryv1.ProvisioningRecord{
		Id:              string(r.ID),
		ContractVersion: int32(r.ContractVersion),
		Lifecycle:       lc,
		OnionUrl:        string(r.OnionURL),
		MgmtPort:        int32(r.MgmtPort),
		ControlPath:     r.ControlPath,
		BinarySha256:    string(r.BinarySHA256),
		ManifestSha256:  string(r.ManifestSHA256),
		MintedAt:        string(r.MintedAt),
	}
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{}
	mux := http.NewServeMux()
	path, h := factoryv1connect.NewFactoryServiceHandler(&listNodesHandler{reg: f})
	mux.Handle(path, h)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func newTestSyncer(t *testing.T, url string) (*syncer, store.Store) {
	t.Helper()
	store := openTestStore(t)
	logf := func(string, ...any) {}
	return NewSyncer(store, NewClient(url, http.DefaultClient), nil, nil, time.Hour, logf), store
}

func TestSyncPopulatesMirror(t *testing.T) {
	f := newFakeRegistry(t)
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 2, Nodes: []model.NodeRecord{
		rec("a", "aaaa.onion", "active"),
		rec("b", "bbbb.onion", "active"),
	}}
	sy, store := newTestSyncer(t, f.srv.URL)
	ctx := context.Background()

	sy.syncOnce(ctx)

	all, _ := store.ListNodes(ctx)
	if len(all) != 2 {
		t.Fatalf("mirror has %d nodes, want 2", len(all))
	}
	if c, _ := store.Cursor(ctx); c != 2 {
		t.Fatalf("cursor = %d, want 2", c)
	}
}

func TestSyncSendsCursor(t *testing.T) {
	f := newFakeRegistry(t)
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 5, Nodes: []model.NodeRecord{rec("a", "aaaa.onion", "active")}}
	sy, store := newTestSyncer(t, f.srv.URL)
	ctx := context.Background()

	sy.syncOnce(ctx) // advances cursor to 5
	if f.lastSince != 0 {
		t.Fatalf("first sync since = %d, want 0", f.lastSince)
	}
	sy.syncOnce(ctx) // should now ask since=5
	if f.lastSince != 5 {
		t.Fatalf("second sync since = %d, want 5", f.lastSince)
	}
	_ = store
}

func TestSyncRejectsNewerContract(t *testing.T) {
	f := newFakeRegistry(t)
	f.resp = model.RosterPage{ContractVersion: knownContractVersion + 1, Cursor: 1, Nodes: []model.NodeRecord{rec("a", "aaaa.onion", "active")}}
	sy, store := newTestSyncer(t, f.srv.URL)
	ctx := context.Background()

	sy.syncOnce(ctx)
	if all, _ := store.ListNodes(ctx); len(all) != 0 {
		t.Fatalf("fail-closed expected: mirror has %d nodes, want 0", len(all))
	}
	if st, _ := store.SyncStatus(ctx); st.LastError == "" {
		t.Fatal("expected an error recorded for newer contract")
	}
}

// Revoked nodes are mirrored (greyed in the SPA, not dropped) per the soft-revoke
// contract; a node we already tracked flipping to revoked emits a node_revoked
// event exactly once.
func TestSyncMirrorsRevokedAndEmitsEvent(t *testing.T) {
	f := newFakeRegistry(t)
	store := openTestStore(t)
	recorder := hub.NewRecorder(store, nil, func(string, ...any) {})
	sy := NewSyncer(store, NewClient(f.srv.URL, http.DefaultClient), recorder, nil, time.Hour, func(string, ...any) {})
	ctx := context.Background()

	// First sync: both active. No revoke event yet.
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 1, Nodes: []model.NodeRecord{
		rec("a", "aaaa.onion", "active"),
		rec("b", "bbbb.onion", "active"),
	}}
	sy.syncOnce(ctx)
	if evs, _, _ := store.ListEvents(ctx, 0, 100); len(evs) != 0 {
		t.Fatalf("no events expected on first active sync, got %+v", evs)
	}

	// Second sync: b flips to revoked. It stays in the mirror; one node_revoked.
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 2, Nodes: []model.NodeRecord{
		rec("a", "aaaa.onion", "active"),
		rec("b", "bbbb.onion", "revoked"),
	}}
	sy.syncOnce(ctx)

	all, _ := store.ListNodes(ctx)
	if len(all) != 2 {
		t.Fatalf("revoked node should stay in the mirror, got %+v", all)
	}
	evs, _, _ := store.ListEvents(ctx, 0, 100)
	if len(evs) != 1 || evs[0].Type != model.EvNodeRevoked || evs[0].NodeID != "b" {
		t.Fatalf("expected one node_revoked for b, got %+v", evs)
	}

	// Third identical sync: no duplicate event (debounced on stored state).
	sy.syncOnce(ctx)
	if evs, _, _ := store.ListEvents(ctx, 0, 100); len(evs) != 1 {
		t.Fatalf("revoke event must not repeat, got %+v", evs)
	}
}

// drainDeltas reads up to n roster deltas (already buffered after a synchronous
// syncOnce) and returns them keyed by node id, with a deadline as a safety net.
func drainDeltas(sub <-chan model.RosterDelta, n int) map[string]model.RosterChangeKind {
	got := make(map[string]model.RosterChangeKind)
	deadline := time.After(time.Second)
	for len(got) < n {
		select {
		case d := <-sub:
			got[d.ID] = d.Kind
		case <-deadline:
			return got
		}
	}
	return got
}

// The syncer fans roster deltas onto the hub for the live WatchRoster stream: a node
// new to the mirror is ADDED, a tracked node whose lifecycle flips is UPDATED, and an
// unchanged node produces nothing.
func TestSyncPublishesRosterDeltas(t *testing.T) {
	f := newFakeRegistry(t)
	store := openTestStore(t)
	rosterHub := hub.NewRosterHub()
	sub := rosterHub.Subscribe()
	sy := NewSyncer(store, NewClient(f.srv.URL, http.DefaultClient), nil, rosterHub, time.Hour, func(string, ...any) {})
	ctx := context.Background()

	// First sync: two new nodes -> two ADDED.
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 1, Nodes: []model.NodeRecord{
		rec("a", "aaaa.onion", "active"),
		rec("b", "bbbb.onion", "active"),
	}}
	sy.syncOnce(ctx)
	if got := drainDeltas(sub, 2); got["a"] != model.RosterAdded || got["b"] != model.RosterAdded {
		t.Fatalf("first sync deltas = %+v, want a=ADDED b=ADDED", got)
	}

	// Second sync: a unchanged (no delta), b flips to revoked -> one UPDATED.
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 2, Nodes: []model.NodeRecord{
		rec("a", "aaaa.onion", "active"),
		rec("b", "bbbb.onion", "revoked"),
	}}
	sy.syncOnce(ctx)
	got := drainDeltas(sub, 1)
	if got["b"] != model.RosterUpdated {
		t.Fatalf("second sync deltas = %+v, want b=UPDATED", got)
	}
	if _, ok := got["a"]; ok {
		t.Fatalf("unchanged node a should emit no delta, got %+v", got)
	}
}

func TestSyncKeepsCacheWhenRegistryDown(t *testing.T) {
	f := newFakeRegistry(t)
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 1, Nodes: []model.NodeRecord{rec("a", "aaaa.onion", "active")}}
	sy, store := newTestSyncer(t, f.srv.URL)
	ctx := context.Background()

	sy.syncOnce(ctx) // seed the mirror
	if all, _ := store.ListNodes(ctx); len(all) != 1 {
		t.Fatal("expected mirror seeded")
	}

	// Registry now errors: the cached roster must survive and the cursor hold.
	f.failWith = connect.NewError(connect.CodeInternal, nil)
	sy.syncOnce(ctx)

	if all, _ := store.ListNodes(ctx); len(all) != 1 {
		t.Fatalf("cached roster lost on registry error: %d nodes", len(all))
	}
	st, _ := store.SyncStatus(ctx)
	if st.LastError == "" {
		t.Fatal("expected last_error after registry failure")
	}
	if st.Cursor != 1 {
		t.Fatalf("cursor changed on failure: %d, want 1", st.Cursor)
	}
}

func TestSyncDialFailureIsHandled(t *testing.T) {
	// A URL that will not connect -- exercises the transport-error path.
	sy, store := newTestSyncer(t, "http://127.0.0.1:1")
	ctx := context.Background()
	sy.syncOnce(ctx)
	if st, _ := store.SyncStatus(ctx); st.LastError == "" {
		t.Fatal("expected last_error on dial failure")
	}
}

func TestClientListURLShape(t *testing.T) {
	// Guards against a double-slash when the base URL has a trailing slash.
	f := newFakeRegistry(t)
	f.resp = model.RosterPage{ContractVersion: 1, Cursor: 0}
	client := NewClient(f.srv.URL+"/", http.DefaultClient)
	if _, err := client.List(context.Background(), 7); err != nil {
		t.Fatalf("list: %v", err)
	}
	if f.lastSince != 7 {
		t.Fatalf("since = %d, want 7", f.lastSince)
	}
}
