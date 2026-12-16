package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func reloadFlow(t *testing.T, s *Server, source string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.root, "klyfts", "flow.toml"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
}

func TestReviewRequiresPreviouslyHiddenStepAfterReload(t *testing.T) {
	const path = "/klyfts/flow"
	const condition = `visible="{{ mode == 'advanced' }}"`
	const source = `
review=true
[[step]]
[[step.element]]
name="mode"
type="text"
[[step]]
` + condition + `
[[step.element]]
name="target"
type="select"
options=["blue","green"]
default="blue"
required=true
[button]
confirm="Apply?"
[[submit]]
use="write"
input={target="{{ target ?? 'fallback' }}"}
`
	files := fixture()
	files["klyfts/flow.toml"] = source
	up := newUpstream(t)
	s := newServer(t, up, files)
	values := url.Values{"s0_mode": {"basic"}}
	carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
	values.Add("_step", "1")
	carryDisplay(post(t, s, path, values, unlocked()).Body.String(), values)
	if values.Get("_step") != "2" || !values.Has("_shown_0") || values.Has("_shown_1") || !values.Has("_confirmed") {
		t.Fatal("expected review after skipping Target")
	}
	reloadFlow(t, s, strings.Replace(source, condition, "", 1))
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("accepted default from unseen step: %v", up.calls())
	}
	carryDisplay(w.Body.String(), values)
	if values.Get("_step") != "1" || values.Has("_review") || !values.Has("_shown_1") || !strings.Contains(w.Body.String(), `name="s1_target"`) || len(up.calls()) != 0 {
		t.Fatal("expected Target before any write")
	}
	values.Set("s1_target", "green")
	values.Add("_step", "2")
	carryDisplay(post(t, s, path, values, unlocked()).Body.String(), values)
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if !slices.Equal(up.calls(), []string{"/touch/green"}) {
		t.Errorf("calls %v", up.calls())
	}
}

func TestOneTimeResultSurvivesReload(t *testing.T) {
	const path = "/klyfts/flow"
	const issue = `
[[submit]]
[submit.send]
method="POST"
path="/issue"
[submit.output]
issued="{{ response.data[0].id }}"
`
	files := fixture()
	files["klyfts/flow.toml"] = issue + `
[submit.once]
"Code"="issued"
`
	s := newServer(t, newUpstream(t), files)
	w := submitSteps(t, s, path, url.Values{})
	id := awaitSubmit(t, s, w)
	owner := w.Result().Cookies()
	reloadFlow(t, s, issue)
	page := path + "/result/" + id
	claim := "/once/" + id + "/0"
	if !strings.Contains(get(t, s, path+"/run/"+id).Body.String(), page) || !strings.Contains(panelFor(t, s, id, KindKlyft), page) {
		t.Error("lost result link on reload")
	}
	response := get(t, s, page, owner...)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), claim) {
		t.Fatalf("lost owner result on reload: HTTP %d", response.Code)
	}
	if strings.Contains(get(t, s, page).Body.String(), claim) || post(t, s, claim, nil).Code != http.StatusGone {
		t.Fatal("lost owner restriction")
	}
	if post(t, s, claim, nil, owner...).Body.String() != "a" || post(t, s, claim, nil, owner...).Code != http.StatusGone {
		t.Fatal("expected exactly one retrieval")
	}
	next := awaitSubmit(t, s, submitSteps(t, s, path, url.Values{}))
	if strings.Contains(get(t, s, path+"/run/"+next).Body.String(), "/result/"+next) {
		t.Error("new run inherited old results")
	}
}

func TestReloadKeepsPublicCopySettingsWithRun(t *testing.T) {
	files := metaFixture()
	original := files["klyfts/flow.toml"]
	files["klyfts/flow.toml"] = "copy=['Result']\n" + original
	s := newServer(t, newUpstream(t), files)
	first := submitFlow(t, s, "web")
	reloadFlow(t, s, original)
	second := submitFlow(t, s, "worker")
	for id, want := range map[string]bool{first: true, second: false} {
		body := get(t, s, "/klyfts/flow/result/"+id).Body.String()
		if strings.Contains(body, "Copy Result") != want {
			t.Errorf("copy setting for run %s should be %t", id, want)
		}
	}
}

func TestConstantDisabledRequestAllowsFollowingSubmit(t *testing.T) {
	files := fixture()
	files["requests/disabled.toml"] = `
disabled="{{ off }}"
[constants]
off=true
[input]
missing={env="KLYFT_TEST_NOT_SET_EVER",required=true}
[send]
path="/disabled"
`
	files["klyfts/flow.toml"] = `
[[submit]]
use="disabled"
[[submit]]
use="write"
input={target="next"}
`
	up := newUpstream(t)
	s := newServer(t, up, files)
	id := awaitSubmit(t, s, submitSteps(t, s, "/klyfts/flow", url.Values{}))
	rec, _ := s.runs.Get(id)
	if !slices.Equal(up.calls(), []string{"/touch/next"}) || !slices.Equal(outcomes(rec), []string{"disabled:skipped", "write:ok"}) {
		t.Fatalf("got %v with calls %v", outcomes(rec), up.calls())
	}
}

func TestRunRequiresNewlyEnabledReview(t *testing.T) {
	const path = "/klyfts/flow"
	const pick = `
[[step]]
form="pick"
`
	const submit = `
[button]
confirm="Apply to {{ target }}?"
[[submit]]
use="write"
input={target="{{ target }}"}
`
	for _, test := range []struct {
		name, collection, reviewStep string
	}{
		{"same form", pick, "1"},
		{"review replaces step zero", "\n[constants]\ntarget=\"alpha\"\n", "0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = "review=false" + pick + submit
			up := newUpstream(t)
			s := newServer(t, up, files)
			values := url.Values{"s0_target": {"alpha"}}
			carryDisplay(post(t, s, path, values, unlocked()).Body.String(), values)
			prompt := values.Get("_confirmed")
			if values.Get("_step") != "0" || !values.Has("_shown_0") || prompt == "" {
				t.Fatal("expected Run on step zero")
			}
			reloadFlow(t, s, "review=true"+test.collection+submit)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Fatalf("bypassed newly enabled review: %v", up.calls())
			}
			carryDisplay(w.Body.String(), values)
			if values.Get("_step") != test.reviewStep || !values.Has("_review") || values.Get("_confirmed") != prompt ||
				!strings.Contains(w.Body.String(), "Nothing was submitted") || len(up.calls()) != 0 {
				t.Fatal("expected review with unchanged confirmation before any write")
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if !slices.Equal(up.calls(), []string{"/touch/alpha"}) {
				t.Errorf("calls %v", up.calls())
			}
		})
	}
}
