package tui

import (
	"strings"
	"testing"
	"time"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/console"
)

func testEvents() []*monitorv1.Event {
	ts := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	return []*monitorv1.Event{
		{Id: 1, Ts: ts, Type: "node.up", NodeId: "n1", Severity: "info", Message: "first n1 event", Data: `{"k":1}`},
		{Id: 2, Ts: ts, Type: "node.down", NodeId: "n2", Severity: "warn", Message: "n2 went away", Data: `{"why":"timeout"}`},
		{Id: 3, Ts: ts, Type: "node.up", NodeId: "n1", Severity: "info", Message: "second n1 event"},
	}
}

func TestEventsTabFiltersByNode(t *testing.T) {
	a, _ := newInfoApp(t, &infoEnv{}, testEvents(), "n1", "n2")
	a, _ = send(a, press("5"))
	ev := a.home.detail.evRows
	if len(ev) != 2 || ev[0].ID != 3 || ev[1].ID != 1 {
		t.Fatalf("events tab rows: %+v", ev)
	}
	c := content(a)
	if strings.Contains(c, "n2 went away") || strings.Index(c, "second n1") > strings.Index(c, "first n1") {
		t.Fatalf("filter or order wrong:\n%s", c)
	}
}

func TestEventsScreen(t *testing.T) {
	a, _ := newInfoApp(t, &infoEnv{}, testEvents(), "n1", "n2")
	a, _ = send(a, press("esc"), press("E"))
	if a.active != tabEventsLog || len(a.events.events) != 3 {
		t.Fatalf("active %d, %d events", a.active, len(a.events.events))
	}
	a, _ = send(a, press("/"))
	a = typeText(a, "went")
	a, _ = send(a, press("enter"))
	if len(a.events.events) != 1 || a.events.events[0].ID != 2 {
		t.Fatalf("filter by message: %+v", a.events.events)
	}
	a, _ = send(a, press("esc")) // clears the filter
	a, _ = send(a, press("/"))
	a = typeText(a, "NODE.UP")
	a, _ = send(a, press("enter"))
	if len(a.events.events) != 2 {
		t.Fatalf("filter by type: %+v", a.events.events)
	}
	a, _ = send(a, press("esc"))
	a, _ = send(a, press("down"), press("down")) // newest first: 3, 2, 1
	a, _ = send(a, press("enter"))
	if !strings.Contains(content(a), "\"k\": 1") {
		t.Fatalf("data pane missing:\n%s", content(a))
	}
	a, _ = send(a, press("esc")) // closes the pane
	a, _ = send(a, press("esc")) // nothing left to back out of
	if a.active != tabEventsLog {
		t.Fatalf("esc on bare events moved to tab %d", a.active)
	}
	a, _ = send(a, press("up")) // event 2, node n2
	a, cmd := send(a, press("o"))
	a, _ = send(a, cmd())
	if a.active != tabDashboard || a.home.selected != "n2" || a.home.focus != paneDetail {
		t.Fatalf("active %d, selected %q, open %v", a.active, a.home.selected, a.home.focus == paneDetail)
	}
}

func TestEventsOpenMissingNode(t *testing.T) {
	evs := append(testEvents(), &monitorv1.Event{Id: 4, Type: "node.gone", NodeId: "ghost", Message: "x"})
	a, _ := newInfoApp(t, &infoEnv{}, evs, "n1", "n2")
	a, _ = send(a, press("esc"), press("E")) // newest first: the ghost event is on top
	a, cmd := send(a, press("o"))
	a, _ = send(a, cmd())
	if a.active != tabEventsLog || !strings.Contains(a.flashText, "node ghost no longer in the fleet") {
		t.Fatalf("active %d, flash %q", a.active, a.flashText)
	}
}

func TestEventsFilterMatchesNodeAndSeverity(t *testing.T) {
	e := newEvents()
	e.setEvents([]console.EventView{
		{ID: 1, Type: "a", NodeID: "node-xyz", Severity: "info"},
		{ID: 2, Type: "a", NodeID: "node-abc", Severity: "critical"},
	})
	for q, want := range map[string]int64{"xyz": 1, "critical": 2} {
		e.filter.SetValue(q)
		e.rebuild()
		if len(e.events) != 1 || e.events[0].ID != want {
			t.Fatalf("filter %q: %v", q, e.events)
		}
	}
}
