package server

import (
	"time"

	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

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
