package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/run"
)

func TestInlineCollectionAndPartialSubmission(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	files["app/klyfts/create.toml"] = `
[input]
seed = {required=true}
[[step]]
title="Choose"
  [[step.element]]
  type="select"
  name="size"
  options=[{id="s",label="Small",memory=1024},{id="l",label="Large",memory=4096}]
  option_key="{{ option.id }}"
  option_label="{{ option.label }}"
  default="{{ seed }}"
  required=true

  [[step.element]]
  type="number"
  name="memory"
  default="{{ size?.memory }}"
  min=512
  [step.element.messages]
  min="Too little memory."

  [[step.compute]]
  units="{{ memory / 1024 }}"
  target="{{ size.id }}-{{ units }}"

[review]
Size="{{ size.label }}"
Memory="{{ units }} GB"

[button]
label="Create"
confirm="Create {{ target }}?"

[[submit]]
  [submit.send]
  path="/make/{{ target }}"
  [submit.output]
  new_id="{{ response.data[0].id }}"

[[compute]]
next="{{ new_id }}-next"

[[submit]]
on_error="continue"
  [submit.send]
  path="/failed"
  [submit.response]
  success="{{ false }}"
  error="Failed on purpose"

[[submit]]
  [submit.send]
  path="/again/{{ next }}"

[meta]
title="Create {{ target }}"
Result="{{ new_id }}"
`
	s := newServer(t, up, files)
	const path = "/klyfts/app/create"
	first := get(t, s, path+"?seed=s", unlocked())
	if !strings.Contains(first.Body.String(), `value="1024"`) {
		t.Fatal("object default did not feed the number field")
	}
	values := url.Values{"_input_seed": {"s"}, "s0_size": {"l"}, "s0_memory": {"1024"}, "_auto_s0_memory": {"1"}}
	carryDisplay(first.Body.String(), values)
	review := nextStep(t, s, path, values, unlocked()).Body.String()
	for _, want := range []string{"Large", "4 GB", "Create l-4?"} {
		if !strings.Contains(review, want) {
			t.Errorf("review missing %q", want)
		}
	}
	values.Del("_auto_s0_memory")
	values.Set("s0_memory", "64")
	invalid := post(t, s, path+"/submit", values, unlocked())
	if !strings.Contains(invalid.Body.String(), "Too little memory.") || len(up.calls()) != 0 {
		t.Fatal("validation did not stop submit")
	}
	carryDisplay(invalid.Body.String(), values)
	values.Set("s0_memory", "2048")
	review = nextStep(t, s, path, values, unlocked()).Body.String()
	if !values.Has("_confirmed") || !strings.Contains(review, "Create l-2?") {
		t.Fatal("missing confirmation for updated answers")
	}
	response := post(t, s, path+"/submit", values, unlocked())
	id := awaitSubmit(t, s, response)
	rec, _ := s.runs.Get(id)
	if rec.Outcome != string(run.OutcomePartial) || rec.Title != "Create l-2" || len(rec.Details) != 1 || rec.Details[0].Value != "a" {
		t.Fatalf("partial result: %+v", rec)
	}
	if got := up.calls(); !slices.Equal(got, []string{"/make/l-2", "/failed", "/again/a-next"}) {
		t.Fatalf("unexpected submit chain %v", got)
	}
}

func TestSelectionClearsWithoutRestoringDefault(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	files["forms/pick.toml"] = `
export=["target"]
[[element]]
type="select"
name="target"
default="a"
options=[{id="a"},{id="b"}]
option_key="{{ option.id }}"
option_disabled="{{ option.id == 'b' }}"
`
	s := newServer(t, up, files)
	for _, key := range []string{"b", "gone"} {
		values := url.Values{"s0_target": {key}, "_auto_s0_target": {"1"}}
		body := post(t, s, "/klyfts/flow/submit", values, unlocked()).Body.String()
		if strings.Contains(body, `value="a" selected`) || strings.Contains(body, "_auto_s0_target") || !strings.Contains(body, "no longer available") {
			t.Fatalf("invalid key %q was not cleared", key)
		}
	}
	if len(up.calls()) != 0 {
		t.Fatal("invalid option reached upstream")
	}
}

