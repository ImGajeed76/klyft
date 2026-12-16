package server

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRepeatCarriesOnlyDeclaredLaunchInputs(t *testing.T) {
	files := metaFixture()
	files["klyfts/flow.toml"] += `
[input]
seed={required=true}
other={default="internal-default"}
`
	s := newServer(t, newUpstream(t), files)
	values := url.Values{"_input_seed": {"one/two + three"}, "_input_unknown": {"ignored"}, "s0_target": {"form-answer"}}
	response := submitSteps(t, s, "/klyfts/flow", values, 0)
	id := awaitSubmit(t, s, response)
	for _, screen := range []string{"run", "result"} {
		body := get(t, s, "/klyfts/flow/"+screen+"/"+id, unlocked()).Body.String()
		_, after, ok := strings.Cut(html.UnescapeString(body), `href="/klyfts/flow?`)
		query, _, _ := strings.Cut(after, `"`)
		if !ok || query != "seed=one%2Ftwo+%2B+three" {
			t.Errorf("%s missing repeat link with just the launch input", screen)
			continue
		}
		if w := get(t, s, "/klyfts/flow?"+query, unlocked()); w.Code != http.StatusOK {
			t.Errorf("%s repeat returned %d", screen, w.Code)
		}
	}
}

func TestRunRoutesInsideNamespaces(t *testing.T) {
	for _, id := range []string{"ops/run/deploy", "ops/result/deploy"} {
		files := metaFixture()
		prefix, _, _ := strings.Cut(id, "/deploy")
		files[prefix+"/klyfts/deploy.toml"] = files["klyfts/flow.toml"]
		s := newServer(t, newUpstream(t), files)
		path := "/klyfts/" + id
		w := submitSteps(t, s, path, url.Values{"s0_target": {"api"}}, 0)
		runID := awaitSubmit(t, s, w)
		for _, screen := range []string{"run", "result"} {
			got := get(t, s, path+"/"+screen+"/"+runID, unlocked())
			want := "Touched api"
			if screen == "run" {
				want = path + "/result/" + runID
			}
			if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), want) {
				t.Errorf("%s %s did not show submitted run (HTTP %d)", id, screen, got.Code)
			}
		}
	}
}

func TestNamespacedRedrawKeepsLaunchInput(t *testing.T) {
	// The child's redraw and the parent's submit share the same path.
	const path = "/klyfts/team/submit"
	t.Setenv("KLYFT_TEST_DRAW", "staging")
	team := func(input string) map[string]string {
		files := fixture()
		files["klyfts/team.toml"] = files["klyfts/flow.toml"]
		files["team/klyfts/submit.toml"] = `
review = false
[input]
_draw = {` + input + `}
[[step]]
form = "pick"
[[submit]]
use = "write"
input = { target = "{{ _draw }}" }
`
		return files
	}
	for _, tc := range []struct{ name, input, query, want string }{
		{"default", `default="preview"`, "", "preview"},
		{"environment", `env="KLYFT_TEST_DRAW"`, "", "staging"},
		{"explicit", `env="KLYFT_TEST_DRAW"`, "?_draw=beta", "beta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t)
			s := newServer(t, up, team(tc.input))
			body := get(t, s, path+tc.query, unlocked()).Body.String()
			_, form, _ := strings.Cut(body, `<form id="klyft-form"`)
			_, action, _ := strings.Cut(form, `hx-post="`)
			redraw, _, ok := strings.Cut(action, `"`)
			if !ok {
				t.Fatal("missing child redraw URL")
			}
			answers := func(page string) url.Values {
				values := url.Values{"s0_target": {"edited"}}
				carryDisplay(page, values)
				if value, found := hiddenField(page, "_input__draw"); found {
					values.Set("_input__draw", value)
				}
				return values
			}
			body = post(t, s, html.UnescapeString(redraw), answers(body), unlocked()).Body.String()
			if !strings.Contains(body, `hx-post="`+path+`/submit"`) || len(up.calls()) != 0 {
				t.Fatal("redraw did not stay on the child form")
			}
			run := awaitSubmit(t, s, post(t, s, path+"/submit", answers(body), unlocked()))
			if got := up.calls(); len(got) != 1 || got[0] != "/touch/"+tc.want {
				t.Errorf("child submitted %v, want /touch/%s", got, tc.want)
			}
			body = get(t, s, path+"/run/"+run, unlocked()).Body.String()
			if !strings.Contains(body, `href="`+path+tc.query+`"`) {
				t.Errorf("repeat link should contain only the launch query %q", tc.query)
			}
		})
	}
	up := newUpstream(t)
	s := newServer(t, up, team(""))
	awaitSubmit(t, s, submitSteps(t, s, "/klyfts/team", url.Values{"s0_target": {"parent"}}, 0))
	if got := up.calls(); len(got) != 1 || got[0] != "/touch/parent" {
		t.Errorf("parent submitted %v", got)
	}
}

func TestRequiredOverrideUsesFieldValue(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] += `
[element.messages]
required="{{ target == '' ? 'Choose a target' : 'Wrong value' }}"
`
	s := newServer(t, newUpstream(t), files)
	body := post(t, s, "/klyfts/flow", url.Values{"_step": {"0", "1"}, "s0_target": {""}}, unlocked()).Body.String()
	if !strings.Contains(body, "Choose a target") || !strings.Contains(body, `aria-invalid="true"`) {
		t.Error("required override did not see the empty text answer")
	}
}

