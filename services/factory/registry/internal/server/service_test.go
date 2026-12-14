package server

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/build"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
)

// TestMintNodeReturnsIDs verifies that MintNode enqueues a build and immediately
// returns non-empty job_id and node_id over the Connect seam.
func TestMintNodeReturnsIDs(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	gen := &fakeGen{} // fast, non-blocking, succeeds immediately
	jobs := build.NewJobManager(gen, store, dataRoot, "")

	client := newConnectClient(t, store, jobs, dataRoot)
	ctx := context.Background()
	resp, err := client.MintNode(ctx, connect.NewRequest(&factoryv1.MintNodeRequest{
		Profile: factoryv1.Profile_PROFILE_DEBUG,
	}))
	if err != nil {
		t.Fatalf("MintNode: %v", err)
	}
	if resp.Msg.GetJobId() == "" {
		t.Error("MintNode: job_id must not be empty")
	}
	if resp.Msg.GetNodeId() == "" {
		t.Error("MintNode: node_id must not be empty")
	}
}

// TestWatchJobStreamsThenCloses verifies that WatchJob streams build events over
// the Connect server-streaming seam and closes cleanly when the job reaches a
// terminal state.  A 10 s context timeout causes the test to fail fast instead
// of hanging if the stream never closes.
func TestWatchJobStreamsThenCloses(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	gen := &fakeGen{lines: []string{"building…", "done"}} // immediate success
	jobs := build.NewJobManager(gen, store, dataRoot, "")

	job := jobs.Enqueue(true, "", "")

	client := newConnectClient(t, store, jobs, dataRoot)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	stream, err := client.WatchJob(ctx, connect.NewRequest(&factoryv1.WatchJobRequest{
		JobId: job.JobID,
	}))
	if err != nil {
		t.Fatalf("WatchJob: %v", err)
	}

	var frames []*factoryv1.JobEvent
	for stream.Receive() {
		frames = append(frames, stream.Msg())
	}
	if stream.Err() != nil {
		t.Fatalf("WatchJob stream closed with error: %v", stream.Err())
	}

	// Confirm at least one STATE frame carrying a terminal state was received.
	var sawTerminal bool
	for _, f := range frames {
		if f.GetType() != factoryv1.JobEventType_JOB_EVENT_TYPE_STATE {
			continue
		}
		st := model.JobState(f.GetState())
		if st == model.JobSucceeded || st == model.JobFailed {
			sawTerminal = true
			break
		}
	}
	if !sawTerminal {
		t.Fatalf("WatchJob: no terminal STATE frame received; frames = %v", frames)
	}
}

// TestWatchJobUnknownJobReturnsNotFound verifies that WatchJob for an unknown
// job_id yields CodeNotFound over the Connect seam.
func TestWatchJobUnknownJobReturnsNotFound(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	gen := &fakeGen{}
	jobs := build.NewJobManager(gen, store, dataRoot, "")

	client := newConnectClient(t, store, jobs, dataRoot)
	ctx := context.Background()

	stream, err := client.WatchJob(ctx, connect.NewRequest(&factoryv1.WatchJobRequest{
		JobId: "nope",
	}))
	// With Connect, the error may come back on the first Receive rather than
	// on the initial call; handle both.
	if err != nil {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodeNotFound {
			t.Fatalf("WatchJob unknown: want CodeNotFound, got %v", err)
		}
		return
	}
	// No immediate error: the error must surface when we try to read.
	if stream.Receive() {
		t.Fatal("WatchJob unknown: expected no frames, got one")
	}
	var ce *connect.Error
	if !errors.As(stream.Err(), &ce) || ce.Code() != connect.CodeNotFound {
		t.Fatalf("WatchJob unknown: want CodeNotFound on stream.Err(), got %v", stream.Err())
	}
}

