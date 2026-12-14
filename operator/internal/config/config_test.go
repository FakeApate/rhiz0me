package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// isolate points os.UserConfigDir at a temp dir and clears every operator env var,
// so a test sees a clean slate (no file, no env) and Path() resolves under the temp dir.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, k := range []string{
		"RHIZ0ME_FACTORY_ADDR", "RHIZ0ME_MONITOR_ADDR", "RHIZ0ME_RPC_TIMEOUT",
		"RHIZ0ME_RETRY_BACKOFF", "RHIZ0ME_STREAM_BUFFER", "RHIZ0ME_EVENT_CAP",
		"RHIZ0ME_WINDOW_WIDTH", "RHIZ0ME_WINDOW_HEIGHT", "RHIZ0ME_THEME", "RHIZ0ME_LIVE_UPDATES",
	} {
		t.Setenv(k, "")
	}
	return dir
}

// writeConfig drops a config file at the path Load() reads under dir.
func writeConfig(t *testing.T, dir, body string) {
	t.Helper()
	sub := filepath.Join(dir, "rhiz0me")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "operator.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDefaults(t *testing.T) {
	d := Defaults()
	if d.FactoryAddr != "https://127.0.0.1:8080" {
		t.Errorf("FactoryAddr = %q, want https://127.0.0.1:8080", d.FactoryAddr)
	}
	if d.MonitorAddr != "https://127.0.0.1:8090" {
		t.Errorf("MonitorAddr = %q, want https://127.0.0.1:8090", d.MonitorAddr)
	}
	if d.RPCTimeout != 0 {
		t.Errorf("RPCTimeout = %v, want 0 (no deadline)", d.RPCTimeout)
	}
	if d.RetryBackoff != 2*time.Second {
		t.Errorf("RetryBackoff = %v, want 2s", d.RetryBackoff)
	}
	if d.StreamBuffer != 64 {
		t.Errorf("StreamBuffer = %d, want 64", d.StreamBuffer)
	}
	if d.EventCap != 200 {
		t.Errorf("EventCap = %d, want 200", d.EventCap)
	}
}

func TestPathUsesXDGConfigHome(t *testing.T) {
	dir := isolate(t)
	p, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "rhiz0me", "operator.json")
	if p != want {
		t.Errorf("Path() = %q, want %q", p, want)
	}
}

func TestLoadNoFileReturnsDefaults(t *testing.T) {
	isolate(t)
	if got := Load(); got != Defaults() {
		t.Errorf("Load() with no file = %+v, want defaults %+v", got, Defaults())
	}
}

func TestLoadFileOverlaysDefaults(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, `{"monitor_addr":"http://10.0.0.5:8090","retry_backoff":"5s","event_cap":50}`)
	got := Load()
	if got.MonitorAddr != "http://10.0.0.5:8090" {
		t.Errorf("MonitorAddr = %q, want overlaid value", got.MonitorAddr)
	}
	if got.RetryBackoff != 5*time.Second {
		t.Errorf("RetryBackoff = %v, want 5s", got.RetryBackoff)
	}
	if got.EventCap != 50 {
		t.Errorf("EventCap = %d, want 50", got.EventCap)
	}
	// Keys absent from the file keep their defaults.
	if got.FactoryAddr != Defaults().FactoryAddr {
		t.Errorf("FactoryAddr = %q, want default %q", got.FactoryAddr, Defaults().FactoryAddr)
	}
	if got.StreamBuffer != Defaults().StreamBuffer {
		t.Errorf("StreamBuffer = %d, want default %d", got.StreamBuffer, Defaults().StreamBuffer)
	}
}

func TestLoadEnvOverridesFile(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, `{"monitor_addr":"http://from-file:8090"}`)
	t.Setenv("RHIZ0ME_MONITOR_ADDR", "http://from-env:8090")
	if got := Load().MonitorAddr; got != "http://from-env:8090" {
		t.Errorf("MonitorAddr = %q, want env to win over file", got)
	}
}

func TestLoadEnvParsesTypedValues(t *testing.T) {
	isolate(t)
	t.Setenv("RHIZ0ME_RPC_TIMEOUT", "15s")
	t.Setenv("RHIZ0ME_STREAM_BUFFER", "128")
	got := Load()
	if got.RPCTimeout != 15*time.Second {
		t.Errorf("RPCTimeout = %v, want 15s", got.RPCTimeout)
	}
	if got.StreamBuffer != 128 {
		t.Errorf("StreamBuffer = %d, want 128", got.StreamBuffer)
	}
}

func TestLoadMalformedFileFallsBackToDefaults(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, `{not valid json`)
	if got := Load(); got != Defaults() {
		t.Errorf("Load() with malformed file = %+v, want defaults", got)
	}
}

func TestLoadIgnoresRemovedGUIKeys(t *testing.T) {
	dir := isolate(t)
	writeConfig(t, dir, `{"monitor_addr":"http://m:1","theme":"x","window_width":1,"session_columns":"[]"}`)
	if got := Load().MonitorAddr; got != "http://m:1" {
		t.Errorf("MonitorAddr = %q, want http://m:1", got)
	}
}

func TestValidateRejectsHTTP(t *testing.T) {
	c := Defaults()
	c.FactoryAddr = "http://127.0.0.1:8080"
	if err := c.Validate(); err == nil || err.Error() != "factory_addr must be https://, got http://127.0.0.1:8080" {
		t.Fatalf("Validate() = %v", err)
	}
	c = Defaults()
	c.MonitorAddr = "ws://x"
	if err := c.Validate(); err == nil || err.Error() != "monitor_addr must be https://, got ws://x" {
		t.Fatalf("Validate() = %v", err)
	}
	if err := Defaults().Validate(); err != nil {
		t.Fatalf("defaults must validate: %v", err)
	}
}
