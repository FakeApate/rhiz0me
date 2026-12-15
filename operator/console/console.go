// Package console is the operator's in-process "small backend": it turns the
// monitor.v1 read seam plus the live telemetry/event streams into a thread-safe,
// render-ready estate model. It holds no UI-framework types, so the TUI and the CLI are
// both just consumers.
package console

import (
	"context"
	"errors"
	"maps"
	"sort"
	"sync"
	"time"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
)

// ConfigView is a node's config (current or desired) for rendering.
type ConfigView struct {
	Ports     map[string]string
	Inventory []string
}

// SysInfoView is the node's last-observed host metrics; Present distinguishes
// "absent" from "all zero".
type SysInfoView struct {
	Present    bool
	UptimeS    int64
	Load1      float64
	Load5      float64
	Load15     float64
	MemUsedPct float64
	User       string // the OS user the node process runs as, as the node reports it
}

// NodeView is the render-ready monitoring view of one node.
type NodeView struct {
	ID             string
	Lifecycle      string
	Reachability   string
	RTTMs          int64
	LastChecked    string
	OnionURL       string
	SyncedAt       string
	Arch           string // node CPU arch ("x86_64"/"armv6l")
	Platform       string // node target OS ("linux")
	Profile        string // build profile ("prod"/"debug"); "debug" is a DEV build
	MgmtPort       int32  // record mgmt_port; 0 means 80 (see MgmtPortOrDefault)
	ManifestSHA256 string // record manifest_sha256
	Config         ConfigView
	Desired        ConfigView
	Pending        bool
	ConfigError    string
	SysInfo        SysInfoView
}

// EventView is the render-ready view of one audit event.
type EventView struct {
	ID       int64
	Ts       string
	Type     string
	NodeID   string
	Severity string
	Message  string
	Data     string
}

// Snapshot is a consistent, copy-safe view of the estate for rendering.
type Snapshot struct {
	Nodes     []NodeView
	Events    []EventView
	Connected bool
	LastError string
	// FactoryConfigured / FactorySyncError are the monitor's last-known view of the
	// factory seam (from GetSyncStatus), refreshed at each telemetry-stream re-base
	// and by the sync poll.
	FactoryConfigured bool
	FactorySyncError  string
	LastSyncedAt      string // RFC 3339 as the monitor sends it
}

// Status is the live connection state of the telemetry stream.
type Status struct {
	Connected bool
	LastError error
}

const (
	defaultEventCap      = 200
	defaultSyncInterval  = 30 * time.Second
	defaultFocusInterval = 5 * time.Second
	eventPageSize        = 500
)

// MgmtPortOrDefault returns the node management port, 80 when the record carries 0.
func MgmtPortOrDefault(p int32) int {
	if p == 0 {
		return 80
	}
	return int(p)
}

var errStreamClosed = errors.New("monitor stream closed")

// Core maintains the live estate model over a MonitorClient. Safe for concurrent use.
type Core struct {
	mc         *client.MonitorClient
	backoff    time.Duration
	syncEvery  time.Duration
	focusEvery time.Duration
	eventCap   int

	mu        sync.Mutex
	nodes     map[string]NodeView
	events    []EventView // newest last, capped at eventCap
	connected bool
	lastErr   error
	// factory-sync status from the monitor's GetSyncStatus, refreshed at each
	// telemetry-loop re-base and by the syncLoop poll.
	factoryConfigured bool
	factorySyncErr    string
	lastSyncedAt      string

	focused     string
	hostSources map[string]HostSourcesView
	focusWake   chan struct{}

	updates chan struct{}
}

// HostSourcesView is the cached raw host inventory of one node.
type HostSourcesView struct {
	Files     map[string]string
	FetchedAt time.Time
	Err       string
}

// Option configures a Core.
type Option func(*Core)

// WithFocusInterval sets how often the focused node is re-fetched (default 5s). A
// non-positive d is ignored, so the default stands.
func WithFocusInterval(d time.Duration) Option {
	return func(c *Core) {
		if d > 0 {
			c.focusEvery = d
		}
	}
}

// WithRetryBackoff sets the delay between stream reconnect attempts (default 2s).
// A non-positive d is ignored, so the default stands.
func WithRetryBackoff(d time.Duration) Option {
	return func(c *Core) {
		if d > 0 {
			c.backoff = d
		}
	}
}

// WithSyncInterval sets how often the factory sync status is polled (default 30s). A
// non-positive d is ignored, so the default stands.
func WithSyncInterval(d time.Duration) Option {
	return func(c *Core) {
		if d > 0 {
			c.syncEvery = d
		}
	}
}

