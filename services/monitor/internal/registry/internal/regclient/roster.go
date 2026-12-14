package regclient

// The roster syncer pulls Node Provisioning Records from the registry seam and
// keeps the local mirror current. It embodies the seam's failure semantics: when
// the Factory is unreachable the monitor keeps operating on its cached roster;
// only the discovery of new nodes pauses.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"

	"github.com/fakeapate/rhiz0me/services/contract"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// knownContractVersion is the seam contract major this monitor understands. A
// registry advertising a newer major is rejected (fail closed, never monitor a
// estate we cannot fully interpret). It is sourced from the shared contract package, the
// same const the factory advertises, so the two never drift.
const knownContractVersion = contract.Version

// syncClient is the subset of the registry client used by the syncer. Defined here
// (not re-importing the registry facade) so the syncer can accept any value that
// satisfies it, including *client and the registry facade's Client interface.
type syncClient interface {
	List(ctx context.Context, since int64) (model.RosterPage, error)
	WatchNodes(ctx context.Context) (<-chan model.NodeEvent, func() error, error)
}

// syncer periodically reconciles the local mirror with the registry seam.
type syncer struct {
	client   syncClient
	interval time.Duration
	store    store.Store
	rec      *hub.Recorder
	roster   *hub.RosterHub
	logf     func(string, ...any)
	// applyMu serializes applyRecords so the periodic reconcile (syncOnce) and the
	// pushed-event apply (Watch) never interleave their lifecycle-snapshot / upsert /
	// publish steps, which would otherwise risk a duplicate node_revoked event.
	applyMu sync.Mutex
}

// NewSyncer builds a syncer over the given registry client. rec may be nil (no event
// emitted) and roster may be nil (roster changes mirrored to the store but not streamed).
// cl must satisfy syncClient (List + WatchNodes); both *client and the registry
// facade's Client interface satisfy this.
func NewSyncer(st store.Store, cl syncClient, rec *hub.Recorder, roster *hub.RosterHub, interval time.Duration, logf func(string, ...any)) *syncer {
	return &syncer{
		client:   cl,
		interval: interval,
		store:    st,
		rec:      rec,
		roster:   roster,
		logf:     logf,
	}
}

// Run syncs once immediately, then on every tick until ctx is cancelled.
func (s *syncer) Run(ctx context.Context) {
	s.syncOnce(ctx)
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.syncOnce(ctx)
		}
	}
}

