package registry

// Package registry is the monitor's facade over the Factory registry seam. It
// publishes the Client and Syncer interfaces and their constructors; the
// implementation lives in the child regclient package and is never imported by
// consumers of this package.

import (
	"context"
	"net/http"
	"time"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/hub"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/registry/internal/regclient"
	"github.com/fakeapate/rhiz0me/services/monitor/internal/store"
)

// ErrFactoryUnreachable wraps a transport-level failure talking to the registry.
// Aliased from the implementation so callers need only import registry.
var ErrFactoryUnreachable = regclient.ErrFactoryUnreachable

// RosterPage is the registry's list envelope (cursor + node batch). Alias to model.
type RosterPage = model.RosterPage

// NodeEvent is one pushed roster change. Alias to model.
type NodeEvent = model.NodeEvent

// Client is the monitor's one door to the registry over the seam. The roster
// syncer uses List and WatchNodes; the build mirror uses ListJobs.
type Client interface {
	// List fetches the incremental provisioning-record page after since.
	List(ctx context.Context, since int64) (model.RosterPage, error)
	// WatchNodes streams live roster changes until ctx ends or the stream drops.
	WatchNodes(ctx context.Context) (<-chan model.NodeEvent, func() error, error)
	// ListJobs returns the Factory's in-memory build-job summaries, newest first.
	ListJobs(ctx context.Context) ([]model.BuildSummary, error)
}

// Syncer periodically reconciles the local roster mirror with the registry seam
// and consumes the live WatchNodes push stream.
type Syncer interface {
	Run(ctx context.Context)
	Watch(ctx context.Context)
}

// NewClient builds a Client for the registry at base that dials through hc.
func NewClient(base string, hc *http.Client) Client {
	return regclient.NewClient(base, hc)
}

// NewSyncer builds a Syncer over the given registry client. rec may be nil (no
// event emitted) and roster may be nil (roster changes mirrored to the store but
// not streamed). client satisfies regclient's syncClient interface (List +
// WatchNodes), which registry.Client is a strict superset of.
func NewSyncer(st store.Store, client Client, rec *hub.Recorder, roster *hub.RosterHub, interval time.Duration, logf func(string, ...any)) Syncer {
	return regclient.NewSyncer(st, client, rec, roster, interval, logf)
}
