package registry

import "testing"

func TestLoadConfigDefaults(t *testing.T) {
	// Clear every RHIZ0ME_* var so we observe the built-in defaults.
	for _, k := range []string{"RHIZ0ME_DB", "RHIZ0ME_DATA", "RHIZ0ME_AUTHDIR", "RHIZ0ME_CREDGEN", "RHIZ0ME_CARGO", "RHIZ0ME_ADDR", "RHIZ0ME_KEY", "RHIZ0ME_PUBDIR", "RHIZ0ME_MONITOR_PUB"} {
		t.Setenv(k, "")
	}
	cfg := LoadConfig()
	if cfg.DBPath != "rhiz0me.db" {
		t.Errorf("DBPath = %q, want rhiz0me.db", cfg.DBPath)
	}
	if cfg.DataRoot != "data/nodes" {
		t.Errorf("DataRoot = %q, want data/nodes", cfg.DataRoot)
	}
	if cfg.Addr != "127.0.0.1:8080" {
		t.Errorf("Addr = %q, want 127.0.0.1:8080", cfg.Addr)
	}
	if cfg.AuthDir != "" {
		t.Errorf("AuthDir = %q, want empty", cfg.AuthDir)
	}
	if cfg.Credgen != "" {
		t.Errorf("Credgen = %q, want empty (no default)", cfg.Credgen)
	}
	if cfg.Cargo != "" {
		t.Errorf("Cargo = %q, want empty (no default)", cfg.Cargo)
	}
	if cfg.KeyPath != "/factory-key/factory.key" || cfg.PubDir != "/factory-pub" || cfg.MonitorPub != "/monitor-pub/monitor.pub" {
		t.Errorf("mtls defaults wrong: %+v", cfg)
	}
	if got := operatorsPath(cfg); got != "/factory-pub/operators" {
		t.Errorf("operatorsPath = %q", got)
	}
}

func TestLoadConfigReadsEnv(t *testing.T) {
	t.Setenv("RHIZ0ME_DB", "/trust/rhiz0me.db")
	t.Setenv("RHIZ0ME_DATA", "/artifacts/nodes")
	t.Setenv("RHIZ0ME_AUTHDIR", "/vault")
	t.Setenv("RHIZ0ME_CREDGEN", "/bin/credgen")
	t.Setenv("RHIZ0ME_CARGO", "/src/node/Cargo.toml")
	cfg := LoadConfig()
	if cfg.DBPath != "/trust/rhiz0me.db" || cfg.DataRoot != "/artifacts/nodes" || cfg.AuthDir != "/vault" {
		t.Fatalf("env not read: %+v", cfg)
	}
	if cfg.Credgen != "/bin/credgen" || cfg.Cargo != "/src/node/Cargo.toml" {
		t.Fatalf("credgen/cargo env not read: %+v", cfg)
	}
}
