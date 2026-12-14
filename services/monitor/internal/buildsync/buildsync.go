// Package buildsync is the monitor's build-history mirror facade. It reads the
// Factory's in-memory build-job summaries on the sync interval and upserts them
// into the monitor store, so the durable summary history survives a Factory
// restart. The live build log is not mirrored: it streams over factory.v1.WatchJob
// to the operator and is intentionally ephemeral.
//
// The implementation lives in the child mirror package and is never imported by
// consumers of this facade.
package buildsync

import (
	"context"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/buildsync/internal/mirror"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// Client is the registry-seam read this mirror needs.
type Client interface {
	ListJobs(ctx context.Context) ([]model.BuildSummary, error)
}

// Store persists mirrored summaries, upserting by job id.
type Store interface {
	UpsertBuild(ctx context.Context, b model.BuildSummary) error
}

// Syncer is the periodic build-history mirror.
type Syncer interface {
	Run(ctx context.Context)
}

// New builds a Syncer. A non-positive interval falls back to 30s; a nil logf
// discards logs.
func New(cl Client, st Store, interval time.Duration, logf func(string, ...any)) Syncer {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return mirror.New(cl, st, interval, logf)
}