// Watch runs the push side of the seam: it consumes the registry's WatchNodes stream and
// applies each event to the mirror immediately (the urgent path -- a mint or revoke shows
// up without waiting for the next reconcile tick), reconnecting with capped backoff if the
// stream drops. The periodic Run reconcile stays the lazy backstop, so Watch is
// best-effort: it returns for good only when ctx is cancelled or the registry reports
// WatchNodes Unimplemented (an old factory), in which case the reconcile alone keeps the
// mirror current. Run it alongside Run.
func (s *syncer) Watch(ctx context.Context) {
	const minBackoff, maxBackoff = time.Second, 30 * time.Second
	backoff := minBackoff
	for ctx.Err() == nil {
		start := time.Now()
		err := s.watchOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if connect.CodeOf(err) == connect.CodeUnimplemented {
			s.logf("roster: registry has no WatchNodes stream; relying on periodic sync")
			return
		}
		if err != nil {
			s.logf("roster: watch stream ended: %v", err)
		}
		// A stream that stayed up a while before dropping is a fresh failure, not a
		// flapping registry: reconnect promptly. A quick failure (refused, Unavailable)
		// backs off so we don't hammer a registry that is down.
		if time.Since(start) >= maxBackoff {
			backoff = minBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// watchOnce opens one WatchNodes stream and applies every event until the stream ends,
// returning its terminal error (nil on a clean end or ctx cancel) for Watch to act on.
func (s *syncer) watchOnce(ctx context.Context) error {
	events, wait, err := s.client.WatchNodes(ctx)
	if err != nil {
		return err
	}
	for ev := range events {
		s.applyEvent(ctx, ev)
	}
	return wait()
}

// applyEvent mirrors one pushed roster event. ADDED/UPDATED funnel through applyRecords
// (same path as the periodic reconcile, so the same upsert, delta publish, and
// revoke-event debounce apply). REMOVED is not emitted today (rhiz0me soft-revokes, keeping
// the record); the reconcile owns any future hard removal.
func (s *syncer) applyEvent(ctx context.Context, ev model.NodeEvent) {
	if ev.Kind == model.RosterRemoved {
		return
	}
	if _, err := s.applyRecords(ctx, []model.NodeRecord{ev.Record}); err != nil {
		s.logf("roster: apply pushed event for %s: %v", ev.Record.ID, err)
	}
}

// syncOnce performs one reconciliation. It never returns an error: a failure is
// recorded in the mirror's sync state and the cached roster is left intact.
func (s *syncer) syncOnce(ctx context.Context) {
	cursor, err := s.store.Cursor(ctx)
	if err != nil {
		s.logf("roster: read cursor: %v", err)
		return
	}

	fetchCtx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	list, err := s.client.List(fetchCtx, cursor)
	if err != nil {
		s.logf("roster: sync failed, keeping cached roster: %v", err)
		s.store.SetSyncResult(ctx, cursor, err)
		return
	}

	// Fail closed if the registry's contract is newer than we understand.
	if list.ContractVersion > knownContractVersion {
		e := fmt.Errorf("registry contract_version %d is newer than known %d", list.ContractVersion, knownContractVersion)
		s.logf("roster: %v", e)
		s.store.SetSyncResult(ctx, cursor, e)
		return
	}

	kept, err := s.applyRecords(ctx, list.Nodes)
	if err != nil {
		s.logf("roster: write failed: %v", err)
		s.store.SetSyncResult(ctx, cursor, err)
		return
	}

	if err := s.store.SetSyncResult(ctx, list.Cursor, nil); err != nil {
		s.logf("roster: record sync state: %v", err)
		return
	}
	s.logf("roster: synced %d node(s), cursor=%d", kept, list.Cursor)
}

// applyRecords mirrors a batch of provisioning records into the local store and fans the
// resulting membership/lifecycle changes out: it upserts the (contract-compatible) nodes,
// publishes a RosterDelta per change to WatchRoster subscribers, and records a
// node_revoked event the first time a tracked node flips to revoked. It returns the count
// of nodes kept (upserted). Both the periodic reconcile and the pushed-event Watch loop
// funnel through here, serialized by applyMu, so a node never gets a duplicate revoke
// event from the two paths racing. It owns no cursor: the caller advances that.
func (s *syncer) applyRecords(ctx context.Context, nodes []model.NodeRecord) (int, error) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	// Snapshot prior lifecycles so we can spot active->revoked transitions after
	// the upsert and emit a node_revoked event exactly once each (the seam keeps
	// re-sending a revoked record, so debounce on the stored state).
	prior, err := s.store.Lifecycles(ctx)
	if err != nil {
		s.logf("roster: read lifecycles: %v", err)
		prior = map[string]string{}
	}

	keep := make([]model.NodeRecord, 0, len(nodes))
	var newlyRevoked []model.NodeRecord
	var deltas []model.RosterDelta
	for _, r := range nodes {
		if r.ContractVersion > knownContractVersion {
			s.logf("roster: skipping node %s: contract_version %d unknown", r.ID, r.ContractVersion)
			continue
		}
		id := string(r.ID)
		prevLifecycle, existed := prior[id]
		// Revoked nodes stay in the mirror (shown as revoked in the TUI, not removed): the
		// soft-revoke contract (docs/architecture/06_runtime_view.md, "Revoke a node"). Emit an event the first time a node we
		// already tracked flips to revoked.
		if r.Lifecycle == model.LifecycleRevoked && prevLifecycle != model.LifecycleRevoked {
			newlyRevoked = append(newlyRevoked, r)
		}
		// Roster delta for the live WatchRoster stream: a node new to the mirror is
		// ADDED; a tracked node whose lifecycle changed is UPDATED. REMOVED does not
		// arise from the incremental cursor sync (revoked records are kept, and the
		// batch is not the full roster, so absence is not removal).
		switch {
		case !existed:
			deltas = append(deltas, model.RosterDelta{Kind: model.RosterAdded, ID: id})
		case prevLifecycle != string(r.Lifecycle):
			deltas = append(deltas, model.RosterDelta{Kind: model.RosterUpdated, ID: id})
		}
		keep = append(keep, r)
	}

	if err := s.store.UpsertNodes(ctx, keep); err != nil {
		return 0, err
	}

	// Publish roster deltas only after the upsert succeeds, so a WatchRoster handler
	// re-reading the node by id sees the new state.
	if s.roster != nil {
		for _, d := range deltas {
			s.roster.Publish(d)
		}
	}

	for _, r := range newlyRevoked {
		s.logf("roster: node %s revoked", r.ID)
		if s.rec != nil {
			s.rec.Record(ctx, model.Event{
				Type:     model.EvNodeRevoked,
				NodeID:   string(r.ID),
				Severity: model.SevWarn,
				Message:  "node revoked",
				Data:     model.DataJSON(map[string]string{"onion_url": string(r.OnionURL)}),
			})
		}
	}
	return len(keep), nil
}
