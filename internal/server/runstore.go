package server

import (
	"sync"
	"time"

	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// RunStep is one request within a run.
type RunStep struct {
	Request string
	Outcome string
	Message string
	Polls   int
	Elapsed time.Duration

	Title   string
	Details []run.Detail
}

// Done reports whether the run has finished.
func (r *Run) Done() bool { return !r.Finished.IsZero() }

// RunStore keeps runs in memory only.
//
// Running and not-yet-collected runs live here; a finished one is dropped after
// a TTL, not when someone reads it. Nothing is written to disk, so klyft keeps its
// promise of having no database, and the browser holds the durable history.
type RunStore struct {
	mu   sync.Mutex
	runs map[string]*Run
}

// The two things a run can be. A request describes itself through its own meta
// block; a klyft is a container for several and describes nothing.
const (
	KindRequest = "request"
	KindKlyft   = "klyft"
)

func (s *RunStore) start(r *Run) *Run {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sweepLocked()

	r.Started = time.Now()
	r.Outcome = web.OutcomeRunning
	s.runs[r.ID] = r
	return r
}

// StepStarted marks the first pending step for request as running.
func (s *RunStore) StepStarted(id, request string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	for i := range r.Steps {
		if r.Steps[i].Request == request && r.Steps[i].Outcome == web.OutcomePending {
			r.Steps[i].Outcome = web.OutcomeRunning
			return
		}
	}
}

// DescribeStep records what the running step is, while it is still running.
//
// Matched by request id against the step already marked running, so a plan that
// names the same request twice describes the one actually in flight.
func (s *RunStore) DescribeStep(id, request, title string, details []run.Detail) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	for i := range r.Steps {
		if r.Steps[i].Request == request && r.Steps[i].Outcome == web.OutcomeRunning {
			r.Steps[i].Title = title
			r.Steps[i].Details = details
			return
		}
	}
}

// StepFinished records how a step ended.
//
// Fills the matching planned entry so rows never reorder under a reader
// watching them; a step with no entry in the plan is appended.
func (s *RunStore) StepFinished(id string, step RunStep) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	for i := range r.Steps {
		if r.Steps[i].Request == step.Request &&
			(r.Steps[i].Outcome == web.OutcomePending || r.Steps[i].Outcome == web.OutcomeRunning) {
			r.Steps[i] = step
			return
		}
	}
	r.Steps = append(r.Steps, step)
}

func (s *RunStore) finishLocked(id string, res *run.Result) *Run {
	r, ok := s.runs[id]
	if !ok {
		return nil
	}
	r.Finished = time.Now()
	r.Outcome = string(res.Outcome)
	r.Message = res.Message
	r.Status = res.Status
	r.Polls = res.Polls
	return r
}

// sweepLocked drops finished runs after their TTL.
//
// Deliberately not dropped on first collection. Two things watch a submit, the
// running screen and the run panel, and forgetting it as soon as one of them
// reads it would make the other show a run that had vanished. The TTL bounds
// the map on its own. Running entries are never swept: their own timeout bounds
// them.
func (s *RunStore) sweepLocked() {
	cutoff := time.Now().Add(-runTTL)
	for id, r := range s.runs {
		if r.Done() && r.Finished.Before(cutoff) {
			delete(s.runs, id)
		}
	}
}

// The in-memory record of what has run. klyft keeps no database, so this is
// what the run panel reads and it expires on its own.

// runTTL is how long a finished run stays fetchable after nobody collects it.
const runTTL = 15 * time.Minute

// Run is one execution, identified by an unguessable id.
//
// The id is the capability: whoever holds it may fetch the result. At 128 bits
// there is nothing to guess, so klyft needs no notion of who a visitor is and
// cannot leak one visitor's runs to another.
type Run struct {
	ID string
	// Request is the request id, or the klyft id when Kind is KindKlyft.
	Request string
	// Kind says which of the two things this run is. Recorded rather than
	// inferred from the plan: an empty plan is a valid klyft, and a run has no
	// plan yet in the moment between starting and the first poll.
	Kind     string
	Started  time.Time
	Finished time.Time
	Outcome  string
	Message  string
	Status   int
	Polls    int

	// Title and Details come from the request's meta block. Title is empty when
	// the config said nothing, and the panel falls back to the request id.
	Title   string
	Details []run.Detail

	// Steps is the whole plan, each entry filled in as its request runs.
	//
	// A submit is several requests, and one outcome for the lot tells someone
	// nothing about where it has got to. Recording each is what lets the screen
	// say the clone finished and the start is still waiting.
	Steps []RunStep
}

// NewRunStore builds an empty store.
func NewRunStore() *RunStore {
	return &RunStore{runs: make(map[string]*Run)}
}

// Start records one request beginning.
func (s *RunStore) Start(id, request string) *Run {
	return s.start(&Run{ID: id, Request: request, Kind: KindRequest})
}

// StartKlyft records a submit beginning.
//
// plan names the requests it intends to make, in order, so the whole shape is
// visible from the first moment. Showing only what has finished makes a
// three-request flow look like a one-request flow that keeps growing.
func (s *RunStore) StartKlyft(id, klyft, title string, plan []string) *Run {
	r := &Run{ID: id, Request: klyft, Kind: KindKlyft, Title: title}
	for _, name := range plan {
		r.Steps = append(r.Steps, RunStep{Request: name, Outcome: web.OutcomePending})
	}
	return s.start(r)
}

// Describe records what a run is, while it is still running.
func (s *RunStore) Describe(id, title string, details []run.Detail) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if r, ok := s.runs[id]; ok {
		r.Title = title
		r.Details = details
	}
}

// DropPending removes steps that will never run, after the chain stopped early.
//
// Leaving them showing "pending" for ever would say the flow is still coming
// back to them, which it is not.
func (s *RunStore) DropPending(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	kept := r.Steps[:0]
	for _, st := range r.Steps {
		if st.Outcome != web.OutcomePending {
			kept = append(kept, st)
		}
	}
	r.Steps = kept
}

// Finish records how a single request's run ended, including what its meta
// block said about it.
func (s *RunStore) Finish(id string, res *run.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if r := s.finishLocked(id, res); r != nil {
		r.Title = res.Title
		r.Details = res.Details
	}
}

// FinishKlyft records how a klyft's submit ended. No description: a meta block
// belongs to the request that declared it, and a klyft ran several.
func (s *RunStore) FinishKlyft(id string, res *run.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.finishLocked(id, res)
}

// Get returns a run by id.
// A copy: the running goroutine keeps writing through the methods above, and
// DropPending compacts Steps in place under any reader still ranging it.
func (s *RunStore) Get(id string) (*Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return nil, false
	}

	out := *r
	out.Details = append([]run.Detail(nil), r.Details...)
	out.Steps = make([]RunStep, len(r.Steps))
	for i, st := range r.Steps {
		out.Steps[i] = st
		out.Steps[i].Details = append([]run.Detail(nil), st.Details...)
	}
	return &out, true
}
