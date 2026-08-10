package config

import (
	"os"
	"strings"
	"testing"
)

// The docs quote klyft's diagnostics word for word, inside `!!! output` blocks,
// so a reader can match what they see in the terminal against the page. Nothing
// held the two together, and four references to a "run JSON" endpoint outlived
// the endpoint itself because of it.
//
// Only the diagnostics a page actually quotes. This is not a rule that every
// message must appear in the docs; it is that a quote which is already there
// has to stay true.
func TestTheDocsQuoteTheDiagnosticsTheyShow(t *testing.T) {
	for _, q := range []struct{ doc, detail string }{
		{
			doc: "../../docs/concepts/credentials.md",
			detail: "Meta is sent to the browser and kept in its storage, so a credential\n" +
				"named here would outlive the run.",
		},
	} {
		page, err := os.ReadFile(q.doc)
		if err != nil {
			t.Fatalf("reading %s: %v", q.doc, err)
		}
		for _, line := range strings.Split(q.detail, "\n") {
			if !strings.Contains(string(page), line) {
				t.Errorf("%s no longer quotes the diagnostic; it is missing:\n  %s", q.doc, line)
			}
		}
	}
}
