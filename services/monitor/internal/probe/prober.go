package probe

// The prober polls each mirrored node through the Tor transport, records a health
// sample, reconciles desired config, caches host telemetry, and publishes the result
// to the hub for live fan-out.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

const probeConcurrency = 8

type nodeCtrl interface {
	PushConfig(ctx context.Context, id string, cfg model.NodeConfig) (model.NodeConfig, error)
}

type Prober struct {
	store    store.Store
	client   *http.Client
	hub      *hub.Hub
	rec      *hub.Recorder
	ctrl     nodeCtrl
	interval time.Duration
	logf     func(string, ...any)
}

// NewProber builds a prober. client is expected to route through the Tor transport.
func NewProber(st store.Store, client *http.Client, telHub *hub.Hub, rec *hub.Recorder, ctrl nodeCtrl, interval time.Duration, logf func(string, ...any)) *Prober {
	return &Prober{store: st, client: client, hub: telHub, rec: rec, ctrl: ctrl, interval: interval, logf: logf}
}

func (p *Prober) Run(ctx context.Context) {
	p.probeAll(ctx)
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.probeAll(ctx)
		}
	}
}

func (p *Prober) probeAll(ctx context.Context) {
	nodes, err := p.store.ListNodes(ctx)
	if err != nil {
		p.logf("prober: list nodes: %v", err)
		return
	}
	sem := make(chan struct{}, probeConcurrency)
	var wg sync.WaitGroup
	for _, n := range nodes {
		if n.Revoked() {
			continue
		}
		wg.Add(1)
		go func(n model.NodeRecord) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p.probe(ctx, n)
		}(n)
	}
	wg.Wait()
}

func (p *Prober) probe(ctx context.Context, n model.NodeRecord) {
	id := string(n.ID)
	prev, hadPrev, _ := p.store.LatestSample(ctx, id)

	url := controlURL(n)
	sample := model.HealthSample{NodeID: id, CheckedAt: time.Now().UTC().Format(time.RFC3339)}

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		sample.Detail = "request: " + err.Error()
	} else {
		resp, derr := p.client.Do(req)
		sample.RTTMs = time.Since(start).Milliseconds()
		if derr != nil {
			sample.Detail = truncate(derr.Error(), 200)
		} else {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			sample.Reachable = resp.StatusCode == http.StatusOK
			sample.Detail = resp.Status
			if sample.Reachable {
				var payload model.HealthPayload
				if json.Unmarshal(body, &payload) == nil {
					observed := model.NodeConfig{
						Ports:     payload.Ports,
						Inventory: payload.Inventory,
					}
					if rerr := p.store.RecordConfig(ctx, id, observed); rerr != nil {
						p.logf("prober: record config for %s: %v", id, rerr)
					}
					p.reconcile(ctx, n, observed)
					si := model.ParseHostSysInfo(payload.Host)
					if si == nil && payload.User != "" {
						si = &model.SysInfo{}
					}
					if si != nil {
						si.User = payload.User
						if rerr := p.store.RecordSysInfo(ctx, id, *si); rerr != nil {
							p.logf("prober: record sysinfo for %s: %v", id, rerr)
						}
					}
				}
			}
		}
	}

	if err := p.store.RecordSample(ctx, sample); err != nil {
		p.logf("prober: record sample for %s: %v", id, err)
	}
	p.emitTransition(ctx, n, sample, prev, hadPrev)
	p.hub.Publish(hub.TelemetryEvent{
		ID:           id,
		Reachability: hub.Reachability(sample.Reachable),
		RTTMs:        sample.RTTMs,
		CheckedAt:    sample.CheckedAt,
	})
}

func (p *Prober) emitTransition(ctx context.Context, n model.NodeRecord, cur, prev model.HealthSample, hadPrev bool) {
	if p.rec == nil {
		return
	}
	if hadPrev && prev.Reachable == cur.Reachable {
		return
	}
	ev := model.Event{NodeID: string(n.ID), Data: model.DataJSON(map[string]any{"rttMs": cur.RTTMs, "detail": cur.Detail})}
	if cur.Reachable {
		ev.Type = model.EvNodeOnline
		ev.Severity = model.SevInfo
		ev.Message = "node online"
	} else {
		ev.Type = model.EvNodeOffline
		ev.Severity = model.SevWarn
		ev.Message = "node offline"
	}
	p.rec.Record(ctx, ev)
}

// reconcile re-applies the operator's desired config to a node that has drifted.
func (p *Prober) reconcile(ctx context.Context, n model.NodeRecord, observed model.NodeConfig) {
	if p.ctrl == nil {
		return
	}
	id := string(n.ID)
	desired, ok, err := p.store.DesiredConfig(ctx, id)
	if err != nil {
		p.logf("prober: desired config for %s: %v", id, err)
		return
	}
	if !ok || (portsEqual(desired.Ports, observed.Ports) && inventoryEqual(desired.Inventory, observed.Inventory)) {
		return
	}
	if desired.LastError != "" && desired.UpdatedAt <= desired.AttemptedAt {
		return
	}

	saved, err := p.ctrl.PushConfig(ctx, id, model.NodeConfig{Ports: desired.Ports, Inventory: desired.Inventory})
	switch {
	case err == nil:
	case errors.Is(err, model.ErrNodeUnreachable):
		return
	default:
		var nr *model.NodeRejected
		if errors.As(err, &nr) {
			if merr := p.store.MarkDesiredError(ctx, id, truncate(nr.Body, 200)); merr != nil {
				p.logf("prober: mark desired error for %s: %v", id, merr)
			}
			if p.rec != nil {
				p.rec.Record(ctx, model.Event{Type: model.EvError, NodeID: id, Severity: model.SevWarn,
					Message: "node rejected desired config", Data: model.DataJSON(map[string]any{"status": nr.Status, "detail": nr.Body})})
			}
		} else {
			p.logf("prober: reconcile %s: %v", id, err)
		}
		return
	}

	if rerr := p.store.RecordConfig(ctx, id, saved); rerr != nil {
		p.logf("prober: record reconciled config for %s: %v", id, rerr)
	}
	if merr := p.store.MarkDesiredApplied(ctx, id); merr != nil {
		p.logf("prober: mark desired applied for %s: %v", id, merr)
	}
	if p.rec != nil {
		p.rec.Record(ctx, model.Event{Type: model.EvConfigPushed, NodeID: id, Severity: model.SevInfo,
			Message: "config reconciled", Data: model.DataJSON(map[string]any{"reconciled": true, "ports": len(saved.Ports)})})
	}
}

func portsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func inventoryEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