// WithEventCap sets how many recent events the live model keeps (default 200). A
// non-positive n is ignored, so the default stands.
func WithEventCap(n int) Option {
	return func(c *Core) {
		if n > 0 {
			c.eventCap = n
		}
	}
}

// New builds a Core over the monitor client.
func New(mc *client.MonitorClient, opts ...Option) *Core {
	c := &Core{
		mc:          mc,
		backoff:     2 * time.Second,
		syncEvery:   defaultSyncInterval,
		focusEvery:  defaultFocusInterval,
		hostSources: make(map[string]HostSourcesView),
		focusWake:   make(chan struct{}, 1),
		eventCap:    defaultEventCap,
		nodes:       make(map[string]NodeView),
		updates:     make(chan struct{}, 1),
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Updates is a coalesced "something changed" signal over a single stable channel;
// the consumer re-renders by calling Snapshot.
func (c *Core) Updates() <-chan struct{} { return c.updates }

// Snapshot returns a copy-safe view of the estate, nodes sorted by id.
func (c *Core) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Snapshot{Connected: c.connected, FactoryConfigured: c.factoryConfigured, FactorySyncError: c.factorySyncErr, LastSyncedAt: c.lastSyncedAt}
	if c.lastErr != nil {
		s.LastError = c.lastErr.Error()
	}
	for _, n := range c.nodes {
		s.Nodes = append(s.Nodes, n)
	}
	sort.Slice(s.Nodes, func(i, j int) bool { return s.Nodes[i].ID < s.Nodes[j].ID })
	s.Events = append(s.Events, c.events...)
	return s
}

// Status reports the current connection state.
func (c *Core) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Status{Connected: c.connected, LastError: c.lastErr}
}

// Run drives the telemetry, event, and roster streams until ctx is cancelled,
// reconnecting (with backoff) on any stream error. It returns when ctx is done.
func (c *Core) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	wg.Add(5)
	go func() { defer wg.Done(); c.telemetryLoop(ctx) }()
	go func() { defer wg.Done(); c.eventsLoop(ctx) }()
	go func() { defer wg.Done(); c.rosterLoop(ctx) }()
	go func() { defer wg.Done(); c.syncLoop(ctx) }()
	go func() { defer wg.Done(); c.focusLoop(ctx) }()
	wg.Wait()
	return ctx.Err()
}

func (c *Core) telemetryLoop(ctx context.Context) {
	for ctx.Err() == nil {
		// Re-base on the authoritative roster, then open the live stream.
		if nodes, err := c.mc.ListNodes(ctx); err == nil {
			c.applyRoster(nodes)
		}
		// Refresh the factory-sync status at the same re-base point; this
		// reconnect refresh complements the syncLoop poll.
		c.refreshSyncStatus(ctx)
		ch, waitErr, err := c.mc.WatchTelemetry(ctx)
		if err != nil {
			c.setConnected(false, err)
			c.sleep(ctx)
			continue
		}
		// Connect server-streaming returns before dialing: a dead monitor surfaces
		// only when the first Receive fails (closing ch with no frames). So mark
		// connected on the first frame actually received (the server sends its
		// snapshot immediately), not merely on WatchTelemetry returning.
		first := true
		for frame := range ch {
			if first {
				c.setConnected(true, nil)
				first = false
			}
			c.applyTelemetry(frame)
		}
		// Surface why the stream ended. A fatal error (e.g. the seam is not served)
		// recurs on reconnect, so stop rather than spin; a transient drop reconnects.
		streamErr := waitErr()
		if client.StreamFatal(streamErr) {
			c.setConnected(false, streamErr)
			return
		}
		if streamErr == nil {
			streamErr = errStreamClosed
		}
		c.setConnected(false, streamErr)
		c.sleep(ctx)
	}
}

