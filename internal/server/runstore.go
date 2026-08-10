package server

import (
	"maps"
	"slices"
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

// stepIndex finds the plan entry for request that is in one of states, or -1.
//
// Matching on state as well as name is what lets a plan naming the same request
// twice fill in the one actually in flight.
func (r *Run) stepIndex(request string, states ...string) int {
	return slices.IndexFunc(r.Steps, func(st RunStep) bool {
		return st.Request == request && slices.Contains(states, st.Outcome)
	})
}

// RunStore keeps runs in memory only.
//
// Running and not-yet-collected runs live here; a finished one is dropped after
// a TTL, not when someone reads it. Nothing is written to disk, so klyft keeps its
// promise of having no database, and the browser holds the durable history.
type RunStore struct {
	mu   sync.Mutex
	runs map[string]*Run
}

// The two things a run can be. Each is described by its own unit's [meta], a
// request's by the request's and a klyft's by the klyft's, never borrowed.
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
	if i := r.stepIndex(request, web.OutcomePending); i >= 0 {
		r.Steps[i].Outcome = web.OutcomeRunning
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
	if i := r.stepIndex(request, web.OutcomeRunning); i >= 0 {
		r.Steps[i].Title = title
		r.Steps[i].Details = details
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
	if i := r.stepIndex(step.Request, web.OutcomePending, web.OutcomeRunning); i >= 0 {
		r.Steps[i] = step
		return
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
	maps.DeleteFunc(s.runs, func(_ string, r *Run) bool {
		return r.Done() && r.Finished.Before(cutoff)
	})
}

// runTTL is how long a finished run stays fetchable.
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

	// Title and Details come from the unit's own [meta]. A request run has no
	// title until its meta renders, and the panel falls back to the request id;
	// a klyft run starts with the klyft's own name.
	Title   string
	Details []run.Detail

	// Named records that a klyft's meta.title rendered and replaced the name it
	// started with. Kept rather than compared back against that name, which a
	// config is free to declare a meta title equal to.
	Named bool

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

// Rename labels a run once its config's own title has been rendered.
//
// Not Describe with a nil: that would replace the details, and a klyft renders
// its label and its facts at two different moments.
func (s *RunStore) Rename(id, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if r, ok := s.runs[id]; ok {
		r.Title = title
		r.Named = true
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
	r.Steps = slices.DeleteFunc(r.Steps, func(st RunStep) bool {
		return st.Outcome == web.OutcomePending
	})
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

// FinishKlyft records how a klyft's submit ended, with whatever its own [meta]
// block said about the result.
//
// A klyft describes itself rather than borrowing from the requests it ran: it
// declares the block, so nothing has to be merged or guessed.
func (s *RunStore) FinishKlyft(id string, res *run.Result, details []run.Detail) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if r := s.finishLocked(id, res); r != nil {
		r.Details = details
	}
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
	return copyRun(r), true
}

// List returns every run still held, newest first.
//
// The panel merges this with what the browser posted, so it is how a run
// started in another tab reaches this one.
func (s *RunStore) List() []*Run {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]*Run, 0, len(s.runs))
	for _, r := range s.runs {
		out = append(out, copyRun(r))
	}
	// Ranging a map shuffles, and the panel is redrawn every second.
	slices.SortFunc(out, func(a, b *Run) int { return b.Started.Compare(a.Started) })
	return out
}

// copyRun deep-copies the slices a reader would otherwise share with the
// goroutine still writing them.
func copyRun(r *Run) *Run {
	out := *r
	out.Details = slices.Clone(r.Details)
	out.Steps = slices.Clone(r.Steps)
	for i := range out.Steps {
		out.Steps[i].Details = slices.Clone(out.Steps[i].Details)
	}
	return &out
}
