package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
)

const (
	mintTimeout   = 30 * time.Second
	buildsTimeout = 10 * time.Second
	notConfigured = "factory not configured"
)

var (
	profileNames = []string{"prod", "debug"}
	profileVals  = []factoryv1.Profile{factoryv1.Profile_PROFILE_PROD, factoryv1.Profile_PROFILE_DEBUG}
	archNames    = []string{"x86_64", "armv6l"}
	archVals     = []factoryv1.Arch{factoryv1.Arch_ARCH_X86_64, factoryv1.Arch_ARCH_ARMV6L}
)

// The messages below carry results of tea.Cmds back to the app.

type mintDoneMsg struct {
	jobID, nodeID string
	err           error
}

// openBuildMsg opens the build page for a job; the page follows the log unless the
// job is already finished (done), when it shows the stored state and error only.
type openBuildMsg struct {
	jobID, nodeID, state, errText string
	done                          bool
	from                          screen
}

// watchStartedMsg is the result of WatchJob; cancel stops the watch only.
type watchStartedMsg struct {
	gen    int
	jobID  string
	events <-chan client.JobEvent
	wait   func() error
	cancel context.CancelFunc
	err    error
}

// jobEventMsg is one event read from the watch; ok is false when the stream closed.
type jobEventMsg struct {
	gen   int
	jobID string
	ev    client.JobEvent
	ok    bool
	err   error // the stream's terminal error when ok is false
}

type buildsLoadedMsg struct {
	builds []buildRow
	err    error
}

type buildRow struct{ job, state, node, started, finished, err string }

// mintDialog picks profile and arch and mints. Platform is always linux.
type mintDialog struct {
	factory *client.Client
	profile int
	arch    int
	row     int
	busy    bool
	cancel  context.CancelFunc // cancels the mint request in flight
	err     string
}

func (m *mintDialog) Init() tea.Cmd { return nil }
func (m *mintDialog) title() string { return "Mint node" }

func (m *mintDialog) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case mintDoneMsg:
		m.busy = false
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		return m, tea.Batch(closeOverlay, func() tea.Msg {
			return openBuildMsg{jobID: msg.jobID, nodeID: msg.nodeID, from: screenHome}
		})
	case tea.KeyPressMsg:
		if m.busy {
			if msg.String() == "esc" { // literal: the mint form takes typed text, so q is not Back
				m.cancel()
				return m, closeOverlay
			}
			return m, nil
		}
		switch msg.String() {
		case "esc":
			return m, closeOverlay
		case "tab", "shift+tab", "up", "down", "j", "k":
			m.row = 1 - m.row
		case "left", "right", "h", "l", "space":
			if m.row == 0 {
				m.profile = (m.profile + 1) % len(profileNames)
			} else {
				m.arch = (m.arch + 1) % len(archNames)
			}
		case "enter":
			m.busy, m.err = true, ""
			f, p, a := m.factory, profileVals[m.profile], archVals[m.arch]
			ctx, cancel := context.WithTimeout(context.Background(), mintTimeout)
			m.cancel = cancel
			return m, func() tea.Msg {
				defer cancel()
				job, node, err := f.MintNode(ctx, p, a, factoryv1.Platform_PLATFORM_LINUX)
				return mintDoneMsg{jobID: job, nodeID: node, err: err}
			}
		}
	}
	return m, nil
}

func (m *mintDialog) View() tea.View {
	pick := func(label string, names []string, cur int, focused bool) string {
		var parts []string
		for i, n := range names {
			if i == cur {
				n = titleStyle.Render("[" + n + "]")
			} else {
				n = " " + n + " "
			}
			parts = append(parts, n)
		}
		cursor := "  "
		if focused {
			cursor = "> "
		}
		return fmt.Sprintf("%s%-8s %s\n", cursor, label, strings.Join(parts, " "))
	}
	var b strings.Builder
	b.WriteString(pick("profile", profileNames, m.profile, m.row == 0))
	b.WriteString(pick("arch", archNames, m.arch, m.row == 1))
	b.WriteString("platform linux\n")
	switch {
	case m.busy:
		b.WriteString(faintStyle.Render("minting...") + "\n")
	case m.err != "":
		b.WriteString(errStyle.Render(m.err) + "\n")
	}
	b.WriteString(faintStyle.Render("tab field  left/right pick  enter mint  esc cancel"))
	return tea.NewView(b.String())
}

