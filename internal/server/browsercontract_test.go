package server

import (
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

// The keys a locally recorded run is written under are pinned by
// TestTheScriptWritesTheKeysTheServerReads, which walks storedRun's tags rather
// than listing them, so a new field is covered without anyone adding it here.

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

// The browser bounds the body it posts, and the server bounds the body it will
// read. The browser's has to be the smaller.
//
// It has to measure the same thing, too. Counting the JSON's length instead
// counts UTF-16 units, and one Japanese character is one unit, three bytes and
// nine once percent-encoded, so a history well under a length cap posted three
// and a half megabytes and was refused every time. Hence "POST" in the name:
// what is bounded is the encoded body, not the list.
//
// Room is left below the server's cap because the same form posts an `open`
// field for every expanded row.
func TestTheBrowserPostsLessThanTheServerWillRead(t *testing.T) {
	const decl = "var RUNS_POST_MAX = "

	src := script(t)
	at := strings.Index(src, decl)
	if at < 0 {
		t.Fatalf("app.js no longer declares %q, so this pins nothing", decl)
	}
	expr, _, _ := strings.Cut(src[at+len(decl):], ";")

	// Written as a product, the way the other limits in that file are.
	lhs, rhs, ok := strings.Cut(expr, "*")
	if !ok {
		t.Fatalf("RUNS_POST_MAX is not a product: %q", expr)
	}
	a, err := strconv.Atoi(strings.TrimSpace(lhs))
	if err != nil {
		t.Fatalf("RUNS_POST_MAX: %v", err)
	}
	b, err := strconv.Atoi(strings.TrimSpace(rhs))
	if err != nil {
		t.Fatalf("RUNS_POST_MAX: %v", err)
	}

	if posts := a * b; posts >= maxFormBytes {
		t.Errorf("the browser posts up to %d bytes and the server reads at most %d, "+
			"so the panel refuses its own history and cannot recover", posts, maxFormBytes)
	}
}
