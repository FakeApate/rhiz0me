// Package probe polls each mirrored node over Tor, reconciles desired config, and acts
// on nodes for the gateway (config read/push, sysinfo). transport.go is the only part
// of the monitor that knows Tor exists.
package probe

import "github.com/fakeapate/rhiz0me/services/monitor/internal/model"

// Boundary types and errors the gateway maps to RPC codes.
type (
	ApplyResult  = model.ApplyResult
	NodeRejected = model.NodeRejected
)

var (
	ErrNodeUnreachable = model.ErrNodeUnreachable
	ErrInvalidConfig   = model.ErrInvalidConfig
)
