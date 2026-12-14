// Hand-maintained to match the NodeConfig shape in
// contracts/node-protocol/messages.schema.json. Keep this file in step with that schema.

package gen

// The node's mutable runtime config, held in memory and the body of POST /<id>.
// The node is diskless and forgets it on restart. A `ports` map of onion virtual port ->
// upstream host:port, plus an `inventory` list of host source paths the node reads
// verbatim for GET /<id>/sysinfo. Both are monitor-authoritative: the node is
// diskless and forgets them on restart, so the monitor re-pushes the desired
// config. MGMT_PORT (80) is never a ports key (rejected on write, dropped on
// load).
type NodeConfig struct {
	// Absolute host source paths the node exposes on GET /<id>/sysinfo, read verbatim
	// and in order. Empty/absent by default: a fresh node reports no inventory until
	// the operator configures sources.
	Inventory []string `json:"inventory,omitempty"`

	// Onion virtual port (string key) -> upstream "host:port". Empty by default.
	Ports map[string]string `json:"ports"`
}
