// Package config is the operator's single source of runtime configuration. Both the
// operatorctl CLI and the TUI read it at startup via Load, which resolves
// defaults < config file < environment (the CLI then lets an explicit flag win, so the
// full precedence is flags > env > file > defaults).
//
// The config file is JSON at os.UserConfigDir()/rhiz0me/operator.json (Linux
// ~/.config/rhiz0me/operator.json). It lets the operator be pointed at a different
// environment (a remote monitor over WireGuard, a slow link) without rebuilding or
// hand-setting env vars.
package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fakeapate/rhiz0me/operator/internal/identity"
)

// Config is the operator's resolved runtime configuration. Every field is comparable,
// so callers (and tests) can compare two Configs with ==.
type Config struct {
	FactoryAddr  string        // factory_addr  / RHIZ0ME_FACTORY_ADDR / --addr
	MonitorAddr  string        // monitor_addr  / RHIZ0ME_MONITOR_ADDR / --monitor-addr
	RPCTimeout   time.Duration // rpc_timeout   / RHIZ0ME_RPC_TIMEOUT   (0 = no deadline; unary calls only)
	RetryBackoff time.Duration // retry_backoff / RHIZ0ME_RETRY_BACKOFF (stream reconnect delay)
	StreamBuffer int           // stream_buffer / RHIZ0ME_STREAM_BUFFER (server-stream channel capacity)
	EventCap     int           // event_cap     / RHIZ0ME_EVENT_CAP     (live event-log size)
}

// Defaults are the built-in values used when neither the file nor the environment sets a
// field. They preserve the operator's historical hardcoded behaviour.
func Defaults() Config {
	return Config{
		FactoryAddr:  addrOr(identity.FactoryAddr(), "https://127.0.0.1:8080"),
		MonitorAddr:  addrOr(identity.MonitorAddr(), "https://127.0.0.1:8090"),
		RPCTimeout:   0,
		RetryBackoff: 2 * time.Second,
		StreamBuffer: 64,
		EventCap:     200,
	}
}

func addrOr(minted, fallback string) string {
	if minted != "" {
		return minted
	}
	return fallback
}

// Validate rejects any address that is not https://; there is no plaintext mode.
func (c Config) Validate() error {
	for _, a := range []struct{ name, addr string }{{"factory_addr", c.FactoryAddr}, {"monitor_addr", c.MonitorAddr}} {
		if !strings.HasPrefix(a.addr, "https://") {
			return fmt.Errorf("%s must be https://, got %s", a.name, a.addr)
		}
	}
	return nil
}

// Path is the config file location: os.UserConfigDir()/rhiz0me/operator.json.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "rhiz0me", "operator.json"), nil
}

// Load resolves the operator config: start from Defaults, overlay the config file, then
// overlay the environment. A missing file is not an error (defaults stand); a malformed
// file is logged and ignored rather than crashing the app. The CLI applies any explicit
// flags on top of the returned Config.
func Load() Config {
	c := Defaults()
	applyFile(&c)
	applyEnv(&c)
	return c
}

// duration reads a time.Duration from a human string ("2s", "30s") in JSON, matching
// the MONITOR_SYNC_INTERVAL style used by the services.
type duration time.Duration

func (d *duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = duration(parsed)
	return nil
}

// fileConfig is the on-disk shape. Pointer fields distinguish "absent" (leave the default)
// from "present" (override, even with a zero value).
type fileConfig struct {
	FactoryAddr  *string   `json:"factory_addr,omitempty"`
	MonitorAddr  *string   `json:"monitor_addr,omitempty"`
	RPCTimeout   *duration `json:"rpc_timeout,omitempty"`
	RetryBackoff *duration `json:"retry_backoff,omitempty"`
	StreamBuffer *int      `json:"stream_buffer,omitempty"`
	EventCap     *int      `json:"event_cap,omitempty"`
}

// applyFile overlays the config file onto c. Missing file: no-op. Malformed file: log and
// no-op (defaults stand).
func applyFile(c *Config) {
	p, err := Path()
	if err != nil {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var fc fileConfig
	if err := json.Unmarshal(b, &fc); err != nil {
		log.Printf("operator: ignoring malformed config %s: %v", p, err)
		return
	}
	if fc.FactoryAddr != nil {
		c.FactoryAddr = *fc.FactoryAddr
	}
	if fc.MonitorAddr != nil {
		c.MonitorAddr = *fc.MonitorAddr
	}
	if fc.RPCTimeout != nil {
		c.RPCTimeout = time.Duration(*fc.RPCTimeout)
	}
	if fc.RetryBackoff != nil {
		c.RetryBackoff = time.Duration(*fc.RetryBackoff)
	}
	if fc.StreamBuffer != nil {
		c.StreamBuffer = *fc.StreamBuffer
	}
	if fc.EventCap != nil {
		c.EventCap = *fc.EventCap
	}
}

// applyEnv overlays RHIZ0ME_* environment variables onto c.
func applyEnv(c *Config) {
	c.FactoryAddr = envOr("RHIZ0ME_FACTORY_ADDR", c.FactoryAddr)
	c.MonitorAddr = envOr("RHIZ0ME_MONITOR_ADDR", c.MonitorAddr)
	c.RPCTimeout = envDuration("RHIZ0ME_RPC_TIMEOUT", c.RPCTimeout)
	c.RetryBackoff = envDuration("RHIZ0ME_RETRY_BACKOFF", c.RetryBackoff)
	c.StreamBuffer = envInt("RHIZ0ME_STREAM_BUFFER", c.StreamBuffer)
	c.EventCap = envInt("RHIZ0ME_EVENT_CAP", c.EventCap)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}
