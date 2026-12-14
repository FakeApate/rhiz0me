package probe

import (
	"errors"
	"maps"
	"testing"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

func TestNormalizePortsAcceptsNodeTargets(t *testing.T) {
	got, err := normalizePorts(map[string]string{
		"8080": "127.0.0.1:3000",
		"8443": "http://127.0.0.1:3000",
		"9000": "http://[::1]:80",
	}, 80)
	if err != nil {
		t.Fatalf("normalizePorts: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %v, want 3 entries", got)
	}
}

func TestNormalizePortsCanonicalizesKeys(t *testing.T) {
	got, err := normalizePorts(map[string]string{"08080": "127.0.0.1:3000", "+9000": "127.0.0.1:4000"}, 80)
	if err != nil {
		t.Fatalf("normalizePorts: %v", err)
	}
	want := map[string]string{"8080": "127.0.0.1:3000", "9000": "127.0.0.1:4000"}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNormalizePortsRejects(t *testing.T) {
	for name, ports := range map[string]map[string]string{
		"reserved":         {"80": "127.0.0.1:3000"},
		"reserved padded":  {"080": "127.0.0.1:3000"},
		"bad key":          {"web": "127.0.0.1:3000"},
		"out of range":     {"70000": "127.0.0.1:3000"},
		"duplicate":        {"8080": "127.0.0.1:1", "08080": "127.0.0.1:2"},
		"other scheme":     {"8080": "https://127.0.0.1:3000"},
		"no port":          {"8080": "127.0.0.1"},
		"empty host":       {"8080": ":3000"},
		"non-numeric port": {"8080": "127.0.0.1:web"},
	} {
		if _, err := normalizePorts(ports, 80); !errors.Is(err, model.ErrInvalidConfig) {
			t.Errorf("%s: err = %v, want ErrInvalidConfig", name, err)
		}
	}
}
