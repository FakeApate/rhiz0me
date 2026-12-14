package mirror

// The build-history mirror: periodically read the Factory's in-memory job
// summaries and upsert them into the monitor store. The Factory is the source of
// truth while it runs; the mirrored rows are the durable history that outlives it.
//
// The mirror is best-effort by design. A failed read or a failed row upsert is
// logged and retried on the next tick; it never stalls the roster syncer, the
// prober, or the operator-facing server.

import (
	"context"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// client is the registry-seam read this mirror needs.
// fetchTimeout bounds one ListJobs call, matching the roster sync.
const fetchTimeout = 30 * time.Second

type client interface {
	ListJobs(ctx context.Context) ([]model.BuildSummary, error)
}

// store persists mirrored summaries, upserting by job id.
type store interface {
	UpsertBuild(ctx context.Context, b model.BuildSummary) error
}

type syncer struct {
	client   client
	store    store
	interval time.Duration
	logf     func(string, ...any)
}

func New(cl client, st store, interval time.Duration, logf func(string, ...any)) *syncer {
	return &syncer{client: cl, store: st, interval: interval, logf: logf}
}

// Run mirrors once immediately, then on every tick until ctx is cancelled.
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

// syncOnce reads the full in-memory job list and upserts each summary. The list is
// small and bounded by the Factory's lifetime, so a full reconcile per tick is
// simpler and more robust than tracking a cursor.
func (s *syncer) syncOnce(ctx context.Context) {
	// Bound the fetch so a Factory that accepts but never answers cannot stall the loop.
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	jobs, err := s.client.ListJobs(fetchCtx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			s.logf("build mirror: list jobs: %v", err)
		}
		return
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		if err := s.store.UpsertBuild(ctx, j); err != nil {
			s.logf("build mirror: upsert %s: %v", j.JobID, err)
		}
	}
}
