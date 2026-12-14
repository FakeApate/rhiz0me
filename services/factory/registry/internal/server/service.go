package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/build"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/hub"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	istore "github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

// FactoryServer implements factory.v1.FactoryService. It reuses nodeHandler's record
// composition and integrity checks and the Jobs manager for builds; it speaks Connect.
type FactoryServer struct {
	h    *nodeHandler
	jobs build.Jobs
	hub  *hub.Hub // nil disables WatchNodes (it reports Unimplemented)
}

// NewFactoryServer wires the service to the trust store, the job manager, the vault
// dir (a revocation marker is added on delete), and the data root node folders resolve against.
func NewFactoryServer(store istore.Store, jobs build.Jobs, authDir, dataRoot string) *FactoryServer {
	return &FactoryServer{h: newNodeHandler(store, jobs, authDir, dataRoot), jobs: jobs}
}

// WithNodeHub attaches the roster-event hub the WatchNodes stream fans to and the
// revoke path publishes to, and returns the server (builder style, mirroring the
// monitor's WithRoster). A nil hub leaves WatchNodes reporting Unimplemented.
func (s *FactoryServer) WithNodeHub(h *hub.Hub) *FactoryServer {
	s.hub = h
	return s
}

func (s *FactoryServer) ListNodes(ctx context.Context, req *connect.Request[factoryv1.ListNodesRequest]) (*connect.Response[factoryv1.ListNodesResponse], error) {
	since := req.Msg.GetSince()
	if since < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("since must be >= 0"))
	}
	rows, err := s.h.store.ListSince(ctx, since)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := &factoryv1.ListNodesResponse{ContractVersion: contractVersion, Cursor: since}
	for _, ns := range rows {
		// Advance the cursor for every row examined, BEFORE the verification skip:
		// otherwise a tampered node holding the highest seq would stall incremental
		// sync, refetched from the DB every round without progress.
		if ns.Seq > out.Cursor {
			out.Cursor = ns.Seq
		}
		rec, err := s.h.record(ns.Node)
		if err != nil {
			continue // skip a node whose manifest fails verification (cursor already advanced)
		}
		out.Nodes = append(out.Nodes, rec)
	}
	return connect.NewResponse(out), nil
}

func (s *FactoryServer) GetNode(ctx context.Context, req *connect.Request[factoryv1.GetNodeRequest]) (*connect.Response[factoryv1.GetNodeResponse], error) {
	node, err := s.h.store.Get(ctx, req.Msg.GetId())
	if errors.Is(err, istore.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("node not found"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	rec, err := s.h.record(node)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&factoryv1.GetNodeResponse{Node: rec}), nil
}

func (s *FactoryServer) MintNode(ctx context.Context, req *connect.Request[factoryv1.MintNodeRequest]) (*connect.Response[factoryv1.MintNodeResponse], error) {
	debug := req.Msg.GetProfile() == factoryv1.Profile_PROFILE_DEBUG
	arch, ok := builder.NormalizeArch(archToString(req.Msg.GetArch()))
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported arch"))
	}
	platform, ok := builder.NormalizePlatform(platformToString(req.Msg.GetPlatform()))
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported platform"))
	}
	// Reject an unsupported (platform, arch) pair up front, so a bad request fails fast
	// rather than enqueuing a job that dies inside Build. Mirrors the offline CLI's
	// resolveBuildParams.
	if _, ok := builder.ResolveTarget(platform, arch); !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported platform/arch pair"))
	}
	job := s.jobs.Enqueue(debug, arch, platform)
	return connect.NewResponse(&factoryv1.MintNodeResponse{JobId: job.JobID, NodeId: job.NodeID}), nil
}

func (s *FactoryServer) DeleteNode(ctx context.Context, req *connect.Request[factoryv1.DeleteNodeRequest]) (*connect.Response[factoryv1.DeleteNodeResponse], error) {
	id := req.Msg.GetId()
	if err := s.h.store.Revoke(ctx, id); err != nil {
		if errors.Is(err, istore.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("node not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	// Push the lifecycle change to live WatchNodes subscribers. Soft-revoke keeps the
	// record, so this is an UPDATE (the record's lifecycle is now revoked), not a remove.
	// The row is already revoked, so publish even if the vault marker below fails.
	if s.hub != nil {
		s.hub.Publish(model.NodeDelta{Kind: model.NodeUpdated, ID: id})
	}
	if err := builder.MarkRevoked(s.h.authDir, id); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("node revoked, but its vault revocation marker was not written: %w", err))
	}
	return connect.NewResponse(&factoryv1.DeleteNodeResponse{}), nil
}

// WatchNodes is the live roster event stream (mint -> ADDED, revoke -> UPDATED), the
// factory side of the push channel. It carries deltas only: a connecting monitor already
// has its baseline from ListNodes, and that periodic reconcile remains the lazy backstop
// that heals any delta dropped here under load. A nil hub reports Unimplemented, so an
// old monitor (or one talking to a hub-less server) falls back to pure ListNodes sync.
func (s *FactoryServer) WatchNodes(ctx context.Context, _ *connect.Request[factoryv1.WatchNodesRequest], stream *connect.ServerStream[factoryv1.NodeEvent]) error {
	if s.hub == nil {
		return connect.NewError(connect.CodeUnimplemented, errors.New("node event stream not configured"))
	}
	ch := s.hub.Subscribe()
	defer s.hub.Unsubscribe(ch)
	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-ch:
			if !ok {
				return nil
			}
			ev, err := s.nodeEvent(ctx, d)
			if err != nil {
				// The node vanished, or its manifest no longer verifies, between the
				// delta and the read; skip it. The monitor's ListNodes reconcile heals
				// membership (and ListNodes skips unverifiable nodes the same way).
				continue
			}
			if err := stream.Send(ev); err != nil {
				return err
			}
		}
	}
}

