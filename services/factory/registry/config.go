package registry

import "os"

// Config is the registry's runtime configuration, read from the environment by
// LoadConfig. Both `serve` (the HTTP service) and the offline `nodes` commands use
// it, so they agree on where the trust DB, the node data root, the shared vault, and
// the build inputs live.
type Config struct {
	DBPath   string // RHIZ0ME_DB: SQLite trust DB
	DataRoot string // RHIZ0ME_DATA: root under which each <id>/ node folder is written
	AuthDir  string // RHIZ0ME_AUTHDIR: shared vault for client-auth creds; empty disables publishing
	Credgen  string // RHIZ0ME_CREDGEN (or `nodes build --credgen`): credgen executable; no default
	Cargo    string // RHIZ0ME_CARGO (or `nodes build --cargo`): node crate Cargo.toml; no default
	Addr     string // RHIZ0ME_ADDR: serve listen address
}

// LoadConfig reads the registry configuration from the environment. DBPath, DataRoot
// and Addr fall back to sensible built-in defaults; the credgen and node Cargo.toml
// paths deliberately have none (a wrong relative guess is worse than a clear error),
// so they must come from RHIZ0ME_CREDGEN/RHIZ0ME_CARGO or `nodes build --credgen/--cargo`.
func LoadConfig() Config {
	return Config{
		DBPath:   envOr("RHIZ0ME_DB", "rhiz0me.db"),
		DataRoot: envOr("RHIZ0ME_DATA", "data/nodes"),
		AuthDir:  os.Getenv("RHIZ0ME_AUTHDIR"),
		Credgen:  os.Getenv("RHIZ0ME_CREDGEN"),
		Cargo:    os.Getenv("RHIZ0ME_CARGO"),
		Addr:     envOr("RHIZ0ME_ADDR", "127.0.0.1:8080"),
	}
}

// envOr returns the environment value for key, or fallback when it is unset/empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
