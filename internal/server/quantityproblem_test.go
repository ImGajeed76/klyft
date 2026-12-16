package server

import (
	"strings"
	"testing"
)

// `empty` is the config author's sentence for a source with nothing in it.
// klyft reused it whenever a number would not read, so a page said "Nothing
// deployed, so nothing is using memory" directly above a table listing four
// deployed services. The sentence is the author's and it was true of a state
// that had not happened.
func TestBadDataDoesNotBorrowTheAuthoredEmptyState(t *testing.T) {
	const authored = "Nothing deployed, so nothing is using memory."

	view := func(widget string) string {
		return "title = \"Dash\"\n\n[[request]]\nuse = \"read\"\n\n" + widget
	}

	cases := []struct {
		name   string
		widget string
		want   string
	}{
		{
			// The scale comes from the API and arrives as text. The source has
			// items in it either way, which is what makes the authored sentence
			// wrong rather than merely unhelpful.
			name: "a bar whose scale is text",
			widget: `
[[widget]]
type = "bar"
label = "Memory"
source = "{{ items }}"
row_name = "{{ row.id }}"
value = "{{ len(row.id) }}"
max = "{{ items[0].id }}"
empty = "` + authored + `"
`,
			want: "max is not a number",
		},
		{
			name: "a bar whose rows are all text",
			widget: `
[[widget]]
type = "bar"
label = "Memory"
source = "{{ items }}"
row_name = "{{ row.id }}"
value = "{{ row.id }}"
max = "{{ 512 }}"
empty = "` + authored + `"
`,
			want: "no value is a number",
		},
		{
			name: "a progress whose value is text",
			widget: `
[[widget]]
type = "progress"
label = "Slots"
value = "{{ items[0].id }}"
max = "{{ 10 }}"
empty = "` + authored + `"
`,
			want: "value is not a number",
		},
		{
			name: "a progress measured against zero",
			widget: `
[[widget]]
type = "progress"
label = "Slots"
value = "{{ 8 }}"
max = "{{ len(items) - 2 }}"
empty = "` + authored + `"
`,
			want: "max is not above zero",
		},
		{
			name: "a sparkline whose points are all text",
			widget: `
[[widget]]
type = "sparkline"
label = "Load"
source = "{{ items }}"
value = "{{ row.id }}"
empty = "` + authored + `"
`,
			want: "no value is a number",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["views/dash.toml"] = view(tc.widget)
			body := get(t, newServer(t, newUpstream(t), files), "/views/dash", unlocked()).Body.String()

			if strings.Contains(body, authored) {
				t.Error("klyft told the reader the source was empty, which it was not")
			}
			if !strings.Contains(body, tc.want) {
				t.Errorf("the page does not say %q, so it says nothing at all", tc.want)
			}
		})
	}
}

// The authored sentence still belongs to the case it was written for.
func TestAnEmptySourceStillUsesTheAuthoredSentence(t *testing.T) {
	const authored = "Nothing deployed yet."

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "bar"
label = "Memory"
source = "{{ [] }}"
row_name = "{{ row.name }}"
value = "{{ row.size }}"
max = "{{ 512 }}"
empty = "` + authored + `"
`
	body := get(t, newServer(t, newUpstream(t), files), "/views/dash", unlocked()).Body.String()

	if !strings.Contains(body, authored) {
		t.Error("an empty source must show the sentence its author wrote for it")
	}
}
