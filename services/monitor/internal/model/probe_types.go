package model

// Probe boundary types: the DTOs and sentinel errors produced by the probe
// package and consumed by gateway and cmd.

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNodeUnreachable is returned when the node cannot be reached over Tor.
var ErrNodeUnreachable = errors.New("node unreachable")

// ErrInvalidConfig classifies a structurally-invalid desired config (bad port or
// target). Callers map it to a 400; it is distinct from a node rejection (*NodeRejected),
// which is the node declining an otherwise well-formed config.
var ErrInvalidConfig = errors.New("invalid config")

// NodeRejected is returned when the node itself declines the action (e.g. an
// invalid target). It carries the node's status and message for pass-through.
type NodeRejected struct {
	Status int
	Body   string
}

// NewNodeRejected returns a rejection with the node's untrusted body cleaned and shortened.
func NewNodeRejected(status int, body []byte) *NodeRejected {
	return &NodeRejected{Status: status, Body: strings.TrimSpace(cleanText(string(body)))}
}

func (e *NodeRejected) Error() string {
	return fmt.Sprintf("node rejected (%d): %s", e.Status, e.Body)
}

// ApplyResult is the outcome of setting a node's desired ports. Config is what the
// node persisted, or the saved intent when Pending. Pending is true when the intent
// was stored but not yet applied because the node was offline; the prober applies
// it on the next successful probe.
type ApplyResult struct {
	Config  NodeConfig
	Pending bool
}