// TestDownloadArtifactReassembles verifies that DownloadArtifact streams the
// on-disk manifest (and binary) byte-for-byte over the Connect server-streaming
// seam.
func TestDownloadArtifactReassembles(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	seedRecordNode(t, store, dataRoot, "node-a", "aaaa.onion")

	client := newConnectClient(t, store, nil, dataRoot)
	ctx := context.Background()

	// --- manifest ---
	mstream, err := client.DownloadArtifact(ctx, connect.NewRequest(&factoryv1.DownloadArtifactRequest{
		Id:   "node-a",
		Kind: factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST,
	}))
	if err != nil {
		t.Fatalf("DownloadArtifact manifest: %v", err)
	}
	var got []byte
	for mstream.Receive() {
		got = append(got, mstream.Msg().GetData()...)
	}
	if mstream.Err() != nil {
		t.Fatalf("DownloadArtifact manifest stream error: %v", mstream.Err())
	}
	if len(got) == 0 {
		t.Fatal("DownloadArtifact manifest: received zero bytes")
	}
	want, err := os.ReadFile(filepath.Join(dataRoot, "node-a", builder.ManifestFileName))
	if err != nil {
		t.Fatalf("read on-disk manifest: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("DownloadArtifact manifest mismatch:\n  got  %q\n  want %q", got, want)
	}

	// --- binary ---
	bstream, err := client.DownloadArtifact(ctx, connect.NewRequest(&factoryv1.DownloadArtifactRequest{
		Id:   "node-a",
		Kind: factoryv1.ArtifactKind_ARTIFACT_KIND_BINARY,
	}))
	if err != nil {
		t.Fatalf("DownloadArtifact binary: %v", err)
	}
	var gotBin []byte
	for bstream.Receive() {
		gotBin = append(gotBin, bstream.Msg().GetData()...)
	}
	if bstream.Err() != nil {
		t.Fatalf("DownloadArtifact binary stream error: %v", bstream.Err())
	}
	wantBin, err := os.ReadFile(filepath.Join(dataRoot, "node-a", builder.NodeFileName))
	if err != nil {
		t.Fatalf("read on-disk binary: %v", err)
	}
	if !bytes.Equal(gotBin, wantBin) {
		t.Fatalf("DownloadArtifact binary mismatch:\n  got  %q\n  want %q", gotBin, wantBin)
	}
}

// TestGetNodeNotFound verifies that GetNode for an unknown id returns CodeNotFound.
func TestGetNodeNotFound(t *testing.T) {
	store := newMemStore(t)
	client := newConnectClient(t, store, nil, t.TempDir())
	ctx := context.Background()

	_, err := client.GetNode(ctx, connect.NewRequest(&factoryv1.GetNodeRequest{Id: "missing"}))
	if err == nil {
		t.Fatal("GetNode unknown: expected error, got nil")
	}
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeNotFound {
		t.Fatalf("GetNode unknown: want CodeNotFound, got %v", err)
	}
}

func TestListJobsMapsToProto(t *testing.T) {
	store := newMemStore(t)
	dataRoot := t.TempDir()
	gen := &fakeGen{lines: []string{"x"}}
	jobs := build.NewJobManager(gen, store, dataRoot, "")
	client := newConnectClient(t, store, jobs, dataRoot)

	job1 := jobs.Enqueue(false, "", "")
	waitTerminal(t, job1)
	job2 := jobs.Enqueue(false, "", "")
	waitTerminal(t, job2)

	resp, err := client.ListJobs(context.Background(), connect.NewRequest(&factoryv1.ListJobsRequest{}))
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	got := resp.Msg.GetJobs()
	if len(got) != 2 {
		t.Fatalf("jobs len = %d, want 2", len(got))
	}
	if got[0].GetJobId() != job2.JobID || got[1].GetJobId() != job1.JobID {
		t.Fatalf("order = [%s, %s], want job2 then job1", got[0].GetJobId(), got[1].GetJobId())
	}
	if got[0].GetState() != "succeeded" {
		t.Fatalf("state = %q, want succeeded", got[0].GetState())
	}
	if _, err := time.Parse(time.RFC3339, got[0].GetStartedAt()); err != nil {
		t.Fatalf("started_at = %q, want RFC3339: %v", got[0].GetStartedAt(), err)
	}
	if _, err := time.Parse(time.RFC3339, got[0].GetFinishedAt()); err != nil {
		t.Fatalf("finished_at = %q, want RFC3339: %v", got[0].GetFinishedAt(), err)
	}
}