func TestRequiredSelectShowsAuthoredMessageOnNext(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
export = ["target"]
[[element]]
name = "target"
type = "select"
required = true
options = ["a"]
messages.required = "Choose a target"`
	s := newServer(t, newUpstream(t), files)
	body := get(t, s, "/klyfts/flow", unlocked()).Body.String()
	_, rest, _ := strings.Cut(body, "<select ")
	attrs, _, _ := strings.Cut(rest, ">")
	if !strings.Contains(attrs, `aria-required="true"`) || strings.Contains(attrs, " required") {
		t.Fatal("native validation can preempt the configured message")
	}
	values := url.Values{"_step": {"0", "1"}, "s0_target": {""}}
	if body := post(t, s, "/klyfts/flow", values, unlocked()).Body.String(); !strings.Contains(body, "Choose a target") {
		t.Error("Next omitted required message")
	}
}

func TestURLFilterCardinality(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
name="flag"
type="toggle"
url=true
[[element]]
name="items"
type="multiselect"
options=["a","b"]
url=true
`
	s := newServer(t, newUpstream(t), files)
	for _, flag := range []string{"true", ""} {
		values := url.Values{"filter_flag": {""}, "filter_items": {"", "a", "b"}}
		if flag != "" {
			values.Add("filter_flag", flag)
		}
		w := post(t, s, "/views/dash", values, unlocked())
		if got := w.Header().Get("HX-Replace-Url"); got != "/views/dash?flag="+flag+"&items=a&items=b" {
			t.Errorf("wrong query %q", got)
		}
	}
}

func TestTextColumnTone(t *testing.T) {
	for _, kind := range []string{"", "type='text'"} {
		t.Run(kind, func(t *testing.T) {
			files := fixture()
			files["views/dash.toml"] = `
[[widget]]
type="table"
source=[{state="good"},{state="warn"}]
[[widget.column]]
label="State"
value="{{ row.state }}"
tone="{{ row.state }}"
` + kind
			s := newServer(t, newUpstream(t), files)
			body := get(t, s, "/views/dash", unlocked()).Body.String()
			for _, tone := range []string{"good", "warn"} {
				if !strings.Contains(body, `data-tone="`+tone+`"`) {
					t.Errorf("missing %s tone", tone)
				}
			}
		})
	}
}

func TestFilterFallbackOrder(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
name="flag"
type="toggle"
url=true
[[element]]
name="choice"
type="radio"
options=["one", "two"]
url=true
[[widget]]
type="text"
value="state: {{ flag }}/{{ choice }}"
`
	s := newServer(t, newUpstream(t), files)
	for _, values := range []url.Values{
		{"filter_flag": {"true", ""}, "filter_choice": {"", "one"}},
		{"filter_flag": {"", "true"}, "filter_choice": {"one", ""}},
	} {
		w := post(t, s, "/views/dash", values, unlocked())
		if got := w.Header().Get("HX-Replace-Url"); got != "/views/dash?choice=one&flag=true" || !strings.Contains(w.Body.String(), "state: true/one") {
			t.Errorf("POST %v gave %s", values, got)
		}
	}
}

func TestConditionalValidationMessageCanReachServer(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
export=["target"]
[[element]]
type="text"
name="target"
default="alpha"
required=true
pattern="[a-z]+"
messages.required="{{ target == '' ? 'Pick a name' : '' }}"
messages.pattern="Use lowercase letters"
`
	s := newServer(t, newUpstream(t), files)
	body := get(t, s, "/klyfts/flow", unlocked()).Body.String()
	_, form, _ := strings.Cut(body, `<form id="klyft-form"`)
	start, _, _ := strings.Cut(form, ">")
	if !strings.Contains(start, "novalidate") {
		t.Error("native validation will block the configured messages on Next")
	}
	for answer, want := range map[string]string{"": "Pick a name", "ABC": "Use lowercase letters"} {
		w := post(t, s, "/klyfts/flow", url.Values{"_step": {"0", "1"}, "s0_target": {answer}}, unlocked())
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

// htmx restores focus by id. An option keeps its identity if its position changes.
func TestRadioFocusFollowsTheOption(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
name="choice"
type="radio"
options=["api", "docs"]
`
	s := newServer(t, newUpstream(t), files)
	w := post(t, s, "/views/dash", url.Values{"filter_choice": {"docs", ""}}, unlocked())
	for _, key := range []string{"api", "docs"} {
		if !strings.Contains(w.Body.String(), `id="radio-filter_choice-`+key+`"`) {
			t.Errorf("radio %s has no stable focus target", key)
		}
	}
}

func TestTableClickIncludesFilterEdit(t *testing.T) {
	files := fixture()
	files["views/edits.toml"] = `
[[element]]
name="search"
type="text"

[[widget]]
type="table"
page_size=2
source="{{ filter(['alpha','beta','gamma','delta','last','adam'], # contains search) }}"
[[widget.column]]
label="Item"
value="{{ row }}"
sort_by="{{ row }}"
`
	s := newServer(t, newUpstream(t), files)
	values := url.Values{"filter_search": {"a"}, "_page_w0": {"3"}, "_filter_changed": {"1"}}
	for _, tc := range []struct{ sort, page, item string }{
		{"", "Page 1 of 3", "beta"},
		{"w0.0", "Page 1 of 3", "adam"},
	} {
		values.Set("_sort", tc.sort)
		body := post(t, s, "/views/edits", values, unlocked()).Body.String()
		if !strings.Contains(body, tc.page) || !strings.Contains(body, tc.item) {
			t.Errorf("expected %s with %s after edit and click", tc.page, tc.item)
		}
	}
	values.Del("_filter_changed")
	values.Del("_sort")
	if !strings.Contains(post(t, s, "/views/edits", values, unlocked()).Body.String(), "Page 3 of 3") {
		t.Error("ordinary pagination was reset")
	}
}
