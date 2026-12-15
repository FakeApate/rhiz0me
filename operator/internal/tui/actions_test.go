package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
	"github.com/fakeapate/rhiz0me/operator/console"
	"github.com/fakeapate/rhiz0me/operator/internal/factorytest"
	"github.com/fakeapate/rhiz0me/operator/internal/monitortest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

const actionNodeID = "0123456789abcdef"

func sha256Hex(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// newActionApp runs an app whose roster holds n1 (active, with manifestSum and an onion
// address) and n2 (revoked), over the given fake Factory.
func newActionApp(t *testing.T, manifestSum string, ff *factorytest.Fake) app {
	t.Helper()
	mon := monitortest.Start(t, &monitortest.Fake{
		ListFn: func(*monitorv1.ListNodesRequest) (*monitorv1.ListNodesResponse, error) {
			n1, n2 := protoNode(actionNodeID), protoNode("zz-revoked")
			n1.Record.ManifestSha256 = manifestSum
			n1.Record.OnionUrl = "abc.onion"
			n2.Record.Lifecycle = factoryv1.Lifecycle_LIFECYCLE_REVOKED
			return &monitorv1.ListNodesResponse{Nodes: []*monitorv1.Node{n1, n2}}, nil
		},
		WatchTelemetryFn: func(ctx context.Context, s *connect.ServerStream[monitorv1.WatchTelemetryResponse]) error {
			_ = s.Send(&monitorv1.WatchTelemetryResponse{})
			<-ctx.Done()
			return ctx.Err()
		},
	})
	m := client.NewMonitor(mon, mtlstest.ID)
	core := console.New(m)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go core.Run(ctx)
	waitFor(t, func() bool { s := core.Snapshot(); return s.Connected && len(s.Nodes) == 2 })
	d := Deps{Core: core, Monitor: m, Factory: client.New(factorytest.Start(t, ff), mtlstest.ID)}
	a, _ := send(newApp(d), tea.WindowSizeMsg{Width: 120, Height: 30}, updateMsg{})
	return a
}

func artifactFake(manifest, bin []byte) *factorytest.Fake {
	return &factorytest.Fake{
		DownloadFn: func(r *factoryv1.DownloadArtifactRequest, s *connect.ServerStream[factoryv1.ArtifactChunk]) error {
			data := bin
			if r.Kind == factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST {
				data = manifest
			}
			return s.Send(&factoryv1.ArtifactChunk{Data: data})
		},
	}
}

func typeFolder(a app, dir string) app {
	for range 60 { // clear the default
		a, _ = send(a, tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	a, _ = send(a, tea.KeyPressMsg{Code: 'x', Text: dir}) // one key press carries the whole text
	return a
}

func TestDownloadDialogDefaultsAndWrites(t *testing.T) {
	bin := []byte("binary")
	man := []byte(fmt.Sprintf(`{"binary_sha256":%q}`, sha256Hex(bin)))
	a := newActionApp(t, sha256Hex(man), artifactFake(man, bin))
	a, _ = send(a, press("d"))
	if c := content(a); !strings.Contains(c, "./rhiz0me-01234567/") {
		t.Fatalf("default folder missing:\n%s", c)
	}
	dir := filepath.Join(t.TempDir(), "out")
	a = typeFolder(a, dir)
	a, cmd := send(a, press("enter"))
	a = runAllCmds(a, cmd)
	for _, f := range []string{"node", "manifest.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s not written: %v", f, err)
		}
	}
	if d := a.overlay.(*downloadDialog); d.done != filepath.Join(dir, "node") {
		t.Fatalf("done %q", d.done)
	}
	a, _ = send(a, clearFlashMsg{seq: a.flashSeq}) // the result outlives a status bar message
	if c := content(a); !strings.Contains(c, "downloaded and verified") {
		t.Fatalf("result not shown:\n%s", c)
	}
	a, cmd = send(a, press("x"))
	if a = runAllCmds(a, cmd); a.overlay != nil {
		t.Fatal("a key did not close the result")
	}
}

func TestDownloadMismatchShowsCheck(t *testing.T) {
	bin := []byte("binary")
	man := []byte(fmt.Sprintf(`{"binary_sha256":%q}`, sha256Hex(bin)))
	a := newActionApp(t, sha256Hex([]byte("other")), artifactFake(man, bin))
	a, _ = send(a, press("d"))
	dir := filepath.Join(t.TempDir(), "out")
	a = typeFolder(a, dir)
	a, cmd := send(a, press("enter"))
	a = runAllCmds(a, cmd)
	if c := content(a); !strings.Contains(c, "manifest does not match the Trust DB record") {
		t.Fatalf("check not shown:\n%s", c)
	}
	if _, err := os.Stat(filepath.Join(dir, "node")); err == nil {
		t.Fatal("node written despite mismatch")
	}
}

func TestDownloadHiddenForRevoked(t *testing.T) {
	a := newActionApp(t, "x", artifactFake(nil, nil))
	if h := footerLine(a.tabs()[a.active].footer(a.keys)); !strings.Contains(h, "download") {
		t.Fatalf("download missing on an active node:\n%s", h)
	}
	a, _ = send(a, press("down"), press("d"))
	if a.home.selected != "zz-revoked" || a.overlay != nil {
		t.Fatalf("selected %q, overlay %v", a.home.selected, a.overlay)
	}
	h := footerLine(a.tabs()[a.active].footer(a.keys))
	if strings.Contains(h, "download") || strings.Contains(h, "revoke") {
		t.Fatalf("help offers download or revoke on a revoked node:\n%s", h)
	}
}

func TestRevokeConfirm(t *testing.T) {
	var calls atomic.Int32
	var last atomic.Value
	var fail atomic.Bool
	ff := &factorytest.Fake{
		DeleteFn: func(r *factoryv1.DeleteNodeRequest) (*factoryv1.DeleteNodeResponse, error) {
			calls.Add(1)
			last.Store(r.Id)
			if fail.Load() {
				return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("boom"))
			}
			return &factoryv1.DeleteNodeResponse{}, nil
		},
	}
	a := newActionApp(t, "x", ff)
	a, _ = send(a, press("R"))
	c := content(a)
	if !strings.Contains(c, actionNodeID) || !strings.Contains(c, "the process keeps running on its host") {
		t.Fatalf("confirm text:\n%s", c)
	}
	a, cmd0 := send(a, press("n"))
	a = runAllCmds(a, cmd0)
	if a.overlay != nil || calls.Load() != 0 {
		t.Fatalf("n: overlay %v, calls %d", a.overlay, calls.Load())
	}
	fail.Store(true)
	a, _ = send(a, press("R"))
	a, cmd := send(a, press("y"))
	a = runAllCmds(a, cmd)
	if a.overlay == nil || !strings.Contains(content(a), "boom") {
		t.Fatalf("error not in dialog:\n%s", content(a))
	}
	fail.Store(false)
	a, cmd = send(a, press("n")) // cancel the failed dialog, retry
	a = runAllCmds(a, cmd)
	a, _ = send(a, press("R"))
	a, cmd = send(a, press("y"))
	a = runAllCmds(a, cmd)
	if a.overlay != nil || last.Load() != actionNodeID {
		t.Fatalf("overlay %v, last %v", a.overlay, last.Load())
	}
	if calls.Load() != 2 {
		t.Fatalf("calls %d, want 2 (one failure, one success)", calls.Load())
	}
}