// buildModel is the build page: header with spinner and state, and the log viewport.
type buildModel struct {
	gen           int  // identifies the current watch; messages of an older one are dropped
	fresh         bool // minted just now: select the node on success
	note          string
	jobID, nodeID string
	state         string
	errText       string
	lines         []string
	following     bool // a watch is running
	done          bool // the job's final state is known and there is no log to follow
	from          screen
	events        <-chan client.JobEvent
	wait          func() error
	cancel        context.CancelFunc
	spin          spinner.Model
	vp            viewport.Model
	width, height int
}

func newBuild() buildModel {
	return buildModel{spin: spinner.New(spinner.WithSpinner(spinner.Dot)), vp: viewport.New()}
}

func (b *buildModel) resize(w, h int) {
	b.width, b.height = w, h
	b.vp.SetWidth(max(w-2, 1))
	b.vp.SetHeight(max(h-4, 1)) // border and header
}

// stop cancels the watch only; the Factory keeps building.
func (b *buildModel) stop() {
	if b.cancel != nil {
		b.cancel()
	}
	b.cancel, b.events, b.following = nil, nil, false
}

// open starts a page for msg and returns the command that starts the watch.
func (b *buildModel) open(msg openBuildMsg, f *client.Client) tea.Cmd {
	b.stop()
	*b = buildModel{gen: b.gen + 1, fresh: msg.from == screenHome, jobID: msg.jobID, nodeID: msg.nodeID, state: msg.state, errText: msg.errText, done: msg.done,
		from: msg.from, spin: b.spin, vp: viewport.New(), width: b.width, height: b.height}
	b.resize(b.width, b.height)
	if msg.done {
		return nil
	}
	b.following = true
	job, gen := msg.jobID, b.gen
	ctx, cancel := context.WithCancel(context.Background())
	return func() tea.Msg {
		ev, wait, err := f.WatchJob(ctx, job)
		if err != nil {
			cancel()
			return watchStartedMsg{gen: gen, jobID: job, err: err}
		}
		return watchStartedMsg{gen: gen, jobID: job, events: ev, wait: wait, cancel: cancel}
	}
}

// readEvent reads the next event, one per command.
func readEvent(gen int, job string, ch <-chan client.JobEvent, wait func() error) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if ok {
			return jobEventMsg{gen: gen, jobID: job, ev: ev, ok: true}
		}
		return jobEventMsg{gen: gen, jobID: job, err: wait()}
	}
}

func (b *buildModel) terminal() bool { return b.state == "succeeded" || b.state == "failed" }

// handle applies a watch or spinner message; a stale job id is ignored.
func (b *buildModel) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case watchStartedMsg:
		if msg.gen != b.gen || !b.following || b.cancel != nil {
			if msg.cancel != nil {
				msg.cancel()
			}
			return nil
		}
		if msg.err != nil {
			b.following, b.errText = false, msg.err.Error()
			return nil
		}
		b.events, b.wait, b.cancel = msg.events, msg.wait, msg.cancel
		return tea.Batch(readEvent(b.gen, b.jobID, b.events, b.wait), b.spin.Tick)
	case jobEventMsg:
		if msg.gen != b.gen || !b.following {
			return nil
		}
		if !msg.ok {
			b.stop()
			switch {
			case msg.err != nil:
				b.errText = msg.err.Error()
			case !b.terminal():
				b.errText = "build stream ended before completion"
			}
			return nil
		}
		switch msg.ev.Type {
		case "log":
			atBottom := b.vp.AtBottom()
			b.lines = append(b.lines, msg.ev.Line)
			b.vp.SetContent(strings.Join(b.lines, "\n"))
			if atBottom {
				b.vp.GotoBottom()
			}
		case "state":
			b.state, b.errText = msg.ev.State, msg.ev.Error
		}
		return readEvent(b.gen, b.jobID, b.events, b.wait)
	default:
		if !b.following {
			return nil
		}
		var cmd tea.Cmd
		b.spin, cmd = b.spin.Update(msg)
		return cmd
	}
}

func (b *buildModel) update(msg tea.KeyPressMsg, k keyMap) tea.Cmd {
	if key.Matches(msg, k.Back) {
		b.stop()
		return func() tea.Msg { return leaveBuildMsg{to: b.from} }
	}
	var cmd tea.Cmd
	b.vp, cmd = b.vp.Update(msg)
	return cmd
}

