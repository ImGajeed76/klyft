package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func usernameFixture() map[string]string {
	files := fixture()
	files["klyft.toml"] += `
[[credential]]
name="username"
type="text"
input=true
attach="header"
header="X-User"
value="{{ credential.username }}"
`
	return files
}

func unlockUsername(t *testing.T, s *Server, username string) []*http.Cookie {
	t.Helper()
	w := post(t, s, "/unlock", url.Values{"username": {username}, "token": {suppliedToken}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("unlock status %d", w.Code)
	}
	return w.Result().Cookies()
}

func TestUnlockUsernameRoundTrip(t *testing.T) {
	files := usernameFixture()
	files["requests/read.toml"] = `
[send]
path="/items"
credential=["username"]
[send.header]
Authorization="{{ credential.username }}"
[output]
items="{{ response.data }}"
`
	up := newUpstream(t)
	s := newServer(t, up, files)
	for _, username := range []string{"staging", "山田", "Renée", "name+tag%20; \"alias\""} {
		w := get(t, s, "/views/dash", unlockUsername(t, s, username)...)
		if w.Code != http.StatusOK || up.lastAuth() != username {
			t.Errorf("username %q did not reach the local upstream intact, status %d", username, w.Code)
		}
	}
}

func TestUsernameDoesNotChangeSelectionsOrResults(t *testing.T) {
	files := usernameFixture()
	files["forms/pick.toml"] = `
[[request]]
use="read"
[[element]]
name="environment"
type="select"
options="{{ items }}"
option_key="{{ option.id }}"
option_label="{{ option.name }}"
required=true
[output]
target="{{ environment.id }}"
`
	files["klyfts/flow.toml"] += `
[meta]
title="Deploy to {{ target }}"
Environment="{{ target }}"
`
	up := newUpstreamWith(t, `{"data":[{"id":"staging","name":"Staging"}]}`)
	s := newServer(t, up, files)
	cookies := unlockUsername(t, s, "staging")
	body := get(t, s, "/klyfts/flow", cookies...).Body.String()
	if !strings.Contains(body, `value="staging"`) {
		t.Fatal("the username changed the environment's option key")
	}
	values := url.Values{"s0_environment": {"staging"}}
	carryDisplay(body, values)
	nextStep(t, s, "/klyfts/flow", values, cookies...)
	id := awaitSubmit(t, s, post(t, s, "/klyfts/flow/submit", values, cookies...))
	if calls := up.calls(); len(calls) == 0 || calls[len(calls)-1] != "/touch/staging" {
		t.Error("write changed the environment")
	}
	rec, ok := s.runs.Get(id)
	if !ok || rec.Title != "Deploy to staging" || len(rec.Details) != 1 || rec.Details[0].Value != "staging" {
		t.Error("title or result lost the selected environment")
	}
}

func TestOneTimeResultIsNeverRewritten(t *testing.T) {
	files := usernameFixture()
	files["klyfts/flow.toml"] = `
[[submit]]
[submit.send]
method="POST"
path="/issue"
[submit.output]
issued="{{ response.issued }}"
overlap="{{ response.overlap }}"
[submit.once]
"Code"="issued"
"Protected"="overlap"
`
	up := newUpstreamWith(t, `{"issued":"demo-once-a","overlap":"protected-`+suppliedToken+`"}`)
	s := newServer(t, up, files)
	cookies := unlockUsername(t, s, "demo-once")
	values := url.Values{}
	carryDisplay(get(t, s, "/klyfts/flow", cookies...).Body.String(), values)
	w := post(t, s, "/klyfts/flow/submit", values, cookies...)
	id := awaitSubmit(t, s, w)
	owner := w.Result().Cookies()
	path := "/once/" + id + "/"
	if got := post(t, s, path+"0", nil, owner...); got.Code != http.StatusOK || got.Body.String() != "demo-once-a" {
		t.Error("a text credential changed the issued value")
	}
	if post(t, s, path+"1", nil, owner...).Code != http.StatusGone {
		t.Error("a result altered by secret redaction was available to copy")
	}
}
