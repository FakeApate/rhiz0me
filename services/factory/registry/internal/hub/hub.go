// Package hub is the factory's live-roster fan-out: the mint and revoke paths publish
// deltas, WatchNodes handlers subscribe and drain them. A dropped delta is healed by
// the next ListNodes reconcile a lagging monitor performs.
package hub

import (
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	"github.com/fakeapate/rhiz0me/services/internal/fanout"
)

// Hub fans node deltas out to WatchNodes subscribers.
type Hub = fanout.Hub[model.NodeDelta]

// NewNodeHub returns an empty Hub.
func NewNodeHub() *Hub { return fanout.New[model.NodeDelta](64) }
