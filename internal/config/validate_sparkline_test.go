package config

import "testing"

// A sparkline scales to its own data when the config says nothing. That is a
// convenience, not a ruling. Refusing min and max made it a ruling: klyft chose
// the range and the file was not allowed to disagree, which is the opposite of
// how every other klyft decision works.
//
// The same file refuses to take a bar's scale from "the largest value present"
// in as many words, on the grounds that deriving a scale is klyft deciding what
// a value is out of. Both cannot be true.
func TestASparklineMayBeToldItsRange(t *testing.T) {
	sparkline := func(extra string) string {
		return `
[[widget]]
type = "sparkline"
label = "Load"
source = "{{ [1, 2] }}"
value = "{{ row }}"
` + extra
	}

	// Neither is required. Unset, the line takes the range of its own data.
	wantNoErrors(t, widgetView(t, sparkline("")))

	wantNoErrors(t, widgetView(t, sparkline("max = \"{{ 2000 }}\"\n")))
	wantNoErrors(t, widgetView(t, sparkline("min = \"{{ 0 }}\"\n")))
	wantNoErrors(t, widgetView(t, sparkline("min = \"{{ 0 }}\"\nmax = \"{{ 2000 }}\"\n")))

	// The text trap applies to both ends.
	wantError(t, widgetView(t, sparkline("max = \"2000\"\n")), `max is the text "2000", not a number`)
	wantError(t, widgetView(t, sparkline("min = \"0\"\n")), `min is the text "0", not a number`)
}

// min belongs to the one widget whose bottom is not fixed. A proportion is
// measured from zero, so the other two have no bottom to set.
func TestOnlyASparklineTakesAMin(t *testing.T) {
	wantError(t, widgetView(t, `
[[widget]]
type = "progress"
label = "Disk"
value = "{{ 40 }}"
max = "{{ 100 }}"
min = "{{ 10 }}"
`), "sets a min, which only a sparkline reads")

	wantError(t, widgetView(t, `
[[widget]]
type = "stat"
label = "S"
value = "{{ 1 }}"
min = "{{ 0 }}"
`), "sets a min, which only a sparkline reads")
}
