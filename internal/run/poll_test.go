package run

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// A caller can name a field "poll". Each attempt reads that field to
// address the job, while completion and results read the job's response.
func TestPollRetriesKeepCallerBinding(t *testing.T) {
	status := decodeRequest(t, `
[input]
id = { required = true }
[send]
path = "/jobs/{{ id }}"
`)
	for _, tc := range []struct{ name, target string }{
		{"inline", `
[poll.send]
path = "/jobs/{{ poll }}"
`},
		{"named", `
use = "status"
[poll.input]
id = "{{ poll }}"
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int64
			up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/start" {
					writeJSON(w, http.StatusAccepted, map[string]string{"job": "job-1"})
					return
				}
				attempt := attempts.Add(1)
				if r.URL.Path != "/jobs/job-1" {
					t.Errorf("attempt %d requested %q, want /jobs/job-1", attempt, r.URL.Path)
				}
				writeJSON(w, http.StatusOK, map[string]any{"done": attempt >= 2, "attempt": attempt})
			})
			req := decodeRequest(t, `
[send]
path = "/start"
[poll]
until = "{{ poll.response.done }}"
timeout = "1s"
`+tc.target+`
[output]
summary = "{{ response.job }}/{{ poll.response.attempt }}"
[meta]
Attempt = "{{ poll.response.attempt }}"
`)
			req.Inline = true
			exec := newExecutor(t, up.URL, map[string]*config.Request{"status": status})
			res := exec.Do(t.Context(), req, nil, eval.Scope{"poll": "job-1"})
			if res.Outcome != OutcomeOK || res.Polls != 2 || res.Outputs["summary"] != "job-1/2" {
				t.Fatalf("expected the original response and completed poll, got %+v", res)
			}
			if len(res.Details) != 1 || res.Details[0].Value != "2" {
				t.Errorf("expected metadata from the completed attempt, got %+v", res.Details)
			}
		})
	}
}
