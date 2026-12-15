package registry

import (
	"os"
	"path/filepath"
)

// Config is the registry's runtime configuration, read from the environment by
// LoadConfig. Both `serve` (the HTTP service) and the offline `nodes` commands use
// it, so they agree on where the trust DB, the node data root, the shared vault, and
// the build inputs live.
type Config struct {
	DBPath     string // RHIZ0ME_DB: SQLite trust DB
	DataRoot   string // RHIZ0ME_DATA: root under which each <id>/ node folder is written
	AuthDir    string // RHIZ0ME_AUTHDIR: shared vault for client-auth creds; empty disables publishing
	Credgen    string // RHIZ0ME_CREDGEN (or `nodes build --credgen`): credgen executable; no default
	Cargo      string // RHIZ0ME_CARGO (or `nodes build --cargo`): node crate Cargo.toml; no default
	Addr       string // RHIZ0ME_ADDR: serve listen address
	KeyPath    string // RHIZ0ME_KEY: the Factory's Ed25519 private key, created on first start
	PubDir     string // RHIZ0ME_PUBDIR: holds factory.pub and the operators pin file
	MonitorPub string // RHIZ0ME_MONITOR_PUB: the Monitor's pin file
}

// LoadConfig reads the registry configuration from the environment. DBPath, DataRoot
// and Addr fall back to sensible built-in defaults; the credgen and node Cargo.toml
// paths deliberately have none (a wrong relative guess is worse than a clear error),
// so they must come from RHIZ0ME_CREDGEN/RHIZ0ME_CARGO or `nodes build --credgen/--cargo`.
func LoadConfig() Config {
	return Config{
		DBPath:     envOr("RHIZ0ME_DB", "rhiz0me.db"),
		DataRoot:   envOr("RHIZ0ME_DATA", "data/nodes"),
		AuthDir:    os.Getenv("RHIZ0ME_AUTHDIR"),
		Credgen:    os.Getenv("RHIZ0ME_CREDGEN"),
		Cargo:      os.Getenv("RHIZ0ME_CARGO"),
		Addr:       envOr("RHIZ0ME_ADDR", "127.0.0.1:8080"),
		KeyPath:    envOr("RHIZ0ME_KEY", "/factory-key/factory.key"),
		PubDir:     envOr("RHIZ0ME_PUBDIR", "/factory-pub"),
		MonitorPub: envOr("RHIZ0ME_MONITOR_PUB", "/monitor-pub/monitor.pub"),
	}
}

// operatorsPath is the pin file listing the operators allowed to call the Factory.
func operatorsPath(cfg Config) string { return filepath.Join(cfg.PubDir, "operators") }

// envOr returns the environment value for key, or fallback when it is unset/empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
