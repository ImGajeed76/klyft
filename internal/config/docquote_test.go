package config

import (
	"os"
	"strings"
	"testing"
)

// The docs quote klyft's diagnostics word for word, inside `!!! output` blocks,
// so a reader can match what they see in the terminal against the page.
//
// The detail comes from the constant the diagnostic itself uses. Written out
// here instead, this would only prove the page matches a copy in this file, and
// rewording the real message would leave it green while the page went stale.
func TestTheDocsQuoteTheDiagnosticsTheyShow(t *testing.T) {
	for _, q := range []struct{ doc, detail string }{
		{doc: "../../docs/concepts/credentials.md", detail: MetaCredentialDetail},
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