func TestViewOrderingFilteringPagingAndInlineAction(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	files["app/views/list.toml"] = `
[[element]]
type="text"
name="query"
url=true

[[compute]]
total=1
saved="{{ total + 2 }}"

[[widget]]
type="stat"
value="Before {{ total }}"

[[request]]
  [request.send]
  path="/list/{{ query }}"
  [request.output]
  total="{{ len(response.data) }}"

[[compute]]
summary="{{ saved + total }}"

[[widget]]
type="stat"
value="After {{ summary }}"

[[widget]]
type="table"
page_size=1
source=[{id="ten",n=10},{id="two",n=2}]
  [[widget.column]]
  label="Name"
  type="link"
  value="{{ row.id }}"
  href="/item/{{ row.id }}"
  sort_by="{{ row.n }}"
  [[widget.column]]
  type="actions"
  display="menu"
    [[widget.column.action]]
    label="Run"
    [widget.column.action.send]
    path="/go/{{ row.id }}/{{ summary }}"
`
	s := newServer(t, up, files)
	const path = "/views/app/list"
	body := get(t, s, path+"?query=first", unlocked()).Body.String()
	for _, want := range []string{"Before 1", "After 5", "/item/ten", "Page 1 of 2", `id="sort-w2.0"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	values := url.Values{"filter_query": {"later"}, "_sort": {"w2.0"}}
	resp := post(t, s, path, values, unlocked())
	body = resp.Body.String()
	if resp.Header().Get("HX-Replace-Url") != path+"?query=later" || !strings.Contains(body, "/item/two") || strings.Contains(body, "/item/ten") {
		t.Fatal("expected sorted first page with query")
	}
	// htmx restores keyboard focus by matching the original control ID.
	if strings.Count(body, `id="sort-w2.0"`) != 1 {
		t.Error("sorted table lost its focus target")
	}
	for _, id := range []string{`id="previous-w2"`, `id="next-w2"`} {
		if !strings.Contains(body, id) {
			t.Errorf("missing pager focus target %s", id)
		}
	}
	values.Del("_sort")
	values.Set("_sort_w2", "w2.0")
	values.Set("_page_w2", "2")
	second := post(t, s, path, values, unlocked()).Body.String()
	if !strings.Contains(second, "/item/ten") || !strings.Contains(second, "Page 2 of 2") {
		t.Fatal("lost sort or page")
	}
	_, tail, ok := strings.Cut(body, `"_inline":"`)
	if !ok {
		t.Fatal("no action payload")
	}
	token, _, _ := strings.Cut(tail, `"`)
	action := url.Values{"_inline": {token}}
	started := post(t, s, "/inline/app/list/action-2", action, unlocked())
	var result struct{ ID string }
	if err := json.Unmarshal(started.Body.Bytes(), &result); err != nil {
		t.Fatalf("start: %s", started.Body.String())
	}
	awaitRun(t, s, result.ID)
	if got := up.calls(); !slices.Equal(got, []string{"/list/first", "/list/later", "/list/later", "/go/two/5"}) {
		t.Fatalf("view calls %v", got)
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
	if w := post(t, s, "/inline/app/list/action-2", action, unlocked()); w.Code != http.StatusConflict {
		t.Fatal("action survived reload")
	}
}

func TestMissingRequiredSubmitInputIsAnError(t *testing.T) {
	for _, decl := range []string{"target = { required = true }", "target.required = true"} {
		t.Run(decl, func(t *testing.T) { checkMissingSubmitInput(t, decl) })
	}
}

func checkMissingSubmitInput(t *testing.T, declaration string) {
	t.Helper()
	up := newUpstream(t)
	files := fixture()
	files["requests/write.toml"] = "[input]\n" + declaration + "\n[send]\npath='/start'"
	files["klyfts/flow.toml"] = `
[[submit]]
use="write"
input={target="{{ '' }}"}
[[submit]]
[submit.send]
path="/should-not-run"
`
	s := newServer(t, up, files)
	w := submitSteps(t, s, "/klyfts/flow", url.Values{})
	id := awaitSubmit(t, s, w)
	rec, _ := s.runs.Get(id)
	if rec.Outcome != string(run.OutcomeError) || len(up.calls()) != 0 {
		t.Fatalf("unexpected result %+v, calls %v", rec, up.calls())
	}
}

func TestSortLargeIntegersBeforePaging(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[widget]]
type="table"
source=[{n=9007199254740993},{n=9007199254740992}]
page_size=1
[[widget.column]]
label="Key"
sortable=true
value="{{ row.n }}"
`
	s := newServer(t, newUpstream(t), files)
	values := url.Values{"_sort": {"w0.0"}}
	for _, want := range []string{"9007199254740992", "9007199254740993"} {
		body := post(t, s, "/views/dash", values, unlocked()).Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("first page does not show %s", want)
		}
		values.Set("_sort_w0", "w0.0")
	}
}
