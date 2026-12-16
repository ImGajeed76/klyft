package run

import (
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

func TestSkippedTitleUsesOnlyItsInputs(t *testing.T) {
	e := newExecutor(t, "", nil)
	r := &config.Request{
		InputOrder: []string{"location", "environment", "name"},
		Input: map[string]config.InputDecl{
			"location":    {Required: true},
			"environment": {Required: true},
			"name":        {Default: config.Value{Expr: "{{ environment }}"}},
		},
		Meta: map[string]config.Expr{config.MetaTitle: "Cleanup on {{ name }}"},
	}
	wiring := map[string]config.Expr{"location": "{{ '' }}", "environment": "{{ target }}"}
	scope := eval.Scope{"target": "staging", "name": "caller"}
	if got := e.SkippedTitle(r, wiring, scope); got != "Cleanup on staging" {
		t.Errorf("unrelated missing input suppressed title: %q", got)
	}
	const key = "KLYFT_TEST_SKIP_NAME"
	t.Setenv(key, "preview")
	r.Input["name"] = config.InputDecl{Env: key, Default: config.Value{Expr: "{{ location }}"}}
	if got := e.SkippedTitle(r, wiring, scope); got != "Cleanup on preview" {
		t.Errorf("an unused default suppressed the environment override: %q", got)
	}
	r.Meta[config.MetaTitle] = "Cleanup in {{ location }}"
	if got := e.SkippedTitle(r, wiring, scope); got != "" {
		t.Errorf("missing required title input produced %q", got)
	}
}
