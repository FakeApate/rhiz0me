package probe

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// controllerFor returns a controller over a store whose node n1 is served by h.
func controllerFor(t *testing.T, h http.HandlerFunc) *Controller {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	s := openTestStore(t)
	if err := s.UpsertNodes(context.Background(), []model.NodeRecord{probeNode("n1", hostOf(srv.URL))}); err != nil {
		t.Fatal(err)
	}
	return NewController(s, &http.Client{Timeout: 2 * time.Second})
}

func TestGetInventory(t *testing.T) {
	c := controllerFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/n1/inventory" {
			t.Errorf("path = %s", r.URL.Path)
		}
		io.WriteString(w, `{"os":{},"cpu":{"model":"Ryzen\u001b[2J","threads":16},"mainboard":{},"product":{}}`)
	})
	inv, err := c.GetInventory(context.Background(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	if inv.CPU.Model != "Ryzen[2J" || inv.CPU.Threads == nil || *inv.CPU.Threads != 16 || inv.CPU.Cores != nil {
		t.Fatalf("cpu = %+v", inv.CPU)
	}
}

func TestGetInventoryFromOlderNode(t *testing.T) {
	c := controllerFor(t, http.NotFound)
	if _, err := c.GetInventory(context.Background(), "n1"); !errors.Is(err, model.ErrNoInventory) {
		t.Fatalf("err = %v, want ErrNoInventory", err)
	}
}

func TestGetInventoryTooLarge(t *testing.T) {
	c := controllerFor(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"cpu":{"model":"`+strings.Repeat("a", 2<<20)+`"}}`)
	})
	inv, err := c.GetInventory(context.Background(), "n1")
	if err == nil || inv.CPU.Model != "" {
		t.Fatalf("err = %v, model of %d bytes", err, len(inv.CPU.Model))
	}
}

func TestGetSysInfoReadsHealth(t *testing.T) {
	c := controllerFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/n1" {
			t.Errorf("path = %s", r.URL.Path)
		}
		io.WriteString(w, `{"ports":{},"user":"node","stats":{"uptime_s":42}}`)
	})
	si, err := c.GetSysInfo(context.Background(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	if si.User != "node" || si.UptimeS == nil || *si.UptimeS != 42 {
		t.Fatalf("sysinfo = %+v", si)
	}
	stored, ok, err := c.store.SysInfoFor(context.Background(), "n1")
	if err != nil || !ok || stored.UptimeS == nil || *stored.UptimeS != 42 {
		t.Fatalf("stored = %+v, %v, %v, want the live values", stored, ok, err)
	}
}

func TestNodeErrorBodyIsCleaned(t *testing.T) {
	c := controllerFor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, "\x1b]0;title\x07\x1b[2J"+strings.Repeat("a", 10_000))
	})
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"inventory": func() error { _, err := c.GetInventory(ctx, "n1"); return err },
		"sysinfo":   func() error { _, err := c.GetSysInfo(ctx, "n1"); return err },
		"config":    func() error { _, err := c.GetConfig(ctx, "n1"); return err },
		"push":      func() error { _, err := c.PushConfig(ctx, "n1", model.NodeConfig{}); return err },
	} {
		var nr *model.NodeRejected
		if err := call(); !errors.As(err, &nr) {
			t.Errorf("%s: err = %v, want NodeRejected", name, err)
			continue
		}
		if strings.ContainsAny(nr.Body, "\x1b\x07") || len(nr.Body) > 256 || !strings.HasPrefix(nr.Body, "]0;title[2J") {
			t.Errorf("%s: body of %d bytes = %.40q", name, len(nr.Body), nr.Body)
		}
	}
}
