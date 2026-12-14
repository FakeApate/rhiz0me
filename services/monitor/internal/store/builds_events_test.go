package store

import (
	"context"
	"testing"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

func TestRecordAndListEvents(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	if evs, cur, err := store.ListEvents(ctx, 0, 0); err != nil || len(evs) != 0 || cur != 0 {
		t.Fatalf("empty: evs=%v cur=%d err=%v", evs, cur, err)
	}

	a, err := store.RecordEvent(ctx, model.Event{Type: model.EvNodeOnline, NodeID: "n1", Message: "node online"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == 0 || a.Ts == "" || a.Severity != model.SevInfo {
		t.Fatalf("stored event under-populated: %+v", a)
	}
	b, _ := store.RecordEvent(ctx, model.Event{Type: model.EvNodeOffline, NodeID: "n1", Severity: model.SevWarn, Message: "node offline"})

	evs, cursor, err := store.ListEvents(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].ID != a.ID || evs[1].ID != b.ID {
		t.Fatalf("expected oldest-first [a,b], got %+v", evs)
	}
	if cursor != b.ID {
		t.Fatalf("cursor = %d, want %d", cursor, b.ID)
	}

	// since= filters forward.
	after, cur2, _ := store.ListEvents(ctx, a.ID, 100)
	if len(after) != 1 || after[0].ID != b.ID || cur2 != b.ID {
		t.Fatalf("since filter wrong: %+v cur=%d", after, cur2)
	}

	// limit caps the page; cursor lets the caller resume.
	page, cur3, _ := store.ListEvents(ctx, 0, 1)
	if len(page) != 1 || page[0].ID != a.ID || cur3 != a.ID {
		t.Fatalf("limit/cursor wrong: %+v cur=%d", page, cur3)
	}
}

func TestBuildHistoryRoundTrip(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	const started = "2026-06-01T12:00:00Z"
	b1 := BuildSummary{JobID: "j1", NodeID: "n1", State: "queued", StartedAt: started}
	if err := store.UpsertBuild(ctx, b1); err != nil {
		t.Fatal(err)
	}
	b1.State = "running"
	if err := store.UpsertBuild(ctx, b1); err != nil {
		t.Fatal(err)
	}
	b1.State = "succeeded"
	b1.FinishedAt = "2026-06-01T12:01:00Z"
	if err := store.UpsertBuild(ctx, b1); err != nil {
		t.Fatal(err)
	}

	builds, err := store.ListBuilds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(builds) != 1 {
		t.Fatalf("want 1 build after three upserts of j1, got %d", len(builds))
	}
	b := builds[0]
	if b.JobID != "j1" || b.NodeID != "n1" || b.State != "succeeded" {
		t.Fatalf("unexpected build: %+v", b)
	}
	if b.StartedAt != started || b.FinishedAt == "" {
		t.Fatalf("timestamps not preserved: %+v", b)
	}
	if b.Error != "" {
		t.Fatalf("succeeded build should have no error: %+v", b)
	}

	// A failed build records the Factory's error.
	failed := BuildSummary{
		JobID: "j2", NodeID: "n2", State: "failed",
		StartedAt: "2026-06-01T13:00:00Z", FinishedAt: "2026-06-01T13:01:00Z",
		Error: "compile error",
	}
	if err := store.UpsertBuild(ctx, failed); err != nil {
		t.Fatal(err)
	}
	builds, _ = store.ListBuilds(ctx)
	var j2 *BuildSummary
	for i := range builds {
		if builds[i].JobID == "j2" {
			j2 = &builds[i]
		}
	}
	if j2 == nil || j2.State != "failed" || j2.Error != "compile error" {
		t.Fatalf("failed build not recorded right: %+v", j2)
	}
}