func TestCopyOnion(t *testing.T) {
	a := newActionApp(t, "x", artifactFake(nil, nil))
	want := a.home.node().OnionURL
	if want == "" {
		t.Fatal("fixture has no onion url")
	}
	_, cmd := send(a, press("c"))
	b, ok := cmd().(tea.BatchMsg) // clipboard first, then the flash timer (not run: it sleeps)
	if !ok || len(b) < 1 {
		t.Fatal("no batch")
	}
	if !reflect.DeepEqual(b[0](), tea.SetClipboard(want)()) {
		t.Fatal("first command is not the clipboard set for the onion url")
	}
}

func TestDownloadDialogErrors(t *testing.T) {
	bin := []byte("binary")
	good := []byte(fmt.Sprintf(`{"binary_sha256":%q}`, sha256Hex(bin)))
	badBin := []byte(fmt.Sprintf(`{"binary_sha256":%q}`, sha256Hex([]byte("else"))))
	var calls atomic.Int32
	counting := func(f *factorytest.Fake) *factorytest.Fake {
		inner := f.DownloadFn
		f.DownloadFn = func(r *factoryv1.DownloadArtifactRequest, s *connect.ServerStream[factoryv1.ArtifactChunk]) error {
			calls.Add(1)
			return inner(r, s)
		}
		return f
	}
	refused := &factorytest.Fake{DownloadFn: func(*factoryv1.DownloadArtifactRequest, *connect.ServerStream[factoryv1.ArtifactChunk]) error {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("node revoked"))
	}}
	diskCheck := &factorytest.Fake{DownloadFn: func(*factoryv1.DownloadArtifactRequest, *connect.ServerStream[factoryv1.ArtifactChunk]) error {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("binary digest mismatch"))
	}}
	tests := []struct {
		name      string
		digest    string
		fake      *factorytest.Fake
		want      string
		wantCalls int32
	}{
		{"empty digest", "", counting(artifactFake(good, bin)), "no Trust DB digest for this node yet, cannot verify", 0},
		{"binary mismatch", sha256Hex(badBin), counting(artifactFake(badBin, bin)), "binary does not match its manifest", 2},
		{"revoked race", "x", refused, "node revoked, download refused", 0},
		{"factory disk check", "x", diskCheck, "factory check failed", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			a := newActionApp(t, tc.digest, tc.fake)
			a, _ = send(a, press("d"))
			dir := filepath.Join(t.TempDir(), "out")
			a = typeFolder(a, dir)
			a, cmd := send(a, press("enter"))
			a = runAllCmds(a, cmd)
			if c := content(a); !strings.Contains(c, tc.want) {
				t.Fatalf("want %q in:\n%s", tc.want, c)
			}
			if calls.Load() != tc.wantCalls {
				t.Fatalf("download calls %d, want %d", calls.Load(), tc.wantCalls)
			}
			for _, f := range []string{"node", "manifest.json"} {
				if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
					t.Fatalf("%s left behind", f)
				}
			}
		})
	}
	t.Run("nil factory", func(t *testing.T) {
		a := newActionApp(t, "x", artifactFake(good, bin))
		a.deps.Factory = nil
		for _, k := range []string{"d", "R"} {
			a2, _ := send(a, press(k))
			if a2.overlay != nil || a2.flashText != notConfigured {
				t.Fatalf("%s: overlay %v, flash %q", k, a2.overlay, a2.flashText)
			}
		}
	})
}

