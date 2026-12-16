package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"connectrpc.com/connect"

	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
)

const actionTimeout = 2 * time.Minute

// downloadDoneMsg and revokeDoneMsg carry a result back to the dialog that started it;
// a dialog drops results whose from is not itself.
type downloadDoneMsg struct {
	from *downloadDialog
	bin  string
	err  error
}

type revokeDoneMsg struct {
	from *revokeDialog
	err  error
}

// actionKey handles d, c and R on the Dashboard for the selected node.
func (a *app) actionKey(msg tea.KeyPressMsg) tea.Cmd {
	n := a.home.node()
	if n == nil {
		return nil
	}
	revoked := n.Lifecycle == lifecycleRevoked
	switch msg.String() {
	case "d":
		if revoked {
			return nil
		}
		if a.deps.Factory == nil {
			return a.flash(notConfigured, true)
		}
		a.overlay = newDownloadDialog(a.deps.Factory, *n)
		return a.overlay.(*downloadDialog).input.Focus()
	case "c":
		if n.OnionURL == "" {
			return a.flash("no onion address yet", true)
		}
		return tea.Batch(tea.SetClipboard(n.OnionURL), a.flash("copied "+n.OnionURL, false))
	case "R":
		if revoked {
			return nil
		}
		if a.deps.Factory == nil {
			return a.flash(notConfigured, true)
		}
		a.overlay = &revokeDialog{factory: a.deps.Factory, id: n.ID}
		return nil
	}
	return nil
}

// updateActionKeys shows each tab and sub-tab key in the help only where it applies.
func (a *app) updateActionKeys() {
	n := a.home.node()
	ok := a.active == tabDashboard && n != nil
	live := ok && n.Lifecycle != lifecycleRevoked
	a.keys.Download.SetEnabled(live)
	a.keys.Revoke.SetEnabled(live)
	a.keys.Copy.SetEnabled(ok && n.OnionURL != "")
	d := a.home.detail
	detail := ok && a.home.focus == paneDetail
	cfg := detail && d.tab == tabPorts
	a.keys.Add.SetEnabled(cfg)
	a.keys.Remove.SetEnabled(cfg)
	a.keys.Undo.SetEnabled(cfg)
	a.keys.UndoAll.SetEnabled(cfg)
	a.keys.Push.SetEnabled(cfg)
	a.keys.Edit.SetEnabled(cfg)
	a.keys.Fetch.SetEnabled(detail && (d.tab == tabSysinfo || d.tab == tabInventory))
	a.keys.OpenNode.SetEnabled(a.active == tabEventsLog)
}

func newActionKeys() (dl, cp, rv key.Binding) {
	return key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "download")),
		key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "copy onion")),
		key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "revoke"))
}

// downloadDialog asks for the target folder and runs the verified download.
type downloadDialog struct {
	factory *client.Client
	node    console.NodeView
	input   textinput.Model
	busy    bool
	cancel  context.CancelFunc
	err     string
	done    string // the downloaded binary's path; the dialog then waits for a key or a click
}

func newDownloadDialog(f *client.Client, n console.NodeView) *downloadDialog {
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetWidth(40)
	ti.SetValue("./rhiz0me-" + shortID(n.ID) + "/")
	return &downloadDialog{factory: f, node: n, input: ti}
}

func (d *downloadDialog) Init() tea.Cmd { return nil }
func (d *downloadDialog) title() string { return "Download node " + shortID(d.node.ID) }

