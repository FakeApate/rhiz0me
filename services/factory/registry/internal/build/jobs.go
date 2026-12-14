package build

import (
	"bytes"
	"context"
	"log"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/hub"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/store"
)

// A node build is a full Rust release compile that takes minutes, so minting is
// asynchronous: POST /nodes enqueues a Job and returns at once, and callers watch
// progress over the job's event stream. Jobs are in-memory only: a build is
// long-lived, so on restart any in-flight job is gone and the operator re-mints.

// Jobs is the build-manager interface: enqueue mints, query jobs, attach a hub.
type Jobs interface {
	Enqueue(debug bool, arch, platform string) *Job
	Get(jobID string) (*Job, bool)
	List() []model.JobView
	WithNodeHub(h *hub.Hub) Jobs
}

// Job tracks one mint: its lifecycle, the accumulated build log (for replay to
// late subscribers), and the live subscribers fanned out to. All access is under
// mu, which also serializes Subscribe against appendLine/setState so an event can
// never slip between snapshot and registration.
type Job struct {
	JobID  string
	NodeID string
	// Debug selects the observable "debug" build profile for this mint instead of
	// the hardened "prod" release.
	Debug bool
	// Arch selects the target architecture for this mint (empty -> the default).
	Arch string
	// Platform selects the target OS for this mint (empty -> the linux default).
	Platform string

	mu         sync.Mutex
	state      model.JobState
	errMsg     string
	logLines   []string
	subs       map[chan model.JobEvent]struct{}
	done       bool
	createdAt  time.Time
	startedAt  time.Time
	finishedAt time.Time
}

func newJob(jobID, nodeID string, debug bool, arch, platform string) *Job {
	return &Job{
		JobID:     jobID,
		NodeID:    nodeID,
		Debug:     debug,
		Arch:      arch,
		Platform:  platform,
		state:     model.JobQueued,
		subs:      map[chan model.JobEvent]struct{}{},
		createdAt: time.Now(),
	}
}

// Snapshot returns the job's current state without its log.
func (j *Job) Snapshot() model.JobSnapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	return model.JobSnapshot{JobID: j.JobID, NodeID: j.NodeID, State: j.state, Error: j.errMsg}
}

// Subscribe returns the events needed to catch up (current state, then every log
// line so far) and, if the job is still live, a channel of subsequent events plus
// a cancel func. For a finished job the channel is nil: replay is all there is.
func (j *Job) Subscribe() (replay []model.JobEvent, live <-chan model.JobEvent, cancel func()) {
	j.mu.Lock()
	defer j.mu.Unlock()

	replay = append(replay, model.JobEvent{Type: "state", State: j.state, Error: j.errMsg})
	for _, line := range j.logLines {
		replay = append(replay, model.JobEvent{Type: "log", Line: line})
	}
	if j.done {
		return replay, nil, func() {}
	}

	ch := make(chan model.JobEvent, 256)
	j.subs[ch] = struct{}{}
	cancel = func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		if _, ok := j.subs[ch]; ok {
			delete(j.subs, ch)
			close(ch)
		}
	}
	return replay, ch, cancel
}

// appendLine records one line of build output and fans it out.
func (j *Job) appendLine(line string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.logLines = append(j.logLines, line)
	j.publish(model.JobEvent{Type: "log", Line: line})
}

// setState records a lifecycle transition and fans it out. A terminal state
// closes every subscriber channel (signalling end-of-stream) and marks the job
// done so later Subscribers get replay-only.
func (j *Job) setState(s model.JobState, errMsg string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state = s
	j.errMsg = errMsg
	switch s {
	case model.JobRunning:
		j.startedAt = time.Now()
	case model.JobSucceeded, model.JobFailed:
		j.finishedAt = time.Now()
	}
	j.publish(model.JobEvent{Type: "state", State: s, Error: errMsg})
	if s == model.JobSucceeded || s == model.JobFailed {
		j.done = true
		for ch := range j.subs {
			close(ch)
		}
		j.subs = map[chan model.JobEvent]struct{}{}
	}
}

// publish fans an event to every live subscriber. A slow subscriber is dropped
// (its buffer is full) rather than stalling the build worker.
func (j *Job) publish(ev model.JobEvent) {
	for ch := range j.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// view returns a locked snapshot of the job for listing.
func (j *Job) view() model.JobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return model.JobView{
		JobID:      j.JobID,
		NodeID:     j.NodeID,
		State:      j.state,
		Error:      j.errMsg,
		CreatedAt:  j.createdAt,
		StartedAt:  j.startedAt,
		FinishedAt: j.finishedAt,
	}
}

