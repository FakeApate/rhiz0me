package mtls

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pubOf(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func TestLoadOrCreateKeyCreatesOnce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "k.key")
	a, err := LoadOrCreateKey(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateKey(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("second call returned a different key")
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", st.Mode().Perm())
	}
}

func TestLoadOrCreateKeyRefusesMalformed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "k.key")
	junk := []byte("not a pem key\n")
	if err := os.WriteFile(p, junk, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(p); err == nil {
		t.Fatal("expected error")
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, junk) {
		t.Fatal("malformed key file was modified")
	}
}

func TestParsePinsSkipsBadLines(t *testing.T) {
	good := pubOf(newKey(t))
	other := pubOf(newKey(t))
	short := FormatPin("short", ed25519.PublicKey(make([]byte, 31)))
	in := strings.Join([]string{
		FormatPin("alice", good),
		"bob !!!notbase64!!!",
		short,
		FormatPin("alice", other),
	}, "\n")
	logs := 0
	pins := ParsePins(strings.NewReader(in), func(string, ...any) { logs++ })
	if len(pins) != 1 || !bytes.Equal(pins["alice"], good) {
		t.Fatalf("pins = %v, want only first alice", pins)
	}
	if logs != 3 {
		t.Fatalf("logf called %d times, want 3", logs)
	}
}

func TestReadPinsMissingFileIsEmpty(t *testing.T) {
	pins, err := ReadPins(filepath.Join(t.TempDir(), "nope"))
	if err != nil || len(pins) != 0 {
		t.Fatalf("pins=%v err=%v", pins, err)
	}
}

func TestWritePubRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "monitor.pub")
	pub := pubOf(newKey(t))
	if err := WritePub(p, "monitor", pub); err != nil {
		t.Fatal(err)
	}
	pins, err := ReadPins(p)
	if err != nil || !bytes.Equal(pins["monitor"], pub) {
		t.Fatalf("pins=%v err=%v", pins, err)
	}
}

func TestHandshake(t *testing.T) {
	dir := t.TempDir()
	pinFile := filepath.Join(dir, "operators")
	serverKey := newKey(t)
	listed := newKey(t)
	unlisted := newKey(t)
	if err := os.WriteFile(pinFile, []byte(FormatPin("listed", pubOf(listed))+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowed := func() (Pins, error) { return ReadPins(pinFile) }
	scfg, err := ServerConfig(serverKey, allowed)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", scfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 1)
				c.Read(buf) // drives the handshake; TLS 1.3 reports client-cert failures here
			}()
		}
	}()

	// dial performs the handshake and one read so TLS 1.3 post-handshake alerts surface.
	dial := func(cfg *tls.Config) (*tls.ConnectionState, error) {
		c, err := tls.Dial("tcp", ln.Addr().String(), cfg)
		if err != nil {
			return nil, err
		}
		defer c.Close()
		if _, err := c.Write([]byte("x")); err != nil {
			return nil, err
		}
		if _, err := c.Read(make([]byte, 1)); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		cs := c.ConnectionState()
		return &cs, nil
	}
	client := func(k ed25519.PrivateKey, srv ed25519.PublicKey) *tls.Config {
		c, err := ClientConfig(k, "localhost", func() (ed25519.PublicKey, error) { return srv, nil })
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	cs, err := dial(client(listed, pubOf(serverKey)))
	if err != nil {
		t.Fatalf("listed client rejected: %v", err)
	}
	if cs.Version != tls.VersionTLS13 {
		t.Fatalf("version = %x", cs.Version)
	}

	if _, err := dial(client(unlisted, pubOf(serverKey))); err == nil {
		t.Fatal("unlisted client accepted")
	}

	noCert := client(listed, pubOf(serverKey))
	noCert.GetClientCertificate = nil
	noCert.Certificates = nil
	if _, err := dial(noCert); err == nil {
		t.Fatal("client without certificate accepted")
	}

	if _, err := dial(client(listed, pubOf(newKey(t)))); err == nil {
		t.Fatal("client pinning wrong server key connected")
	}

	f, err := os.OpenFile(pinFile, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(FormatPin("late", pubOf(unlisted)) + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := dial(client(unlisted, pubOf(serverKey))); err != nil {
		t.Fatalf("newly pinned client rejected: %v", err)
	}
}

func TestRevocationBeatsSessionResumption(t *testing.T) {
	pinFile := filepath.Join(t.TempDir(), "operators")
	serverKey, clientKey := newKey(t), newKey(t)
	if err := os.WriteFile(pinFile, []byte(FormatPin("op", pubOf(clientKey))+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scfg, err := ServerConfig(serverKey, func() (Pins, error) { return ReadPins(pinFile) })
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", scfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.Read(make([]byte, 1))
				c.Write([]byte("y"))
			}()
		}
	}()
	ccfg, err := ClientConfig(clientKey, "localhost", func() (ed25519.PublicKey, error) { return pubOf(serverKey), nil })
	if err != nil {
		t.Fatal(err)
	}
	ccfg.ClientSessionCache = tls.NewLRUClientSessionCache(4)
	var resumed bool
	dial := func() error {
		c, err := tls.Dial("tcp", ln.Addr().String(), ccfg)
		if err != nil {
			return err
		}
		defer c.Close()
		resumed = c.ConnectionState().DidResume
		if _, err := c.Write([]byte("x")); err != nil {
			return err
		}
		_, err = c.Read(make([]byte, 1)) // also consumes the session ticket
		return err
	}
	if err := dial(); err != nil {
		t.Fatal(err)
	}
	if err := dial(); err != nil { // second dial resumes
		t.Fatal(err)
	}
	if !resumed {
		t.Fatal("second dial did not resume; the test proves nothing")
	}
	if err := os.WriteFile(pinFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := dial(); err == nil {
		t.Fatal("revoked client resumed a session")
	}
}
