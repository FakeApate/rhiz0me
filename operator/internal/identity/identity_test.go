package identity

import (
	"errors"
	"testing"
)

func TestLoadNoIdentity(t *testing.T) {
	if _, err := Load(); !errors.Is(err, ErrNoIdentity) {
		t.Fatalf("Load() error = %v, want ErrNoIdentity", err)
	}
}

func TestAddrsEmptyInRepo(t *testing.T) {
	if FactoryAddr() != "" || MonitorAddr() != "" {
		t.Fatalf("repo minted.go must carry no addresses, got %q %q", FactoryAddr(), MonitorAddr())
	}
}
