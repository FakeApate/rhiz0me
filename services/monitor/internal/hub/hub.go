// Package hub is the monitor's live fan-out: telemetry, audit events and roster deltas,
// each over a shared fanout.Hub, plus the Recorder every event producer writes through.
package hub

import (
	"context"

	"github.com/fakeapate/rhiz0me/services/internal/fanout"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// TelemetryEvent is re-exported from model for the hub's consumers.
type TelemetryEvent = model.TelemetryEvent

// Reachability maps a probe result to the reachability string the UI uses.
func Reachability(reachable bool) string { return model.Reachability(reachable) }

// Hub fans TelemetryEvents out to WatchTelemetry subscribers.
type Hub = fanout.Hub[model.TelemetryEvent]

// EventHub fans model.Events out to WatchEvents subscribers.
type EventHub = fanout.Hub[model.Event]

// RosterHub fans roster deltas out to WatchRoster subscribers. A dropped delta is
// healed by the snapshot a reconnecting subscriber receives.
type RosterHub = fanout.Hub[model.RosterDelta]

// NewHub returns an empty telemetry hub.
func NewHub() *Hub { return fanout.New[model.TelemetryEvent](32) }

// NewEventHub returns an empty event hub.
func NewEventHub() *EventHub { return fanout.New[model.Event](64) }

// NewRosterHub returns an empty roster hub.
func NewRosterHub() *RosterHub { return fanout.New[model.RosterDelta](64) }

// Recorder persists an event and fans it out live. It is the single seam every
// producer (prober, build bridge, control channel, revoke mirror) writes through, so
// persistence and live delivery never diverge.
type Recorder struct {
	store  store.Store
	events *EventHub // nil: persist only
	logf   func(string, ...any)
}

// NewRecorder returns a Recorder that persists events through st and fans them live
// through eh. eh may be nil, in which case events are persisted but not streamed.
func NewRecorder(st store.Store, eh *EventHub, logf func(string, ...any)) *Recorder {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Recorder{store: st, events: eh, logf: logf}
}

// Record persists an event and publishes the stored row (with its assigned id and
// timestamp) to live subscribers. A persistence failure is logged, not returned:
// emitting an audit record must never break the operation that triggered it.
func (r *Recorder) Record(ctx context.Context, ev model.Event) {
	stored, err := r.store.RecordEvent(ctx, ev)
	if err != nil {
		r.logf("events: record %s: %v", ev.Type, err)
		return
	}
	if r.events != nil {
		r.events.Publish(stored)
	}
}
