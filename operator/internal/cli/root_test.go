package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/fakeapate/rhiz0me/operator/internal/identity"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

// Tests run with the shared test identity; TestCommandsFailWithoutIdentity swaps in the real loader.
func init() {
	loadIdentity = func() (identity.Identity, error) { return mtlstest.ID, nil }
}

// TestFlagDefaultsResolveFromConfig verifies the root command sources its --addr and
// --monitor-addr defaults from the resolved operator config, so an environment override
// (and, by the same Load path, the config file) reaches the CLI flags.
func TestFlagDefaultsResolveFromConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // ignore any real ~/.config/rhiz0me/operator.json
	t.Setenv("RHIZ0ME_FACTORY_ADDR", "http://factory.example:9999")
	t.Setenv("RHIZ0ME_MONITOR_ADDR", "http://monitor.example:9999")

	root := NewRootCommand()
	if got := root.PersistentFlags().Lookup("addr").DefValue; got != "http://factory.example:9999" {
		t.Errorf("--addr default = %q, want the env-resolved value", got)
	}
	if got := root.PersistentFlags().Lookup("monitor-addr").DefValue; got != "http://monitor.example:9999" {
		t.Errorf("--monitor-addr default = %q, want the env-resolved value", got)
	}
}

// TestFlagDefaultsFallBackToBuiltins verifies that with no file and no env the flag
// defaults are the built-in addresses.
func TestFlagDefaultsFallBackToBuiltins(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("RHIZ0ME_FACTORY_ADDR", "")
	t.Setenv("RHIZ0ME_MONITOR_ADDR", "")

	root := NewRootCommand()
	if got := root.PersistentFlags().Lookup("addr").DefValue; got != "https://127.0.0.1:8080" {
		t.Errorf("--addr default = %q, want the built-in factory address", got)
	}
	if got := root.PersistentFlags().Lookup("monitor-addr").DefValue; got != "https://127.0.0.1:8090" {
		t.Errorf("--monitor-addr default = %q, want the built-in monitor address", got)
	}
}

func TestRejectsPlainHTTPAddr(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := runErr(t, "nodes", "ls", "--addr", "http://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "factory_addr must be https://, got http://127.0.0.1:1") {
		t.Fatalf("err = %v", err)
	}
}

func TestCommandsFailWithoutIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	loadIdentity = identity.Load
	t.Cleanup(func() { loadIdentity = func() (identity.Identity, error) { return mtlstest.ID, nil } })
	_, err := runErr(t, "nodes", "ls")
	if !errors.Is(err, identity.ErrNoIdentity) {
		t.Fatalf("err = %v, want ErrNoIdentity", err)
	}
}