// jobManager owns the job registry and the single build worker. One worker is
// the serialization point for builds: the node crate shares one cargo target dir,
// so concurrent builds would race on key material and artifacts.
type jobManager struct {
	gen      Generator
	st       store.Store
	dataRoot string
	authDir  string // shared vault the credential is deposited in; empty: no vault

	queue chan *Job
	mu    sync.Mutex
	jobs  map[string]*Job
	hub   *hub.Hub // nil disables roster-event publishing (guarded by mu)
}

// NewJobManager wires the manager and starts its worker goroutine. authDir is the vault
// each recorded node's credential is deposited in (empty: no vault).
func NewJobManager(gen Generator, st store.Store, dataRoot, authDir string) Jobs {
	m := &jobManager{
		gen:      gen,
		st:       st,
		dataRoot: dataRoot,
		authDir:  authDir,
		queue:    make(chan *Job, 64),
		jobs:     map[string]*Job{},
	}
	go m.worker()
	return m
}

// Enqueue mints the job id and the node UUID up front (so the caller learns the
// node id immediately), registers the job, and queues it for the worker. debug
// selects the observable build profile for this mint; arch selects the target
// architecture (empty -> the default).
func (m *jobManager) Enqueue(debug bool, arch, platform string) *Job {
	job := newJob(uuid.NewString(), uuid.NewString(), debug, arch, platform)
	m.mu.Lock()
	m.jobs[job.JobID] = job
	m.mu.Unlock()
	m.queue <- job
	return job
}

// WithNodeHub attaches the hub a committed mint publishes a NodeAdded delta to, and
// returns the manager (builder style). Set it before any Enqueue so the worker reads a
// stable value; a nil hub leaves minting silent. The field is guarded by mu because the
// worker goroutine, already running, reads it.
func (m *jobManager) WithNodeHub(h *hub.Hub) Jobs {
	m.mu.Lock()
	m.hub = h
	m.mu.Unlock()
	return m
}

// nodeHub returns the configured hub (nil when unset) under the lock the worker shares
// with WithNodeHub.
func (m *jobManager) nodeHub() *hub.Hub {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hub
}

// Get returns a job by id.
func (m *jobManager) Get(jobID string) (*Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	return job, ok
}

// List returns a snapshot of every job the manager holds, newest-first by creation
// time. Jobs are in-memory, so this is the build history since the factory last started.
func (m *jobManager) List() []model.JobView {
	m.mu.Lock()
	jobs := make([]*Job, 0, len(m.jobs))
	for _, job := range m.jobs {
		jobs = append(jobs, job)
	}
	m.mu.Unlock()
	// Snapshot each job's state outside m.mu (view takes the job's own lock), then sort.
	views := make([]model.JobView, 0, len(jobs))
	for _, job := range jobs {
		views = append(views, job.view())
	}
	sort.Slice(views, func(i, k int) bool { return views[i].CreatedAt.After(views[k].CreatedAt) })
	return views
}

func (m *jobManager) worker() {
	for job := range m.queue {
		m.run(job)
	}
}

// run executes one build. It uses a background context, not a request context:
// the POST that enqueued the job has long since returned, so the build must not
// be tied to its lifetime.
func (m *jobManager) run(job *Job) {
	job.setState(model.JobRunning, "")

	lw := &lineWriter{emit: job.appendLine}
	node, err := m.gen.Generate(context.Background(), m.dataRoot, job.NodeID, job.Debug, job.Arch, job.Platform, lw)
	lw.flush()
	if err != nil {
		log.Printf("job %s: build failed: %v", job.JobID, err)
		job.setState(model.JobFailed, err.Error())
		return
	}
	nodeDir := model.NodeDir(m.dataRoot, node.ID)
	if err := m.st.Create(context.Background(), node); err != nil {
		// Nothing reached the vault yet (Deposit runs only after the commit), so the
		// unrecorded folder is all there is to clean up.
		os.RemoveAll(nodeDir)
		log.Printf("job %s: store node: %v", job.JobID, err)
		job.setState(model.JobFailed, "could not store node: "+err.Error())
		return
	}
	// Push the new node to live WatchNodes subscribers (the monitor). Only after the
	// commit succeeds, so a subscriber re-reading the id by record finds it.
	if h := m.nodeHub(); h != nil {
		h.Publish(model.NodeDelta{Kind: model.NodeAdded, ID: node.ID})
	}
	if _, err := builder.Deposit(m.authDir, nodeDir, node.ID); err != nil {
		log.Printf("job %s: deposit credential: %v", job.JobID, err)
		job.setState(model.JobFailed, "node recorded, but its credential was not deposited in the vault: "+err.Error())
		return
	}
	job.setState(model.JobSucceeded, "")
}

// lineWriter adapts the generator's byte-stream output into whole lines, calling
// emit once per newline-terminated line. flush emits any trailing partial line.
// The generator's stdout and stderr are copied by separate goroutines into the
// same writer, so Write is guarded by a mutex.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.emit(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emit(string(w.buf))
		w.buf = nil
	}
}
