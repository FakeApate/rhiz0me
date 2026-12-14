package sqlite

// Audit log: the `events` table, recording nodes coming online/offline, errors, and other
// lifecycle moments the monitor records and the SPA's events rail follows. See
// store_sqlite.go for the shared handle and schema.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store/internal/sqlite/dbgen"
)

// RecordEvent persists an event and returns the stored row with its assigned id
// and (when not supplied) a stamped RFC3339 timestamp.
func (s *sqliteStore) RecordEvent(ctx context.Context, ev model.Event) (model.Event, error) {
	if ev.Ts == "" {
		ev.Ts = time.Now().UTC().Format(time.RFC3339)
	}
	if ev.Severity == "" {
		ev.Severity = model.SevInfo
	}
	id, err := s.q.InsertEvent(ctx, dbgen.InsertEventParams{
		Ts:       ev.Ts,
		Type:     ev.Type,
		NodeID:   ev.NodeID,
		Severity: ev.Severity,
		Message:  ev.Message,
		Data:     string(ev.Data),
	})
	if err != nil {
		return model.Event{}, err
	}
	ev.ID = id
	return ev, nil
}

// ListEvents returns events with id greater than since (0 = from the start),
// oldest first, capped at limit. cursor is the id of the last returned event, or
// since when none matched, so the caller can poll forward.
func (s *sqliteStore) ListEvents(ctx context.Context, since int64, limit int) (events []model.Event, cursor int64, err error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.q.ListEvents(ctx, dbgen.ListEventsParams{ID: since, Limit: int64(limit)})
	if err != nil {
		return nil, since, err
	}
	cursor = since
	events = []model.Event{}
	for _, row := range rows {
		ev := model.Event{
			ID:       row.ID,
			Ts:       row.Ts,
			Type:     row.Type,
			NodeID:   row.NodeID,
			Severity: row.Severity,
			Message:  row.Message,
		}
		if row.Data != "" {
			ev.Data = json.RawMessage(row.Data)
		}
		events = append(events, ev)
		cursor = ev.ID
	}
	return events, cursor, nil
}
