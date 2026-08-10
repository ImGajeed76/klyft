package server

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/web"
)

// What the browser and the server have to agree on, checked at the end nothing
// in Go can see: app.js, which spells every one of these by hand.
//
// None of it errors when it drifts. The post still succeeds, the JSON still
// parses, and the panel still draws. It just draws something else.

func script(t *testing.T) string {
	t.Helper()

	data, err := web.Asset("app.js")
	if err != nil {
		t.Fatalf("reading app.js: %v", err)
	}
	return string(data)
}

// The keys the browser writes into a run it recorded itself, which is every run
// klyft never saw: one it fired and one that never reached the server.
//
// A key the server does not know unmarshals to the zero value and is silently
// dropped on the next merge. Rename done and a refused request comes back
// unfinished, so the panel draws it as lost, which says klyft does not know how
// it ended rather than that it failed.
var browserRunKeys = []string{
	"id", "request", "kind", "outcome", "message", "started", "elapsed", "done",
}

func TestTheBrowserAndStoredRunAgreeOnKeys(t *testing.T) {
	tags := make(map[string]bool)
	rt := reflect.TypeFor[storedRun]()
	for i := range rt.NumField() {
		tag, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		tags[tag] = true
	}

	src := script(t)
	for _, key := range browserRunKeys {
		if !tags[key] {
			t.Errorf("storedRun has no json:%q, so what the browser records under it is dropped", key)
		}
		if !strings.Contains(src, key+":") {
			t.Errorf("app.js records no %s, so the server never learns it", key)
		}
	}
}

// The browser keeps its own history and the server bounds what it will read out
// of one post. The browser's limit has to be the smaller of the two.
//
// Otherwise a poll is lossy: the browser posts more than the server will parse,
// the server answers with the merge of what it read, and app.js stores that
// answer over everything it had. The tail is gone, with no error anywhere.
func TestTheBrowserKeepsFewerRunsThanTheServerWillRead(t *testing.T) {
	const decl = "var RUNS_MAX = "

	src := script(t)
	at := strings.Index(src, decl)
	if at < 0 {
		t.Fatalf("app.js no longer declares %q, so this pins nothing", decl)
	}
	rest := src[at+len(decl):]
	digits, _, _ := strings.Cut(rest, ";")

	kept, err := strconv.Atoi(strings.TrimSpace(digits))
	if err != nil {
		t.Fatalf("RUNS_MAX is not a number: %v", err)
	}
	if kept > maxStoredRuns {
		t.Errorf("the browser keeps %d runs but the server reads at most %d, so every poll drops the tail",
			kept, maxStoredRuns)
	}
}

func TestTheScriptPostsTheThemeWhereKlyftListens(t *testing.T) {
	src := script(t)
	for _, want := range []string{`"` + themePath + `"`, `"` + themeField + `=`} {
		if !strings.Contains(src, want) {
			t.Errorf("app.js does not post %s, so a theme change is never stored", want)
		}
	}
}
