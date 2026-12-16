package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestUnlockCredentialTypes(t *testing.T) {
	s := newServer(t, newUpstream(t), usernameFixture())
	body := get(t, s, "/unlock").Body.String()
	for _, want := range []string{`type="text" id="f-username"`, `type="password" id="f-token"`} {
		if !strings.Contains(body, want) {
			t.Errorf("unlock missing %s", want)
		}
	}
}

func TestOneTimeResult(t *testing.T) {
	files := metaFixture()
	files["requests/write.toml"] += "issued = \"demo-once-{{ response.data[0].id }}\"\n"
	files["klyfts/flow.toml"] = "copy = [\"Result\"]\n" + strings.Replace(files["klyfts/flow.toml"], "[meta]", `
[submit.once]
"API key" = "issued"
[meta]`, 1)
	s := newServer(t, newUpstream(t), files)
	w := submitSteps(t, s, "/klyfts/flow", url.Values{"s0_target": {"web"}}, 0)
	id := awaitSubmit(t, s, w)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("missing private claim cookie")
	}
	path := "/klyfts/flow/result/" + id
	endpoint := "/once/" + id + "/0"
	const key = "demo-once-a"
	for range 2 {
		body := get(t, s, path, cookies...).Body.String()
		if !strings.Contains(body, "Copy Result") || !strings.Contains(body, "Copy API key") || !strings.Contains(body, endpoint) || strings.Contains(body, key) {
			t.Fatal("expected a copyable public value and a masked, unclaimed key")
		}
	}
	if strings.Contains(get(t, s, path).Body.String(), endpoint) || post(t, s, endpoint, nil).Code == http.StatusOK || get(t, s, endpoint, cookies...).Code == http.StatusOK {
		t.Fatal("a results URL or GET must never claim the key")
	}
	rec, _ := s.runs.Get(id)
	if len(rec.Details) != 2 || len(rec.Steps[0].Details) != 0 {
		t.Fatal("one-time key entered run history")
	}
	results := make(chan bool, 2)
	for range 2 {
		go func() {
			claim := post(t, s, endpoint, nil, cookies...)
			results <- claim.Code == http.StatusOK && claim.Header().Get("Cache-Control") == "no-store" && claim.Body.String() == key
		}()
	}
	first, second := <-results, <-results
	if first == second {
		t.Fatal("expected exactly one successful claim")
	}
	if post(t, s, endpoint, nil, cookies...).Code == http.StatusOK || strings.Contains(get(t, s, path, cookies...).Body.String(), endpoint) {
		t.Fatal("consumed value remained available")
	}
}

// Merely loading the result, or letting another browser try the link, must
// leave all the values for the browser that started the run.
func TestOneTimeOnlyResult(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
[[submit]]
[submit.send]
method="POST"
path="/issue"
[submit.output]
first="{{ response.data[0].id }}"
second="{{ response.data[1].id }}"
[submit.once]
"First code"="first"
"Second code"="second"
`
	s := newServer(t, newUpstream(t), files)
	const path = "/klyfts/flow"
	open := get(t, s, path, unlocked())
	owner := open.Result().Cookies()
	values := url.Values{}
	carryDisplay(open.Body.String(), values)
	if len(owner) != 1 {
		t.Fatal("expected browser binding on opening the flow")
	}
	w := post(t, s, path+"/submit", values, unlocked(), owner[0])
	id := awaitSubmit(t, s, w)
	page := path + "/result/" + id
	endpoint := "/once/" + id + "/"
	body := get(t, s, page, owner...).Body.String()
	if !strings.Contains(body, "First code") || !strings.Contains(body, "Second code") || strings.Index(body, "First code") > strings.Index(body, "Second code") {
		t.Fatal("one-time rows missing or out of declaration order")
	}
	other := get(t, s, path, unlocked()).Result().Cookies()
	if post(t, s, endpoint+"0", nil, other...).Code != http.StatusGone {
		t.Fatal("another browser retrieved a private output")
	}
	if post(t, s, endpoint+"1", nil, owner...).Body.String() != "b" {
		t.Fatal("second value was lost or reached by the wrong label")
	}
	if fields := s.runs.privateFields(id, owner[0].Value); len(fields) != 2 || fields[0].Path == "" || fields[1].Path != "" {
		t.Fatal("retrieval should only consume one value")
	}
	forgotten := post(t, s, "/forget", nil, owner...).Result().Cookies()
	cleared := false
	for _, c := range forgotten {
		if c.Name == ownerCookie && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("Forget kept the private result cookie")
	}
	s.runs.mu.Lock()
	s.runs.private[id].expires = time.Now().Add(-time.Second)
	s.runs.mu.Unlock()
	if post(t, s, endpoint+"0", nil, owner...).Code != http.StatusGone || strings.Contains(get(t, s, page, owner...).Body.String(), endpoint) {
		t.Fatal("expired private output was still available")
	}
}
