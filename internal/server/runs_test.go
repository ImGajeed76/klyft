package server

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

func testPlan(names ...string) *config.Klyft {
	k := &config.Klyft{ID: "flow"}
	for _, name := range names {
		k.Submit = append(k.Submit, config.UseRef{Use: name})
	}
	return k
}

func outcomes(r *Run) []string {
	out := make([]string, 0, len(r.Steps))
	for _, st := range r.Steps {
		out = append(out, st.Request+":"+st.Outcome)
	}
	return out
}

func TestRunStorePlanStaysInOrder(t *testing.T) {
	s := NewRunStore()
	r := s.StartKlyft("id", testPlan("clone-vm", "start-service"), "")

	want := []string{"clone-vm:pending", "start-service:pending"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after Start: got %v, want %v", outcomes(r), want)
	}

	s.StepStarted("id", "clone-vm")
	want = []string{"clone-vm:running", "start-service:pending"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after StepStarted: got %v, want %v", outcomes(r), want)
	}

	s.StepFinished("id", RunStep{Request: "clone-vm", Outcome: string(run.OutcomeOK)})
	want = []string{"clone-vm:ok", "start-service:pending"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after StepFinished: got %v, want %v", outcomes(r), want)
	}

	s.StepStarted("id", "start-service")
	s.StepFinished("id", RunStep{Request: "start-service", Outcome: string(run.OutcomeOK)})
	want = []string{"clone-vm:ok", "start-service:ok"}
	if !slices.Equal(outcomes(r), want) {
		t.Fatalf("after second step: got %v, want %v", outcomes(r), want)
	}
}

func TestRunStoreDropPending(t *testing.T) {
	s := NewRunStore()
	r := s.StartKlyft("id", testPlan("clone-vm", "start-service"), "")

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
	r := s.StartKlyft("id", testPlan("ping", "ping"), "")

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
	r := s.Start("id", "start-service")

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

// Two things poll a run about once a second while it is still going, and the
// goroutine executing it writes the whole time. Run with -race.
func TestRunStoreGetIsSafeWhileTheRunIsWrittenTo(t *testing.T) {
	s := NewRunStore()
	s.StartKlyft("id", testPlan("clone", "start"), "")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 200 {
			s.Describe("id", "writing", []run.Detail{{Name: "n", Value: "v"}})
			s.StepStarted("id", "clone")
			s.StepFinished("id", RunStep{
				Request: "clone",
				Outcome: string(run.OutcomeOK),
				Details: []run.Detail{{Name: "step", Value: "d"}},
			})
			if i%20 == 0 {
				s.DropPending("id")
			}
		}
	}()

	for range 200 {
		r, ok := s.Get("id")
		if !ok {
			continue
		}
		// Reading every field a poller renders, which is what a copy has to
		// make safe.
		_ = r.Title
		for _, d := range r.Details {
			_ = d.Name
		}
		for _, st := range r.Steps {
			_ = st.Request + st.Outcome
			for _, d := range st.Details {
				_ = d.Value
			}
		}
	}
	<-done
}

// The trigger is a header htmx parses as JSON, and the request name in it is a
// file's basename, which may carry a quote. Concatenated, `we"ird.toml` made a
// header no parser accepts: the event never fired, the run never appeared, and
// nothing was logged.
func TestTheRunStartedTriggerIsAlwaysParseable(t *testing.T) {
	for _, name := range []string{
		"redeploy",
		`we"ird`,
		`back\slash`,
		"new\nline",
		"emoji-\U0001F680",
	} {
		t.Run(name, func(t *testing.T) {
			var got map[string]map[string]string
			if err := json.Unmarshal([]byte(runStartedTrigger("abc123", name, KindRequest)), &got); err != nil {
				t.Fatalf("header is not JSON: %v", err)
			}
			if got[web.RunStartedEvent]["target"] != "body" {
				t.Error("run notification depends on the action button surviving a redraw")
			}
			if back := got[web.RunStartedEvent][web.RunFieldRequest]; back != name {
				t.Errorf("request came back as %q, want %q", back, name)
			}
		})
	}
}
