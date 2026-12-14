package hub

import (
	"context"
	"testing"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

func TestRecorderPersistsAndPublishes(t *testing.T) {
	st, err := store.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	hub := NewEventHub()
	sub := hub.Subscribe()
	defer hub.Unsubscribe(sub)
	rec := NewRecorder(st, hub, nil)

	rec.Record(context.Background(), model.Event{Type: model.EvConfigPushed, NodeID: "n1", Message: "config pushed"})

	// Persisted.
	evs, _, _ := st.ListEvents(context.Background(), 0, 10)
	if len(evs) != 1 || evs[0].Type != model.EvConfigPushed {
		t.Fatalf("not persisted: %+v", evs)
	}
	// Published with its assigned id.
	select {
	case ev := <-sub:
		if ev.ID == 0 || ev.Type != model.EvConfigPushed {
			t.Fatalf("published event under-populated: %+v", ev)
		}
	default:
		t.Fatal("recorder did not publish to the hub")
	}
}
