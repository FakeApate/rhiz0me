package probe

// The control path: config actions issued AT a node over Tor. It is bounded to the
// node's own control API (GET/POST /<id> and /<id>/sysinfo); it never reaches the
// node's host.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

const probeTimeout = 20 * time.Second

type Controller struct {
	store  store.Store
	client *http.Client
}

// NewController builds a controller against the given store and Tor-backed client.
func NewController(st store.Store, client *http.Client) *Controller {
	return &Controller{store: st, client: client}
}

func (c *Controller) ApplyDesired(ctx context.Context, id string, cfg model.NodeConfig) (model.ApplyResult, error) {
	node, err := c.store.GetNode(ctx, id)
	if err != nil {
		return model.ApplyResult{}, err
	}
	ports, verr := normalizePorts(cfg.Ports, reservedPorts(node.MgmtPort)...)
	if verr != nil {
		return model.ApplyResult{}, verr
	}
	cfg.Ports = ports
	if err := c.store.SetDesired(ctx, id, cfg); err != nil {
		return model.ApplyResult{}, err
	}

	saved, err := c.PushConfig(ctx, id, cfg)
	switch {
	case errors.Is(err, model.ErrNodeUnreachable):
		return model.ApplyResult{Config: cfg, Pending: true}, nil
	case err != nil:
		var nr *model.NodeRejected
		if errors.As(err, &nr) {
			if merr := c.store.MarkDesiredError(ctx, id, nr.Body); merr != nil {
				return model.ApplyResult{}, merr
			}
		}
		return model.ApplyResult{}, err
	}
	if merr := c.store.MarkDesiredApplied(ctx, id); merr != nil {
		return model.ApplyResult{}, merr
	}
	if rerr := c.store.RecordConfig(ctx, id, saved); rerr != nil {
		return model.ApplyResult{}, rerr
	}
	return model.ApplyResult{Config: saved}, nil
}

func (c *Controller) PushConfig(ctx context.Context, id string, cfg model.NodeConfig) (model.NodeConfig, error) {
	node, err := c.store.GetNode(ctx, id)
	if err != nil {
		return model.NodeConfig{}, err
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return model.NodeConfig{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL(node), bytes.NewReader(body))
	if err != nil {
		return model.NodeConfig{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return model.NodeConfig{}, fmt.Errorf("%w: %v", model.ErrNodeUnreachable, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return model.NodeConfig{}, &model.NodeRejected{Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	var saved model.NodeConfig
	if err := json.Unmarshal(raw, &saved); err != nil || len(saved.Ports) == 0 {
		return cfg, nil
	}
	return saved, nil
}

const sysInfoTimeout = 15 * time.Second

func (c *Controller) GetSysInfo(ctx context.Context, id string) (json.RawMessage, error) {
	node, err := c.store.GetNode(ctx, id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, sysInfoTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, controlURL(node)+"/sysinfo", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNodeUnreachable, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, &model.NodeRejected{Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("node returned invalid JSON sysinfo")
	}
	return json.RawMessage(raw), nil
}

func (c *Controller) GetConfig(ctx context.Context, id string) (model.NodeConfig, error) {
	node, err := c.store.GetNode(ctx, id)
	if err != nil {
		return model.NodeConfig{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, controlURL(node), nil)
	if err != nil {
		return model.NodeConfig{}, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return model.NodeConfig{}, fmt.Errorf("%w: %v", model.ErrNodeUnreachable, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return model.NodeConfig{}, &model.NodeRejected{Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	var cfg model.NodeConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return model.NodeConfig{}, fmt.Errorf("decode node config: %w", err)
	}
	return cfg, nil
}

// controlURL is the node's HTTP control endpoint over the onion.
func controlURL(n model.NodeRecord) string {
	if n.MgmtPort == 0 {
		return "http://" + string(n.OnionURL) + n.ControlPath
	}
	return fmt.Sprintf("http://%s:%d%s", n.OnionURL, n.MgmtPort, n.ControlPath)
}
