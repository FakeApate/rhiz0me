package regclient

import (
	"context"
	"net/http"
	"testing"
	"time"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/gen/factory/v1/factoryv1connect"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// TestWatchOnceAppliesAddedEvent verifies a pushed ADDED event lands a new node in the
// mirror and publishes a RosterAdded delta, without the caller touching the cursor (the
// push path owns no cursor; the periodic reconcile does).
func TestWatchOnceAppliesAddedEvent(t *testing.T) {
	url := newWatchServer(t, &watchHandler{events: []*factoryv1.NodeEvent{
		{Kind: factoryv1.NodeEvent_KIND_ADDED, Record: nodeRecordToProto(rec("a", "aaaa.onion", "active"))},
	}})
	store := openTestStore(t)
	rosterHub := hub.NewRosterHub()
	sub := rosterHub.Subscribe()
	sy := NewSyncer(store, NewClient(url, http.DefaultClient), nil, rosterHub, time.Hour, func(string, ...any) {})
	ctx := context.Background()

	if err := sy.watchOnce(ctx); err != nil {
		t.Fatalf("watchOnce: %v", err)
	}

	all, _ := store.ListNodes(ctx)
	if len(all) != 1 || string(all[0].ID) != "a" {
		t.Fatalf("mirror = %+v, want node a", all)
	}
	if got := drainDeltas(sub, 1); got["a"] != model.RosterAdded {
		t.Fatalf("deltas = %+v, want a=ADDED", got)
	}
	if c, _ := store.Cursor(ctx); c != 0 {
		t.Fatalf("cursor = %d, want 0 (push path must not advance it)", c)
	}
}

// TestWatchOnceAppliesRevokeEvent verifies a pushed UPDATED(revoked) event flips the
// mirrored node, records exactly one node_revoked event, and publishes a RosterUpdated
// delta -- the same apply path the periodic reconcile uses.
func TestWatchOnceAppliesRevokeEvent(t *testing.T) {
	url := newWatchServer(t, &watchHandler{events: []*factoryv1.NodeEvent{
		{Kind: factoryv1.NodeEvent_KIND_UPDATED, Record: nodeRecordToProto(rec("a", "aaaa.onion", "revoked"))},
	}})
	store := openTestStore(t)
	recorder := hub.NewRecorder(store, nil, func(string, ...any) {})
	rosterHub := hub.NewRosterHub()
	sub := rosterHub.Subscribe()
	sy := NewSyncer(store, NewClient(url, http.DefaultClient), recorder, rosterHub, time.Hour, func(string, ...any) {})
	ctx := context.Background()

	// Seed the node active so the pushed revoke is a real active->revoked transition.
	if _, err := sy.applyRecords(ctx, []model.NodeRecord{rec("a", "aaaa.onion", "active")}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	drainDeltas(sub, 1) // drop the ADDED delta from seeding

	if err := sy.watchOnce(ctx); err != nil {
		t.Fatalf("watchOnce: %v", err)
	}

	all, _ := store.ListNodes(ctx)
	if len(all) != 1 || string(all[0].Lifecycle) != "revoked" {
		t.Fatalf("mirror = %+v, want a revoked", all)
	}
	evs, _, _ := store.ListEvents(ctx, 0, 100)
	if len(evs) != 1 || evs[0].Type != model.EvNodeRevoked || evs[0].NodeID != "a" {
		t.Fatalf("expected one node_revoked for a, got %+v", evs)
	}
	if got := drainDeltas(sub, 1); got["a"] != model.RosterUpdated {
		t.Fatalf("deltas = %+v, want a=UPDATED", got)
	}
}

// TestWatchStopsOnUnimplemented verifies Watch gives up (instead of reconnecting forever)
// against a factory that does not serve WatchNodes, leaving the periodic reconcile alone.
func TestWatchStopsOnUnimplemented(t *testing.T) {
	url := newWatchServer(t, factoryv1connect.UnimplementedFactoryServiceHandler{})
	sy := NewSyncer(openTestStore(t), NewClient(url, http.DefaultClient), nil, nil, time.Hour, func(string, ...any) {})

	done := make(chan struct{})
	go func() { sy.Watch(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Watch must return on Unimplemented, not spin reconnecting")
	}
}

// TestWatchStopsOnContextCancel verifies Watch returns promptly once its context is
// cancelled while a stream is held open.
func TestWatchStopsOnContextCancel(t *testing.T) {
	url := newWatchServer(t, &watchHandler{block: make(chan struct{})})
	sy := NewSyncer(openTestStore(t), NewClient(url, http.DefaultClient), nil, nil, time.Hour, func(string, ...any) {})
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() { sy.Watch(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Watch must return after context cancel")
	}
}