// nodeEvent composes the wire event for a delta. ADDED/UPDATED re-read the node from the
// store and verify its manifest (via record) so the frame carries current, trusted state;
// REMOVED carries only the id (rhiz0me soft-revokes today, so it is not emitted yet).
func (s *FactoryServer) nodeEvent(ctx context.Context, d model.NodeDelta) (*factoryv1.NodeEvent, error) {
	ev := &factoryv1.NodeEvent{Kind: nodeKindToProto(d.Kind)}
	if d.Kind == model.NodeRemoved {
		ev.Record = &factoryv1.ProvisioningRecord{Id: d.ID}
		return ev, nil
	}
	node, err := s.h.store.Get(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	rec, err := s.h.record(node)
	if err != nil {
		return nil, err
	}
	ev.Record = rec
	return ev, nil
}

// nodeKindToProto maps the internal delta kind to the factory.v1 NodeEvent kind.
func nodeKindToProto(k model.NodeChangeKind) factoryv1.NodeEvent_Kind {
	switch k {
	case model.NodeAdded:
		return factoryv1.NodeEvent_KIND_ADDED
	case model.NodeUpdated:
		return factoryv1.NodeEvent_KIND_UPDATED
	case model.NodeRemoved:
		return factoryv1.NodeEvent_KIND_REMOVED
	default:
		return factoryv1.NodeEvent_KIND_UNSPECIFIED
	}
}

func (s *FactoryServer) WatchJob(ctx context.Context, req *connect.Request[factoryv1.WatchJobRequest], stream *connect.ServerStream[factoryv1.JobEvent]) error {
	job, ok := s.jobs.Get(req.Msg.GetJobId())
	if !ok {
		return connect.NewError(connect.CodeNotFound, errors.New("job not found"))
	}
	replay, live, cancel := job.Subscribe()
	defer cancel()
	for _, ev := range replay {
		if err := stream.Send(jobEventToProto(ev)); err != nil {
			return err
		}
	}
	if live == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, open := <-live:
			if !open {
				return nil
			}
			if err := stream.Send(jobEventToProto(ev)); err != nil {
				return err
			}
		}
	}
}

func (s *FactoryServer) ListJobs(ctx context.Context, req *connect.Request[factoryv1.ListJobsRequest]) (*connect.Response[factoryv1.ListJobsResponse], error) {
	out := &factoryv1.ListJobsResponse{}
	for _, v := range s.jobs.List() {
		out.Jobs = append(out.Jobs, &factoryv1.Job{
			JobId:      v.JobID,
			NodeId:     v.NodeID,
			State:      string(v.State),
			Error:      v.Error,
			StartedAt:  rfc3339OrEmpty(v.StartedAt),
			FinishedAt: rfc3339OrEmpty(v.FinishedAt),
		})
	}
	return connect.NewResponse(out), nil
}

// rfc3339OrEmpty formats a time as RFC3339, or "" for the zero time (a queued job has no
// start; a running job has no finish).
func rfc3339OrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func jobEventToProto(ev model.JobEvent) *factoryv1.JobEvent {
	t := factoryv1.JobEventType_JOB_EVENT_TYPE_LOG
	if ev.Type == "state" {
		t = factoryv1.JobEventType_JOB_EVENT_TYPE_STATE
	}
	return &factoryv1.JobEvent{Type: t, State: string(ev.State), Error: ev.Error, Line: ev.Line}
}

// artifactChunkSize bounds each streamed frame.
const artifactChunkSize = 64 * 1024

func (s *FactoryServer) DownloadArtifact(ctx context.Context, req *connect.Request[factoryv1.DownloadArtifactRequest], stream *connect.ServerStream[factoryv1.ArtifactChunk]) error {
	node, err := s.h.store.Get(ctx, req.Msg.GetId())
	if errors.Is(err, istore.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, errors.New("node not found"))
	}
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if node.Lifecycle == model.LifecycleRevoked {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("node revoked"))
	}
	var path string
	switch req.Msg.GetKind() {
	case factoryv1.ArtifactKind_ARTIFACT_KIND_BINARY:
		p, err := s.h.verifyBinary(node)
		if err != nil {
			return connect.NewError(connect.CodeFailedPrecondition, err)
		}
		path = p
	case factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST:
		if _, err := s.h.verifyManifest(node); err != nil {
			return connect.NewError(connect.CodeFailedPrecondition, err)
		}
		path = filepath.Join(model.NodeDir(s.h.dataRoot, node.ID), builder.ManifestFileName)
	default:
		return connect.NewError(connect.CodeInvalidArgument, errors.New("unknown artifact kind"))
	}
	f, err := os.Open(path)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	defer f.Close()
	buf := make([]byte, artifactChunkSize)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if serr := stream.Send(&factoryv1.ArtifactChunk{Data: buf[:n]}); serr != nil {
				return serr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return connect.NewError(connect.CodeInternal, err)
		}
	}
}

// archToString maps the request enum back to the builder's arch token ("" = default).
func archToString(a factoryv1.Arch) string {
	switch a {
	case factoryv1.Arch_ARCH_ARMV6L:
		return "armv6l"
	case factoryv1.Arch_ARCH_X86_64:
		return "x86_64"
	default:
		return ""
	}
}

// platformToString maps the request enum back to the builder's platform token
// ("" = default linux).
func platformToString(p factoryv1.Platform) string {
	switch p {
	case factoryv1.Platform_PLATFORM_LINUX:
		return "linux"
	default:
		return ""
	}
}
