package server

import (
	"slices"
	"testing"

	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

func outcomes(r *Run) []string {
	out := make([]string, 0, len(r.Steps))
	for _, st := range r.Steps {
		out = append(out, st.Request+":"+st.Outcome)
	}
	return out
}

func TestRunStorePlanStaysInOrder(t *testing.T) {
	s := NewRunStore()
	r := s.Start("id", "create-vm", []string{"clone-vm", "start-guest"})

	want := []string{"clone-vm:pending", "start-guest:pending"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after Start: got %v, want %v", outcomes(r), want)
	}

	s.StepStarted("id", "clone-vm")
	want = []string{"clone-vm:running", "start-guest:pending"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after StepStarted: got %v, want %v", outcomes(r), want)
	}

	s.StepFinished("id", RunStep{Request: "clone-vm", Outcome: string(run.OutcomeOK)})
	want = []string{"clone-vm:ok", "start-guest:pending"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after StepFinished: got %v, want %v", outcomes(r), want)
	}

	s.StepStarted("id", "start-guest")
	s.StepFinished("id", RunStep{Request: "start-guest", Outcome: string(run.OutcomeOK)})
	want = []string{"clone-vm:ok", "start-guest:ok"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after second step: got %v, want %v", outcomes(r), want)
	}
}

func TestRunStoreDropPending(t *testing.T) {
	s := NewRunStore()
	r := s.Start("id", "create-vm", []string{"clone-vm", "start-guest"})

	s.StepStarted("id", "clone-vm")
	s.StepFinished("id", RunStep{Request: "clone-vm", Outcome: string(run.OutcomeFailed)})
	s.DropPending("id")

	want := []string{"clone-vm:failed"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("got %v, want %v", outcomes(r), want)
	}
}

// The same request can appear twice in one submit. Each occurrence has to be
// filled separately, not have the first one overwritten twice.
func TestRunStoreRepeatedRequest(t *testing.T) {
	s := NewRunStore()
	r := s.Start("id", "retry", []string{"ping", "ping"})

	s.StepStarted("id", "ping")
	s.StepFinished("id", RunStep{Request: "ping", Outcome: string(run.OutcomeFailed)})
	s.StepStarted("id", "ping")
	s.StepFinished("id", RunStep{Request: "ping", Outcome: string(run.OutcomeOK)})

	want := []string{"ping:failed", "ping:ok"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("got %v, want %v", outcomes(r), want)
	}
}

func TestRunStoreSingleRequestHasNoSteps(t *testing.T) {
	s := NewRunStore()
	r := s.Start("id", "start-guest", nil)

	if len(r.Steps) != 0 {
		t.Fatalf("got %v, want no steps", outcomes(r))
	}
	if r.Outcome != web.OutcomeRunning {
		t.Fatalf("outcome = %q, want %q", r.Outcome, web.OutcomeRunning)
	}
	if r.Done() {
		t.Fatal("a just-started run reports itself done")
	}
}
