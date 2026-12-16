package config

import "testing"

func widgetView(t *testing.T, widget string) Diagnostics {
	t.Helper()
	return loadAndValidate(t, map[string]string{
		"klyft.toml":   minimalGlobal,
		"views/v.toml": "title = \"V\"\n\n" + widget,
	})
}

// Each of these verified clean and then drew nothing, or drew something klyft
// had no basis for. A line that does nothing has to fail at load: the browser
// is the wrong place to find out, and none of them said anything there either.
func TestAWidgetFieldThatWouldDoNothingFailsAtLoad(t *testing.T) {
	// max is an expression. Written as plain text it stays text, eval.Number
	// refuses a string, and the widget draws its empty state with one line on
	// stderr. `max = "100"` is the natural thing to type.
	wantError(t, widgetView(t, `
[[widget]]
type = "progress"
label = "Slots"
value = "{{ 8 }}"
max = "100"
`), `max is the text "100", not a number`)

	// The same for a string an expression produced.
	wantError(t, widgetView(t, `
[[widget]]
type = "progress"
label = "Slots"
value = "{{ 8 }}"
max = "{{ 'lots' }}"
`), "not a number")

	// A number written as an expression is the correct form and stays legal.
	wantNoErrors(t, widgetView(t, `
[[widget]]
type = "progress"
label = "Slots"
value = "{{ 8 }}"
max = "{{ 100 }}"
`))

	// source was required on the types that iterate and refused on none of the
	// others, so a stat carried one and ignored it.
	wantError(t, widgetView(t, `
[[widget]]
type = "stat"
label = "Stray"
value = "{{ 1 }}"
source = "{{ [1, 2] }}"
`), "sets a source, which only a bar, sparkline or table reads")
}

// A column borrows the widget type names, and three of them have no cell-sized
// rendering. Before this, a column claiming one drew its value as plain text
// and both of its lines did nothing.
func TestAColumnOnlyClaimsATypeACellCanDraw(t *testing.T) {
	table := func(column string) string {
		return "[[widget]]\ntype = \"table\"\nsource = \"{{ [] }}\"\n\n  [[widget.column]]\n" + column
	}

	for _, kind := range []string{"stat", "bar", "sparkline"} {
		wantError(t, widgetView(t, table(
			"  label = \"C\"\n  type = \""+kind+"\"\n  value = \"{{ row }}\"\n")),
			"has unknown type "+`"`+kind+`"`)
	}

	// The types a cell does draw stay legal.
	for _, kind := range []string{"text", "badge"} {
		wantNoErrors(t, widgetView(t, table(
			"  label = \"C\"\n  type = \""+kind+"\"\n  value = \"{{ row }}\"\n")))
	}

	// A link does not draw a tone. Only suggest types a cell can draw.
	wantError(t, widgetView(t, table(
		"  type = 'link'\n  href = '/details'\n  label = \"C\"\n  value = \"{{ row }}\"\n  tone = \"{{ 'good' }}\"\n")),
		"sets a tone, which only a badge, progress or text reads")
}

func TestDisabledOnlyAppliesToButtons(t *testing.T) {
	const widget = "[[widget]]\n"
	const column = widget + "type='table'\nsource=[{id='one'}]\n[[widget.column]]\n"
	const link = "type='link'\nvalue='Open'\nhref='/open'\n"
	const disabled = "disabled='{{ true }}'\n"
	for _, tc := range []struct{ name, source string }{
		{"link widget", widget + link},
		{"link column", column + link},
		{"text widget", widget + "type='text'\nvalue='Text'\n"},
		{"default column", column + "value='{{ row.id }}'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, widgetView(t, tc.source+disabled), "sets disabled but is not a button")
		})
	}
	const button = "type='button'\nlabel='Open'\n" + disabled
	wantNoErrors(t, widgetView(t, widget+button+"[widget.send]\npath='/open'"))
	wantNoErrors(t, widgetView(t, column+button+"[widget.column.send]\npath='/open'"))
}
