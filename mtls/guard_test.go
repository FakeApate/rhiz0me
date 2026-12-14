package mtls

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeAtomic replaces path via rename so a sweep never reads a truncated file.
func writeAtomic(t *testing.T, path string, b []byte) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// guardSetup serves a streaming handler behind ServerConfig and Guard, with a pin file holding
// the client key. It returns the open stream reader and the pin file path.
func guardSetup(t *testing.T) (*bufio.Reader, string) {
	t.Helper()
	srvKey, cliKey := newKey(t), newKey(t)
	pinFile := filepath.Join(t.TempDir(), "operators")
	writePin := func() {
		writeAtomic(t, pinFile, []byte(FormatPin("alice", pubOf(cliKey))+"\n"))
	}
	writePin()
	allowed := func() (Pins, error) { return ReadPins(pinFile) }

	g := NewGuard(allowed, t.Logf)
	cfg, err := ServerConfig(srvKey, allowed)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for {
			if _, err := fmt.Fprintln(w, "tick"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}))
	srv.TLS = cfg
	srv.Config.ConnState = g.ConnState
	srv.StartTLS()
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.Run(ctx, 100*time.Millisecond); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	ccfg, err := ClientConfig(cliKey, "localhost", func() (ed25519.PublicKey, error) { return pubOf(srvKey), nil })
	if err != nil {
		t.Fatal(err)
	}
	c := HTTPClient(ccfg)
	t.Cleanup(c.CloseIdleConnections)
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	r := bufio.NewReader(resp.Body)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	return r, pinFile
}

func TestGuardClosesRevokedStream(t *testing.T) {
	r, pinFile := guardSetup(t)
	writeAtomic(t, pinFile, nil)
	errc := make(chan error, 1)
	go func() {
		for {
			if _, err := r.ReadString('\n'); err != nil {
				errc <- err
				return
			}
		}
	}()
	select {
	case <-errc:
	case <-time.After(time.Second):
		t.Fatal("stream of revoked peer still open after 1s")
	}
}

func TestGuardKeepsListedPeer(t *testing.T) {
	r, pinFile := guardSetup(t)
	b, _ := os.ReadFile(pinFile)
	writeAtomic(t, pinFile, append([]byte("# touched\n"), b...))
	end := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(end) {
		if _, err := r.ReadString('\n'); err != nil {
			t.Fatalf("stream of listed peer ended: %v", err)
		}
	}
}