// leaveBuildMsg returns from the build page to screen to.
type leaveBuildMsg struct{ to screen }

func (b buildModel) view() string {
	state := b.state
	if state == "" {
		state = "starting"
	}
	head := titleStyle.Render("Build "+shortID(b.jobID)) + "  node " + shortID(b.nodeID) + "  "
	if b.following {
		head += b.spin.View() + " "
	}
	head += state
	if b.errText != "" {
		head += "  " + errStyle.Render(b.errText)
	}
	body := b.vp.View()
	if b.done {
		body = faintStyle.Render("logs are not stored for finished builds")
		if b.note != "" {
			body = faintStyle.Render(b.note)
		}
	}
	return framePane(b.width, b.height, true, head+"\n\n"+body)
}

// buildsModel is the build list from the Monitor's mirrored history.
type buildsModel struct {
	rows          []buildRow
	table         table.Model
	err           string
	loading       bool
	width, height int
}

func newBuilds() buildsModel {
	return buildsModel{table: table.New(table.WithFocused(true), table.WithKeyMap(tableKeys()))}
}

func (m *buildsModel) resize(w, h int) {
	m.width, m.height = w, h
	inner := max(w-2, 1)
	m.table.SetColumns(fitColumns(inner, []table.Column{{Title: "JOB", Width: 8}, {Title: "STATE", Width: 10}, {Title: "NODE", Width: 8}, {Title: "STARTED", Width: 10}, {Title: "FINISHED"}}))
	m.table.SetWidth(inner)
	m.table.SetHeight(max(h-3, 1))
}

func (m *buildsModel) set(rows []buildRow) {
	m.rows = rows
	var tr []table.Row
	now := time.Now()
	for _, r := range rows {
		tr = append(tr, table.Row{shortID(r.job), r.state, shortID(r.node), age(r.started, now), age(r.finished, now)})
	}
	m.table.SetRows(tr)
}

func (m *buildsModel) update(msg tea.KeyPressMsg, k keyMap, mon *client.MonitorClient) tea.Cmd {
	if key.Matches(msg, k.Back) {
		return func() tea.Msg { return leaveBuildMsg{to: screenHome} }
	}
	switch msg.String() {
	case "r":
		return m.load(mon)
	case "enter":
		c := m.table.Cursor()
		if c < 0 || c >= len(m.rows) {
			return nil
		}
		r := m.rows[c]
		done := r.state == "succeeded" || r.state == "failed"
		return func() tea.Msg {
			return openBuildMsg{jobID: r.job, nodeID: r.node, state: r.state, errText: r.err, done: done, from: screenBuilds}
		}
	}
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return cmd
}

func (m *buildsModel) load(mon *client.MonitorClient) tea.Cmd {
	m.loading = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), buildsTimeout)
		defer cancel()
		bs, err := mon.ListBuilds(ctx)
		rows := make([]buildRow, 0, len(bs))
		for _, b := range bs {
			rows = append(rows, buildRow{b.GetJobId(), b.GetState(), b.GetNodeId(), b.GetStartedAt(), b.GetFinishedAt(), b.GetError()})
		}
		return buildsLoadedMsg{builds: rows, err: err}
	}
}

func (m buildsModel) view() string {
	head := titleStyle.Render("Builds")
	switch {
	case m.err != "":
		head += "  " + errStyle.Render(m.err)
	case m.loading:
		head += "  " + faintStyle.Render("loading...")
	}
	return framePane(m.width, m.height, true, head+"\n"+m.table.View())
}

// openMint opens the mint dialog, or says why it cannot.
func (a *app) openMint() tea.Cmd {
	if a.deps.Factory == nil {
		return a.flash(notConfigured, true)
	}
	*a = a.withOverlay(&mintDialog{factory: a.deps.Factory})
	return nil
}

// openBuilds shows the build list and loads it.
func (a *app) openBuilds() tea.Cmd {
	if a.deps.Monitor == nil {
		return a.flash("monitor not available", true)
	}
	a.screen = screenBuilds
	return a.builds.load(a.deps.Monitor)
}

// applyPendingNode selects the minted node on the home screen once the roster has it.
func (a *app) applyPendingNode() {
	if a.pendingNode == "" || a.screen != screenHome || a.home.detail.stagedCount() > 0 {
		return
	}
	if a.home.selectNode(a.pendingNode) {
		a.pendingNode = ""
	}
}
