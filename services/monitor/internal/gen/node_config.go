// Hand-maintained to match the NodeConfig shape in
// contracts/node-protocol/messages.schema.json. Keep this file in step with that schema.

package gen

// The node's mutable runtime config, held in memory and the body of POST /<id>: a `ports`
// map of onion virtual port -> upstream host:port. The node is diskless and forgets it on
// restart, so the monitor re-pushes the desired config. MGMT_PORT (80) is never a ports key
// (rejected on write, dropped on load).
type NodeConfig struct {
	// Onion virtual port (string key) -> upstream "host:port". Empty by default.
	Ports map[string]string `json:"ports"`
}
