package gateway

import (
	"testing"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

func TestSameConfig(t *testing.T) {
	p := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []struct {
		name string
		a, b model.NodeConfig
		same bool
	}{
		{"identical", model.NodeConfig{Ports: p("80", "h:1")}, model.NodeConfig{Ports: p("80", "h:1")}, true},
		{"same keys different target", model.NodeConfig{Ports: p("80", "h:1")}, model.NodeConfig{Ports: p("80", "h:2")}, false},
		{"different keys same count", model.NodeConfig{Ports: p("80", "h:1")}, model.NodeConfig{Ports: p("81", "h:1")}, false},
		{"extra port", model.NodeConfig{Ports: p("80", "h:1")}, model.NodeConfig{Ports: p("80", "h:1", "81", "h:2")}, false},
		{"nil vs empty ports", model.NodeConfig{}, model.NodeConfig{Ports: map[string]string{}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sameConfig(c.a, c.b); got != c.same {
				t.Errorf("sameConfig = %v, want %v", got, c.same)
			}
			if got := sameConfig(c.b, c.a); got != c.same {
				t.Errorf("sameConfig reversed = %v, want %v", got, c.same)
			}
		})
	}
}
