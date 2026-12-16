package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestViewPreservesLargeJSONIntegers(t *testing.T) {
	for _, tc := range []struct{ larger, smaller string }{
		{"9007199254740993", "9007199254740992"},
		{"18446744073709551615", "18446744073709551614"},
	} {
		t.Run(tc.larger, func(t *testing.T) {
			checkJSONRows(t, tc.larger, tc.smaller)
		})
	}
}

func TestUnsignedOptionKeyRoundTrip(t *testing.T) {
	const id = "18446744073709551615"
	for _, tc := range []struct{ name, options, output string }{
		{"scalar", `options="{{ map(items, .id) }}"`, "{{ target }}"},
		{"object", `options="{{ items }}"
option_key="{{ option.id }}"`, "{{ target.id }}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstreamWith(t, `{"data":[{"id":1},{"id":`+id+`}]}`)
			files := fixture()
			files["forms/pick.toml"] = `
[[request]]
use="read"
[[element]]
type="select"
name="target"
required=true
` + tc.options + `
[output]
target="` + tc.output + `"
`
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			body := get(t, s, path, unlocked()).Body.String()
			if !strings.Contains(body, `<option value="1"`) || !strings.Contains(body, `<option value="`+id+`"`) {
				t.Fatal("expected both small and unsigned option keys")
			}
			values := url.Values{"s0_target": {id}}
			carryDisplay(body, values)
			nextStep(t, s, path, values, unlocked())
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/touch/" + id}) {
				t.Errorf("submitted the wrong option: %v", got)
			}
		})
	}
}

func checkJSONRows(t *testing.T, larger, smaller string) {
	t.Helper()
	up := newUpstreamWith(t, `[{"n":`+larger+`,"name":"larger"},{"n":`+smaller+`,"name":"smaller"}]`)
	files := fixture()
	files["requests/read.toml"] = `
[send]
path="/list"
[output]
rows="{{ response }}"
`
	files["views/dash.toml"] = `
[[request]]
use="read"

[[widget]]
type="table"
source="{{ filter(rows, .n > 0) }}"
page_size=1
[[widget.column]]
label="Name"
value="{{ row.name }}"
sort_by="{{ row.n }}"
[[widget.column]]
type="button"
label="Open"
[widget.column.send]
path="/items/{{ row.n }}"
`
	s := newServer(t, up, files)
	body := post(t, s, "/views/dash", url.Values{"_sort": {"w0.0"}}, unlocked()).Body.String()
	if !strings.Contains(body, "smaller") || strings.Contains(body, "larger") {
		t.Error("the smaller number should sort onto the first page")
	}

	// The unsorted dashboard's first row holds the ID that float64 rounds.
	awaitRun(t, s, startDashboardAction(t, s))
	if calls := up.calls(); !slices.Equal(calls, []string{"/list", "/list", "/items/" + larger}) {
		t.Errorf("the row action lost its ID: %v", calls)
	}
}