// syncLoop refreshes the factory sync status on start and then every sync interval.
func (c *Core) syncLoop(ctx context.Context) {
	t := time.NewTicker(c.syncEvery)
	defer t.Stop()
	for {
		c.refreshSyncStatus(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Focus selects the node whose view is re-fetched every focus interval; "" stops the
// refresh. A change also triggers one immediate fetch.
func (c *Core) Focus(id string) {
	c.mu.Lock()
	c.focused = id
	c.mu.Unlock()
	select {
	case c.focusWake <- struct{}{}:
	default:
	}
}

// Focused returns the focused node id, "" when none.
func (c *Core) Focused() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.focused
}

func (c *Core) focusLoop(ctx context.Context) {
	t := time.NewTicker(c.focusEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.focusWake:
		}
		if id := c.Focused(); id != "" {
			c.refreshNode(ctx, id)
		}
	}
}

func (c *Core) refreshNode(ctx context.Context, id string) {
	if n, err := c.mc.GetNode(ctx, id); err == nil {
		c.mu.Lock()
		_, held := c.nodes[id] // a node the roster removed meanwhile stays removed
		if held {
			c.nodes[id] = nodeViewFromProto(n)
		}
		c.mu.Unlock()
		if held {
			c.notify()
		}
	}
}

func (c *Core) refreshSyncStatus(ctx context.Context) {
	if st, err := c.mc.SyncStatus(ctx); err == nil {
		c.setSyncStatus(st.GetFactoryConfigured(), st.GetLastError(), st.GetLastSyncedAt())
	}
}

// seedEvents pages the history after the newest held event into the model.
// shortcut: pages the whole history on each (re)connect, add a newest-first RPC when the history gets large
func (c *Core) seedEvents(ctx context.Context) {
	for ctx.Err() == nil {
		c.mu.Lock()
		var since int64
		if n := len(c.events); n > 0 {
			since = c.events[n-1].ID
		}
		c.mu.Unlock()
		page, _, err := c.mc.ListEvents(ctx, since, eventPageSize)
		if err != nil {
			return
		}
		for _, e := range page {
			c.appendEvent(e)
		}
		if len(page) < eventPageSize {
			return
		}
	}
}

func (c *Core) eventsLoop(ctx context.Context) {
	for ctx.Err() == nil {
		c.seedEvents(ctx)
		ch, waitErr, err := c.mc.WatchEvents(ctx)
		if err != nil {
			c.sleep(ctx)
			continue
		}
		first := true
		for ev := range ch {
			if first {
				c.seedEvents(ctx) // closes the gap between the first seed and the watch opening
				first = false
			}
			c.appendEvent(ev)
		}
		if client.StreamFatal(waitErr()) {
			return // unrecoverable: stop rather than reconnect-spin
		}
		c.sleep(ctx)
	}
}

// sleep waits backoff or until ctx is done (so shutdown stays prompt).
func (c *Core) sleep(ctx context.Context) {
	t := time.NewTimer(c.backoff)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (c *Core) setConnected(ok bool, err error) {
	c.mu.Lock()
	c.connected = ok
	// Track the current error: cleared (nil) on a successful (re)connect so a
	// connected snapshot never carries a stale failure; the cause when down.
	c.lastErr = err
	c.mu.Unlock()
	c.notify()
}

// setSyncStatus caches the monitor's factory-sync view (from GetSyncStatus). It is
// refreshed at the telemetry-loop re-base and by the syncLoop poll.
func (c *Core) setSyncStatus(configured bool, syncErr, syncedAt string) {
	c.mu.Lock()
	c.factoryConfigured = configured
	c.factorySyncErr = syncErr
	c.lastSyncedAt = syncedAt
	c.mu.Unlock()
	c.notify()
}

func (c *Core) applyRoster(nodes []*monitorv1.Node) {
	c.mu.Lock()
	seen := make(map[string]struct{}, len(nodes))
	for _, n := range nodes {
		v := nodeViewFromProto(n)
		seen[v.ID] = struct{}{}
		c.nodes[v.ID] = v
	}
	for id := range c.nodes {
		if _, ok := seen[id]; !ok {
			delete(c.nodes, id) // dropped from the roster (hard removal)
		}
	}
	c.mu.Unlock()
	c.notify()
}

// rosterLoop drives the live roster stream: membership and lifecycle changes are
// pushed the moment the monitor's syncer detects them. It owns those fields; the
// telemetry loop keeps owning reachability, and its reconnect re-base keeps the slow
// config/sysinfo fields fresh. Reconnects with backoff on any stream error.
func (c *Core) rosterLoop(ctx context.Context) {
	for ctx.Err() == nil {
		ch, waitErr, err := c.mc.WatchRoster(ctx)
		if err != nil {
			c.sleep(ctx)
			continue
		}
		for frame := range ch {
			if snap := frame.GetSnapshot(); snap != nil {
				c.applyRosterSnapshot(snap.GetNodes())
			} else if chg := frame.GetChange(); chg != nil {
				c.applyRosterChange(chg)
			}
		}
		if client.StreamFatal(waitErr()) {
			return // unrecoverable: stop rather than reconnect-spin
		}
		c.sleep(ctx)
	}
}

// applyRosterSnapshot reconciles roster membership and lifecycle from a full snapshot.
// Unknown nodes are inserted whole; known nodes get only the roster-owned identity
// fields (so a snapshot never clobbers the reachability the telemetry loop owns);
// nodes absent from the snapshot are dropped.
func (c *Core) applyRosterSnapshot(nodes []*monitorv1.Node) {
	c.mu.Lock()
	seen := make(map[string]struct{}, len(nodes))
	for _, n := range nodes {
		seen[n.GetRecord().GetId()] = struct{}{}
		c.upsertRosterLocked(n)
	}
	for id := range c.nodes {
		if _, ok := seen[id]; !ok {
			delete(c.nodes, id)
		}
	}
	c.mu.Unlock()
	c.notify()
}

// applyRosterChange applies one roster delta: ADDED/UPDATED upsert the roster-owned
// fields (inserting whole when the node is new); REMOVED drops the node.
func (c *Core) applyRosterChange(ch *monitorv1.RosterChange) {
	c.mu.Lock()
	if ch.GetKind() == monitorv1.ChangeKind_CHANGE_KIND_REMOVED {
		delete(c.nodes, ch.GetId())
	} else if n := ch.GetNode(); n != nil {
		c.upsertRosterLocked(n)
	}
	c.mu.Unlock()
	c.notify()
}

// upsertRosterLocked inserts a new node whole, or updates only the roster-owned
// identity fields (lifecycle / onion / synced-at) on an existing one, preserving the
// telemetry-owned reachability fields and the slow config/sysinfo fields that the
// telemetry-reconnect re-base manages. Caller holds c.mu.
func (c *Core) upsertRosterLocked(n *monitorv1.Node) {
	v := nodeViewFromProto(n)
	if existing, ok := c.nodes[v.ID]; ok {
		existing.Lifecycle = v.Lifecycle
		existing.OnionURL = v.OnionURL
		existing.SyncedAt = v.SyncedAt
		existing.MgmtPort = v.MgmtPort
		existing.ManifestSHA256 = v.ManifestSHA256
		c.nodes[v.ID] = existing
		return
	}
	c.nodes[v.ID] = v
}

func (c *Core) applyTelemetry(frame *monitorv1.WatchTelemetryResponse) {
	c.mu.Lock()
	if snap := frame.GetSnapshot(); snap != nil {
		for _, s := range snap.GetSamples() {
			c.applySampleLocked(s)
		}
	} else if s := frame.GetSample(); s != nil {
		c.applySampleLocked(s)
	}
	c.mu.Unlock()
	c.notify()
}

// applySampleLocked updates one node's health; caller holds c.mu. A sample for an
// unknown id is ignored (the next roster seed introduces it).
func (c *Core) applySampleLocked(s *monitorv1.TelemetrySample) {
	n, ok := c.nodes[s.GetId()]
	if !ok {
		return
	}
	n.Reachability = reachabilityStr(s.GetReachability())
	n.RTTMs = s.GetRttMs()
	n.LastChecked = s.GetCheckedAt()
	c.nodes[s.GetId()] = n
}

func (c *Core) appendEvent(e *monitorv1.Event) {
	c.mu.Lock()
	if n := len(c.events); n > 0 && e.GetId() <= c.events[n-1].ID {
		c.mu.Unlock()
		return // already held (seed and live stream overlap)
	}
	c.events = append(c.events, EventView{
		ID: e.GetId(), Ts: e.GetTs(), Type: e.GetType(),
		NodeID: e.GetNodeId(), Severity: e.GetSeverity(), Message: e.GetMessage(), Data: e.GetData(),
	})
	if len(c.events) > c.eventCap {
		c.events = c.events[len(c.events)-c.eventCap:]
	}
	c.mu.Unlock()
	c.notify()
}

// notify coalesces a change signal (non-blocking send to the depth-1 channel).
func (c *Core) notify() {
	select {
	case c.updates <- struct{}{}:
	default:
	}
}

func nodeViewFromProto(n *monitorv1.Node) NodeView {
	r := n.GetRecord()
	v := NodeView{
		ID:             r.GetId(),
		Lifecycle:      lifecycleStr(r.GetLifecycle()),
		Reachability:   reachabilityStr(n.GetReachability()),
		RTTMs:          n.GetRttMs(),
		LastChecked:    n.GetLastChecked(),
		OnionURL:       r.GetOnionUrl(),
		SyncedAt:       n.GetSyncedAt(),
		Arch:           archStr(r.GetArch()),
		Platform:       platformStr(r.GetPlatform()),
		Profile:        profileStr(r.GetProfile()),
		MgmtPort:       r.GetMgmtPort(),
		ManifestSHA256: r.GetManifestSha256(),
	}
	v.Config = configViewFromProto(n.GetConfig())
	v.Desired = configViewFromProto(n.GetDesired())
	v.Pending = n.GetPending()
	v.ConfigError = n.GetConfigError()
	if si := n.GetSysinfo(); si != nil {
		v.SysInfo = sysInfoView(si)
	}
	return v
}

func sysInfoView(si *monitorv1.SysInfo) SysInfoView {
	v := SysInfoView{Present: true, UptimeS: si.GetUptimeS(), Load1: si.GetLoad1(),
		Load5: si.GetLoad5(), Load15: si.GetLoad15(), User: si.GetUser()}
	if total := si.GetMemTotalBytes(); total > 0 {
		v.MemUsedPct = 100 * float64(si.GetMemUsedBytes()) / float64(total)
	}
	return v
}

// archStr / platformStr map the factory record's enums to the contract's string
// literals, applying the additive-default (absent -> x86_64 / linux) so a node minted
// before these fields existed still renders a concrete value.
func archStr(a factoryv1.Arch) string {
	if a == factoryv1.Arch_ARCH_ARMV6L {
		return "armv6l"
	}
	return "x86_64"
}

func platformStr(factoryv1.Platform) string {
	return "linux"
}

func profileStr(p factoryv1.Profile) string {
	if p == factoryv1.Profile_PROFILE_DEBUG {
		return "debug"
	}
	return "prod"
}

func configViewFromProto(c *monitorv1.NodeConfig) ConfigView {
	if c == nil {
		return ConfigView{}
	}
	return ConfigView{
		Ports:     c.GetPorts(),
		Inventory: c.GetInventory(),
	}
}

// PushConfig applies a desired config to a node, then re-fetches that node so the
// live model reflects the new desired/pending. Returns the applied config and
// whether it was saved-as-intent (node offline). The TUI config
// editor drives this action.
func (c *Core) PushConfig(ctx context.Context, id string, cfg ConfigView) (ConfigView, bool, error) {
	out, pending, err := c.mc.PushConfig(ctx, id, &monitorv1.NodeConfig{
		Ports:     cfg.Ports,
		Inventory: cfg.Inventory,
	})
	if err != nil {
		return ConfigView{}, false, err
	}
	c.refreshNode(ctx, id)
	return ConfigView{
		Ports:     out.GetPorts(),
		Inventory: out.GetInventory(),
	}, pending, nil
}

// FetchNode does a fresh monitor GetNode for one node and returns the live view. Unlike the
// cached Snapshot, this reflects prober-recorded fields (observed config and sysinfo) that
// arrive on a health probe without emitting a roster change. It falls back to the cached
// snapshot if the monitor read fails so an on-demand detail read still works during a brief
// monitor hiccup.
func (c *Core) FetchNode(ctx context.Context, id string) (NodeView, bool) {
	if n, err := c.mc.GetNode(ctx, id); err == nil && n != nil {
		return nodeViewFromProto(n), true
	}
	c.mu.Lock()
	v, ok := c.nodes[id]
	c.mu.Unlock()
	return v, ok
}

func reachabilityStr(r monitorv1.Reachability) string {
	switch r {
	case monitorv1.Reachability_REACHABILITY_REACHABLE:
		return "reachable"
	case monitorv1.Reachability_REACHABILITY_UNREACHABLE:
		return "unreachable"
	default:
		return "unknown"
	}
}

func lifecycleStr(l factoryv1.Lifecycle) string {
	if l == factoryv1.Lifecycle_LIFECYCLE_REVOKED {
		return "revoked"
	}
	return "active"
}

// RefreshHostSources fetches the node's host inventory and caches it, and stores the
// live sysinfo from the same response in the node's view. On error the old Files and
// FetchedAt stay and Err is set.
func (c *Core) RefreshHostSources(ctx context.Context, id string) error {
	resp, err := c.mc.GetSysInfo(ctx, id)
	c.mu.Lock()
	v := c.hostSources[id]
	if err != nil {
		v.Err = err.Error()
	} else {
		v = HostSourcesView{Files: resp.GetHost(), FetchedAt: time.Now()}
		if n, held := c.nodes[id]; held && resp.GetSysinfo() != nil { // a removed node stays removed
			n.SysInfo = sysInfoView(resp.GetSysinfo())
			c.nodes[id] = n
		}
	}
	c.hostSources[id] = v
	c.mu.Unlock()
	c.notify()
	return err
}

// HostSourcesFor returns the cached inventory; false before any fetch attempt.
func (c *Core) HostSourcesFor(id string) (HostSourcesView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.hostSources[id]
	v.Files = maps.Clone(v.Files)
	return v, ok
}