func (d *downloadDialog) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case downloadDoneMsg:
		if msg.from != d {
			return d, nil
		}
		d.busy = false
		if msg.err != nil {
			d.err = downloadErrText(msg.err)
			return d, nil
		}
		d.done = msg.bin
		return d, nil
	case tea.MouseClickMsg:
		if d.done != "" {
			return d, closeOverlay
		}
		return d, nil
	case tea.KeyPressMsg:
		switch {
		case d.done != "":
			return d, closeOverlay
		case msg.String() == "esc": // literal: these dialogs take typed text, so q is not Back
			if d.busy {
				d.cancel()
			}
			return d, closeOverlay
		case d.busy:
			return d, nil
		case msg.String() == "enter":
			dir := strings.TrimSpace(d.input.Value())
			if dir == "" {
				d.err = "folder is empty"
				return d, nil
			}
			dir, err := expandHome(dir)
			if err == nil {
				dir, err = filepath.Abs(dir) // the result names the full path
			}
			if err != nil {
				d.err = err.Error()
				return d, nil
			}
			if d.node.ManifestSHA256 == "" {
				d.err = "no Trust DB digest for this node yet, cannot verify"
				return d, nil
			}
			d.busy, d.err = true, ""
			ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
			d.cancel = cancel
			f, id, sum := d.factory, d.node.ID, d.node.ManifestSHA256
			return d, func() tea.Msg {
				defer cancel()
				bin, _, err := f.DownloadVerified(ctx, id, sum, dir)
				return downloadDoneMsg{from: d, bin: bin, err: err}
			}
		}
	}
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(msg)
	return d, cmd
}

// expandHome resolves a leading ~ or ~/, which no shell expands in typed dialog text.
func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve ~: %w", err)
	}
	return filepath.Join(home, path[1:]), nil
}

// downloadErrText names the failed check; ErrTargetExists already names the file.
func downloadErrText(err error) string {
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		if strings.Contains(err.Error(), "node revoked") {
			return "node revoked, download refused"
		}
		return "factory check failed: " + err.Error()
	}
	if errors.Is(err, client.ErrManifestMismatch) || errors.Is(err, client.ErrBinaryMismatch) {
		return "check failed, files removed: " + err.Error()
	}
	return err.Error()
}

func (d *downloadDialog) View() tea.View {
	if d.done != "" {
		return tea.NewView(okStyle.Render("downloaded and verified") + "\n" + lipgloss.Wrap(d.done, 70, "/") +
			"\n\n" + faintStyle.Render("any key or click closes"))
	}
	s := "Folder for node and manifest.json\n" + d.input.View() + "\n"
	switch {
	case d.busy:
		s += "\ndownloading and verifying..."
	case d.err != "":
		s += "\n" + errStyle.Render(d.err)
	}
	return tea.NewView(s + "\n" + faintStyle.Render("enter download  esc cancel"))
}

// revokeDialog confirms and runs DeleteNode; a failure stays visible in the dialog.
type revokeDialog struct {
	factory *client.Client
	id      string
	busy    bool
	err     string
}

func (d *revokeDialog) Init() tea.Cmd { return nil }
func (d *revokeDialog) title() string { return "Revoke node" }

func (d *revokeDialog) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case revokeDoneMsg:
		if msg.from != d {
			return d, nil
		}
		d.busy = false
		if msg.err != nil {
			d.err = msg.err.Error()
			return d, nil
		}
		return d, tea.Batch(closeOverlay, flashCmd("revoked "+shortID(d.id), false))
	case tea.KeyPressMsg:
		if d.busy {
			return d, nil
		}
		switch msg.String() {
		case "y":
			d.busy, d.err = true, ""
			f, id := d.factory, d.id
			return d, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
				defer cancel()
				return revokeDoneMsg{from: d, err: f.DeleteNode(ctx, id)}
			}
		default:
			return d, closeOverlay
		}
	}
	return d, nil
}

func (d *revokeDialog) View() tea.View {
	s := fmt.Sprintf("Revoke node %s?\nthe process keeps running on its host\n", d.id)
	switch {
	case d.busy:
		s += "\nrevoking..."
	case d.err != "":
		s += "\n" + errStyle.Render(d.err)
	}
	return tea.NewView(s + "\n" + faintStyle.Render("y revoke  any other key cancels"))
}
