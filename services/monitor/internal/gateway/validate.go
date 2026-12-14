package gateway

import "github.com/fakeapate/rhiz0me/services/monitor/internal/model"

// sameConfig reports whether two node configs are equivalent: the same port map and
// the same inventory list (order included; nil and empty are equal). The node DTO uses
// it to decide whether a node has converged on the operator's intent (otherwise the
// node is shown as having a pending config). The structural *validation* on a config
// push lives in the probe package, with the controller that applies it (see
// probe.ApplyDesired).
func sameConfig(a, b model.NodeConfig) bool {
	if len(a.Ports) != len(b.Ports) {
		return false
	}
	for k, v := range a.Ports {
		if b.Ports[k] != v {
			return false
		}
	}
	if len(a.Inventory) != len(b.Inventory) {
		return false
	}
	for i := range a.Inventory {
		if a.Inventory[i] != b.Inventory[i] {
			return false
		}
	}
	return true
}