func TestStaleDownloadResultIgnoredByRevokeDialog(t *testing.T) {
	a := newActionApp(t, "x", artifactFake(nil, nil))
	a, _ = send(a, press("R"))
	rd := a.overlay.(*revokeDialog)
	rd.busy = true
	a, _ = send(a, downloadDoneMsg{from: nil})
	a, _ = send(a, revokeDoneMsg{from: &revokeDialog{}})
	if a.overlay != rd || !rd.busy {
		t.Fatal("foreign result changed the revoke dialog")
	}
}

func TestNodeRemovalClosesDownloadDialog(t *testing.T) {
	a := newActionApp(t, "x", &factorytest.Fake{})
	a, _ = send(a, press("d"))
	if _, ok := a.overlay.(*downloadDialog); !ok {
		t.Fatalf("overlay %T", a.overlay)
	}
	a.snap.Nodes = nil
	a, _ = send(a, tickMsg{})
	if a.overlay != nil {
		t.Fatalf("dialog for a removed node stays open: %T", a.overlay)
	}
}

func TestDownloadResolvesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir()) // an unresolved ~ would be created here
	bin := []byte("binary")
	man := []byte(fmt.Sprintf(`{"binary_sha256":%q}`, sha256Hex(bin)))
	a := newActionApp(t, sha256Hex(man), artifactFake(man, bin))
	a, _ = send(a, press("d"))
	a = typeFolder(a, "~/out")
	a, cmd := send(a, press("enter"))
	a = runAllCmds(a, cmd)
	dir := filepath.Join(home, "out")
	if _, err := os.Stat(filepath.Join(dir, "node")); err != nil {
		t.Fatalf("node not in the home folder: %v", err)
	}
	if d := a.overlay.(*downloadDialog); d.done != filepath.Join(dir, "node") {
		t.Fatalf("done %q does not name %s", d.done, dir)
	}
}
