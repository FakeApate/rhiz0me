package sqlite

// Build history: the `builds` table, one summary row per Factory mint job the
// build mirror observes over the seam. See store_sqlite.go for the shared handle
// and schema.

import (
	"context"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/sqlite/dbgen"
)

// UpsertBuild writes (or refreshes) one build-job summary, keyed by job id. The
// Factory owns the state and timestamps; the mirror does not invent them, so a
// queued row later becomes running/succeeded in place.
func (s *sqliteStore) UpsertBuild(ctx context.Context, b model.BuildSummary) error {
	return s.q.UpsertBuild(ctx, dbgen.UpsertBuildParams{
		JobID:      b.JobID,
		NodeID:     b.NodeID,
		State:      b.State,
		StartedAt:  b.StartedAt,
		FinishedAt: b.FinishedAt,
		Error:      b.Error,
	})
}

// ListBuilds returns every build summary, most recently started first.
func (s *sqliteStore) ListBuilds(ctx context.Context) ([]model.BuildSummary, error) {
	rows, err := s.q.ListBuilds(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.BuildSummary{}
	for _, row := range rows {
		out = append(out, model.BuildSummary{
			JobID:      row.JobID,
			NodeID:     row.NodeID,
			State:      row.State,
			StartedAt:  row.StartedAt,
			FinishedAt: row.FinishedAt,
			Error:      row.Error,
		})
	}
	return out, nil
}
