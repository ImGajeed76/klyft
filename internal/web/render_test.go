package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/run"
)

// samplePage is a realistic view: two stats and a table with a badge column and
// a row button. Used both to assert on the markup and, when
// KLYFT_WRITE_PREVIEW is set, to write a file that can be opened in a browser.
func samplePage() Page {
	return Page{
		SiteTitle: "Skiff",
		Title:     "Deployments",
		Refresh:   "10s", RefreshURL: "/views/dash",
		Sidebar: []NavEntry{
			{Name: "Deployments", Icon: "server", Href: "/views/deployments", Active: true},
			{Divider: true},
			{Name: "Create VM", Icon: "plus", Href: "/klyfts/create-vm"},
		},
		Widgets: []WidgetView{
			{
				Type: "stat", Label: "Deployments", Value: "7",
				Span: 3,
			},
			{
				Type: "stat", Label: "Running", Value: "5",
				Span: 3,
			},
			{
				Type: "table", Label: "All deployments",
				Span: 12,
				Columns: []ColumnView{
					{Label: "Name"},
					{Label: "Version"},
					{Label: "Project"},
					{Label: "Status"},
					{Label: ""},
				},
				Rows: []RowView{
					deploymentRow("docs-01", "130", "atlas", "running"),
					deploymentRow("dns-01", "110", "atlas", "running"),
					deploymentRow("ci-runner", "145", "atlas", "stopped"),
					deploymentRow("web-01", "142", "atlas", "running"),
					deploymentRow("backup-target", "210", "beacon", "paused"),
				},
			},
		},
	}
}

func deploymentRow(name, version, project, status string) RowView {
	return RowView{Cells: []CellView{
		{Kind: "text", Text: name},
		{Kind: "text", Text: version, Mono: true},
		{Kind: "text", Text: project, Mono: true},
		{Kind: "badge", Text: status, BadgeClass: BadgeClassFor(config.ToneGood)},
		{
			Kind: "button", Text: "Roll back", RowName: name,
			ActionView: ActionView{
				Icon: "rotate-cw", Post: "/actions/rollback",
				Label: "Roll back", Confirm: "Roll back " + name + "?",
				ConfirmID: "confirm-" + name,
			},
		},
	}}
}

func renderSample(t *testing.T, page Page) string {
	t.Helper()

	rec := httptest.NewRecorder()
	if err := NewTemplates().Render(rec, http.StatusOK, "view", page); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d", rec.Code)
	}
	return rec.Body.String()
}

func TestTemplatesParse(t *testing.T) {
	if err := NewTemplates().Check(); err != nil {
		t.Fatalf("templates must parse at startup, not on first request: %v", err)
	}
}

// TestThemeAuthority pins the rule that a server-rendered theme is not
// overridden by the client. Getting this wrong renders a dark page and flips it
// to light a millisecond later, which is worse than either alone.
func TestThemeAuthority(t *testing.T) {
	t.Run("server knows", func(t *testing.T) {
		page := samplePage()
		page.Theme = ThemeDark

		html := renderSample(t, page)
		if !strings.Contains(html, `class="dark"`) {
			t.Error("a known theme must reach the html element")
		}
		if !strings.Contains(html, `data-theme-known="1"`) {
			t.Error("the client needs to be told the server already decided")
		}
	})

	t.Run("server does not know", func(t *testing.T) {
		html := renderSample(t, samplePage())
		if strings.Contains(html, "data-theme-known") {
			t.Error("an unknown theme must not claim to be known")
		}
		if strings.Contains(html, `<html lang="en" class=`) {
			t.Error("an unknown theme must not render a guess the client will fight")
		}
	})
}

// TestRenderView asserts on the markup that carries meaning, rather than on
// styling. These are the things that would break silently.
func TestRenderView(t *testing.T) {
	html := renderSample(t, samplePage())

	mustContain := map[string]string{
		"the site title":              "Skiff",
		"the page title":              "Deployments",
		"a stat value":                "k-stat-value",
		"the table":                   "k-table",
		"a monospace identifier cell": "k-ident",
		"the refresh indicator":       "10s",
		"a sidebar divider":           "k-nav-divider",
		"the run panel":               `id="runs"`,
		"the vendored stylesheet":     "app.css",
		"vendored htmx":               "htmx.min.js",
	}
	for what, want := range mustContain {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s (%q)", what, want)
		}
	}

	mustNotContain := map[string]string{
		"a CDN reference":  "https://unpkg.com",
		"an external font": "fonts.googleapis",
	}
	for what, bad := range mustNotContain {
		if strings.Contains(html, bad) {
			t.Errorf("found %s (%q); everything must be vendored", what, bad)
		}
	}
}

// TestActiveNavIsNotColourOnly checks the accessibility decision from the design
// pass: the current page must be marked structurally, not just tinted.
func TestActiveNavIsNotColourOnly(t *testing.T) {
	html := renderSample(t, samplePage())

	if !strings.Contains(html, `aria-current="page"`) {
		t.Error("the active nav entry needs aria-current, not just a colour")
	}
	if !strings.Contains(html, "k-nav-item-active") {
		t.Error("the active nav entry needs its own class")
	}
}

// TestRowButtonNamesItsRow is the incident case: a button that does not say
// which deployment it acts on is how the wrong one gets rolled back.
func TestRowButtonNamesItsRow(t *testing.T) {
	html := renderSample(t, samplePage())

	if !strings.Contains(html, `aria-label="Roll back web-01"`) {
		t.Error("a row button must name its row in its accessible label")
	}
	if !strings.Contains(html, `Roll back web-01?`) {
		t.Error("a mutating row button must carry its confirmation")
	}
	// The question and the button that answers it, or the row draws a trigger
	// pointing at a dialog that is not there and the action becomes unreachable.
	if !strings.Contains(html, `commandfor="confirm-web-01" command="show-modal"`) {
		t.Error("the row button does not open its confirmation")
	}
	if !strings.Contains(html, `<dialog id="confirm-web-01"`) {
		t.Error("the confirmation dialog was not rendered")
	}
	// The action moves inside the dialog, so there is exactly one of it per
	// question and none loose on the page. Counted against each other rather
	// than against the row count, which is the fixture's business.
	dialogs := strings.Count(html, ` closedby="any" class="k-confirm`)
	actions := strings.Count(html, `hx-post="/actions/rollback"`)
	if dialogs == 0 || dialogs != actions {
		t.Errorf("%d confirmations hold %d actions, want one each", dialogs, actions)
	}
}

// TestEmptyTableExplainsItself: a blank rectangle is indistinguishable from a
// load that failed.
func TestEmptyTableExplainsItself(t *testing.T) {
	page := samplePage()
	page.Widgets[2].Rows = nil
	page.Widgets[2].Empty = "No deployments yet."

	html := renderSample(t, page)

	if !strings.Contains(html, "No deployments yet.") {
		t.Error("an empty table must say why it is empty")
	}
	if !strings.Contains(html, "k-empty") {
		t.Error("an empty table must use the empty-state component")
	}
}

// A type the loader accepts and no template draws renders as "unknown", and
// nothing else notices: the config verifies, the gate stays green, and the
// mistake is found by whoever opens the page. This is the same hole
// TestEveryKlyftClassNamedInSourceIsDefinedInTheStylesheet closes for CSS,
// which is that a name in one file has to exist in another and no compiler
// checks it. Adding progress, bar and sparkline is exactly how it happened.
func TestEveryWidgetTypeHasATemplateThatDrawsIt(t *testing.T) {
	for _, kind := range config.WidgetTypes {
		page := samplePage()
		page.Widgets = []WidgetView{{Type: string(kind), Span: 4}}

		html := renderSample(t, page)

		if strings.Contains(html, "Unknown widget type") {
			t.Errorf("%q is a valid widget type but no template draws it", kind)
		}
	}
}

// TestUnknownWidgetKeepsItsWidth: a config mistake should not collapse the rest
// of the row while the author fixes it.
func TestUnknownWidgetKeepsItsWidth(t *testing.T) {
	page := samplePage()
	page.Widgets = append(page.Widgets, WidgetView{Type: "piechart", Span: 4})

	html := renderSample(t, page)

	if !strings.Contains(html, "Unknown widget type") {
		t.Error("an unknown widget type must say so")
	}
	if !strings.Contains(html, "@3xl:col-span-4") {
		t.Error("an unknown widget must still take the width it asked for")
	}
}

// A span is useless without the rule that goes with it: narrow containers
// need full-width widgets even when the viewport includes a sidebar.
func TestSpansCollapseOnNarrowScreens(t *testing.T) {
	html := renderSample(t, samplePage())

	if !strings.Contains(html, "col-span-12 @3xl:col-span-3") {
		t.Error("a spanned widget must be full width below the breakpoint")
	}
	// A span nobody set, or one out of range, is a whole row rather than a
	// sliver: the readable outcome when the config says nothing.
	if got := (WidgetView{}).SpanClass(); got != "col-span-12 @3xl:col-span-12" {
		t.Errorf("an unset span = %q, want the full width", got)
	}
	if got := (WidgetView{Span: 99}).SpanClass(); got != "col-span-12 @3xl:col-span-12" {
		t.Errorf("an out-of-range span = %q, want the full width", got)
	}
}

// TestValuesAreEscaped: config and upstream data both reach the page, and
// neither is trusted markup.
//
// The assertion is that no tag is formed, not that the payload's text is
// absent. `onerror=alert(1)` survives as inert text inside an escaped element,
// which is fine; what matters is that the angle brackets became entities so
// there is no element for the handler to attach to.
func TestValuesAreEscaped(t *testing.T) {
	page := samplePage()
	page.Widgets[0].Value = `<script>alert(1)</script>`
	page.Title = `Deployments <img src=x onerror=alert(1)>`
	page.Widgets[2].Rows[0].Cells[0].Text = `<b>bold</b>`
	page.Sidebar[0].Name = `<i>nav</i>`

	html := renderSample(t, page)

	for _, tag := range []string{
		"<script>alert(1)</script>",
		"<img src=x",
		"<b>bold</b>",
		"<i>nav</i>",
	} {
		if strings.Contains(html, tag) {
			t.Errorf("%q reached the page as markup rather than text", tag)
		}
	}

	// And confirm the escaping actually happened, so this test cannot pass by
	// the values having been dropped entirely.
	for _, escaped := range []string{
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"&lt;img src=x onerror=alert(1)&gt;",
		"&lt;b&gt;bold&lt;/b&gt;",
	} {
		if !strings.Contains(html, escaped) {
			t.Errorf("expected %q in the output; a dropped value would pass the check above for the wrong reason", escaped)
		}
	}
}

func TestBadgeClassFor(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{config.ToneGood, BadgeGood},
		{config.ToneWarn, BadgeWarn},
		{config.ToneBad, BadgeBad},
		{config.ToneNeutral, BadgeIdle},
		{"", BadgeIdle},
		{"running", BadgeIdle},
		{"Good", BadgeIdle},
	}

	for _, tt := range tests {
		if got := BadgeClassFor(tt.in); got != tt.want {
			t.Errorf("BadgeClassFor(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

// Every outcome the run panel can hold, so an outcome that quietly stops
// mapping shows up here rather than as a step that looks idle while it runs.
func TestBadgeClassForOutcome(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{string(run.OutcomeOK), BadgeGood},
		{string(run.OutcomeFailed), BadgeBad},
		{string(run.OutcomeError), BadgeBad},
		{string(run.OutcomeTimedOut), BadgeWarn},
		{string(run.OutcomeSkipped), BadgeIdle},
		{OutcomeRunning, BadgeWarn},
		{OutcomeLost, BadgeWarn},
		{OutcomePending, BadgeIdle},
		{"", BadgeIdle},
	}

	for _, tt := range tests {
		if got := BadgeClassForOutcome(tt.in); got != tt.want {
			t.Errorf("BadgeClassForOutcome(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

// The loader accepts every tone in config.Tones, so one this layer does not
// name would pass verify and then draw grey with nothing to say why. Ranging
// the list rather than a copy of it is what makes that impossible.
func TestEveryToneConfigAcceptsIsDrawn(t *testing.T) {
	for _, tone := range config.Tones {
		if !config.IsTone(tone) {
			t.Errorf("config.Tones has %q, which config.IsTone rejects", tone)
		}
		if got := BadgeClassFor(tone); got == BadgeIdle && tone != config.ToneNeutral {
			t.Errorf("tone %q draws neutral, so this layer does not know it", tone)
		}
	}
}

func TestAssetURLsAreContentHashed(t *testing.T) {
	css := AssetURL("app.css")
	if !strings.HasPrefix(css, AssetPrefix) || !strings.HasSuffix(css, "/app.css") {
		t.Fatalf("unexpected asset URL: %q", css)
	}
	// A version segment between the prefix and the name is what lets the asset
	// be cached forever and still update on a new build.
	middle := strings.TrimSuffix(strings.TrimPrefix(css, AssetPrefix), "/app.css")
	if len(middle) == 0 {
		t.Errorf("asset URL %q carries no version segment", css)
	}
}

func TestAssetHandlerServesEmbedded(t *testing.T) {
	handler := AssetHandler()

	for _, name := range []string{"app.css", "htmx.min.js"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, AssetURL(name), nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", name, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("%s: empty body", name)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Errorf("%s: expected an immutable cache header, got %q", name, cc)
		}
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, AssetPrefix+"deadbeef/nope.css", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown asset: got %d, want 404", rec.Code)
	}
}

// TestWritePreview is not an assertion. It writes the sample page to disk when
// KLYFT_WRITE_PREVIEW names a path, so the rendered result can actually be
// looked at rather than only described. Skipped in a normal run.
func TestWritePreview(t *testing.T) {
	target := os.Getenv("KLYFT_WRITE_PREVIEW")
	if target == "" {
		t.Skip("set KLYFT_WRITE_PREVIEW to a path to write a preview")
	}

	page := samplePage()
	if os.Getenv("KLYFT_PREVIEW_DARK") != "" {
		page.Theme = ThemeDark
	}

	html := renderSample(t, page)
	if err := os.WriteFile(target, []byte(html), 0o600); err != nil {
		t.Fatalf("writing preview: %v", err)
	}
	t.Logf("wrote %d bytes to %s", len(html), target)
}

// TestNoTemplateValueIsDropped renders every top-level template and fails on
// ZgotmplZ, which is html/template's marker for a value it refused to
// interpolate.
//
// This is a whole class of bug and it is invisible without a check like this.
// The escaper does not error, does not log and does not fail the render: it
// quietly substitutes the marker, the browser discards the declaration, and the
// page looks subtly wrong for as long as nobody happens to notice.
//
// Rendering rather than inspecting, because the trigger is the context a value
// lands in, not the value. The same string is fine in text and rejected inside
// a style attribute.
func TestNoTemplateValueIsDropped(t *testing.T) {
	pages := map[string]Page{
		"view":    samplePage(),
		"klyft":   klyftPage(),
		"unlock":  unlockPage(),
		"message": messagePage(),
	}

	for name, page := range pages {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if err := NewTemplates().Render(rec, http.StatusOK, name, page); err != nil {
				t.Fatalf("Render: %v", err)
			}
			if strings.Contains(rec.Body.String(), "ZgotmplZ") {
				t.Error("a value was refused by the escaper and dropped; " +
					"most likely a calc() or a URL in an attribute needing template.CSS or template.URL")
			}
		})
	}
}

func klyftPage() Page {
	p := samplePage()
	p.Widgets = nil
	p.Klyft = &KlyftView{
		ID: "create-vm", Title: "Create VM",
		Steps: []StepMarker{{Title: "Basics", Here: true}, {Title: "Review"}},
		Elements: []ElementView{
			{Kind: "text", Name: "name", Label: "Service name", Required: true, Pattern: "[a-z]+"},
			{Kind: "number", Name: "cores", Label: "Cores", Value: "2", Min: "1", Max: "8", Step: "1"},
			{Kind: "toggle", Name: "start_now", Label: "Start after creation", Value: "true"},
			{Kind: "select", Name: "project", Label: "Project", Options: []OptionView{{Value: "atlas", Label: "atlas"}}},
		},
	}
	return p
}

func unlockPage() Page {
	p := samplePage()
	p.Widgets = nil
	p.Unlock = &Unlock{Fields: []UnlockField{
		{Name: "skiff_token", Label: "Skiff API token", Help: "an API token from your account page"},
	}}
	return p
}

func messagePage() Page {
	p := samplePage()
	p.Widgets = nil
	p.Message = &Message{Title: "No such klyft", Body: "There is no klyft called nope.", Hint: "Check the sidebar."}
	return p
}

// A Delete button and a Roll back button looking identical is how the wrong deployment
// gets destroyed, so destructive has to reach the markup rather than stopping
// at the config.
func TestDestructiveButtonLooksDifferent(t *testing.T) {
	page := samplePage()
	page.Widgets[2].Rows[0].Cells[4].ButtonClass = ButtonDestructive

	html := renderSample(t, page)

	if !strings.Contains(html, "k-btn-destructive") {
		t.Error("a destructive row button must not look like a routine one")
	}
}

// Every name the markup and the script have to agree on, and what a rename in
// one of them costs.
//
// These live in different files with nothing linking them, so each is a pair
// that drifts silently: the script goes on querying an attribute nothing
// carries, finds nothing, and does nothing. No error anywhere.
var scriptHooks = []struct{ hook, breaks string }{
	{"data-forget", "Forget keeps the run history it is supposed to drop"},
	{"data-runpanel", "the panel never records that it was opened"},
	{"data-runpanel-form", "the panel posts no history, so the server answers empty and the script saves that over everything the browser remembered"},
	{"data-runpanel-history", "the merged history is never stored"},
	{"data-theme-toggle", "the theme button does nothing"},
	{"scroller", "every swap loses the reader's place"},
	{"data-scroll-top", "a new surface arrives already scrolled"},
	{"data-table-scroll", "a refreshed table loses its horizontal scroll position"},
	{"klyft:refresh", "a run started after first paint never reaches the panel, because the script asks for a redraw nothing listens for and the one-second trigger is only written once the server already knows"},
	{"data-clear-runs", "the trash button stops clearing the stored runs"},
	{"data-runs-hold", "a redraw takes an open run's details, or the clearing confirmation, away mid-sentence"},
}

// A panel with something in it. The page render carries no rows on purpose,
// since only the browser knows what it stored, so the hooks that only exist
// once there are runs are not in that markup at all.
func samplePanel() RunPanelView {
	return RunPanelView{
		Swapped: true,
		Count:   "1 run",
		Rows: []RunRowView{{
			ID:       "run-1",
			Label:    "Redeploy web",
			Outcome:  string(run.OutcomeOK),
			Elapsed:  "2s",
			Message:  "done",
			DialogID: "run-details-run-1",
			StepsID:  "run-steps-run-1",
		}},
	}
}

func TestTheMarkupAndTheScriptAgreeOnTheirHooks(t *testing.T) {
	script, err := assetFS.ReadFile("assets/app.js")
	if err != nil {
		t.Fatal(err)
	}

	page := samplePage()
	page.CanForget = true
	// The klyft screen owns data-scroll-top, and the panel's own hooks only
	// appear once it has rows, so all three renders are searched.
	markup := renderSample(t, page) +
		templateSource(t, "templates/klyft.gohtml") +
		renderPanel(t, samplePanel())

	for _, h := range scriptHooks {
		if !strings.Contains(markup, h.hook) {
			t.Errorf("no markup carries %s, so %s", h.hook, h.breaks)
		}
		if !strings.Contains(string(script), h.hook) {
			t.Errorf("app.js does not look for %s, so %s", h.hook, h.breaks)
		}
	}

	// Forget clears this key, and it is the browser's only copy.
	if !strings.Contains(string(script), "RUNS_KEY") {
		t.Error("app.js no longer names RUNS_KEY, which is what Forget removes")
	}
}

// Which dialogs hold the panel still, and which must not.
//
// The panel redraws once a second while anything runs, and a redraw replaces
// what a reader may be part way through, so the script freezes it while one of
// these is open. Marking too few loses whatever is open mid-sentence; marking
// too many stops the panel every time somebody opens the navigation.
//
// Containment answered this before and answered it wrong: the two that hold
// live in different parts of the panel.
func TestOnlyThePanelsOwnDialogsHoldItStill(t *testing.T) {
	markup := renderSample(t, samplePage()) + renderPanel(t, samplePanel())

	for _, c := range []struct {
		id, why string
		holds   bool
	}{
		{id: "runs-clear-ask", holds: true, why: "the clearing confirmation is taken away while it is being read"},
		{id: "run-details-run-1", holds: true, why: "a run's details close under the reader once a second"},
		{id: "sidebar", holds: false, why: "the panel stops refreshing whenever the navigation is open"},
		{id: "confirm-docs-01", holds: false, why: "the panel stops refreshing whenever a widget asks to confirm"},
	} {
		tag, ok := openingTag(markup, c.id)
		if !ok {
			t.Errorf("nothing renders a dialog with id %q, so this pins nothing", c.id)
			continue
		}
		if got := strings.Contains(tag, "data-runs-hold"); got != c.holds {
			t.Errorf("%s: data-runs-hold is %v, want %v, so %s", c.id, got, c.holds, c.why)
		}
	}
}

// openingTag returns the tag carrying the given id, so an attribute can be
// asked about on one element rather than on the whole page.
func openingTag(markup, id string) (string, bool) {
	at := strings.Index(markup, `id="`+id+`"`)
	if at < 0 {
		return "", false
	}
	start := strings.LastIndex(markup[:at], "<")
	end := strings.Index(markup[at:], ">")
	if start < 0 || end < 0 {
		return "", false
	}
	return markup[start : at+end], true
}

func renderPanel(t *testing.T, view RunPanelView) string {
	t.Helper()

	rec := httptest.NewRecorder()
	if err := NewTemplates().Render(rec, http.StatusOK, "runpanel-swap", view); err != nil {
		t.Fatalf("Render runpanel-swap: %v", err)
	}
	return rec.Body.String()
}

func templateSource(t *testing.T, name string) string {
	t.Helper()
	data, err := templateFS.ReadFile(name)
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(data)
}

func TestDashboardLabels(t *testing.T) {
	page := samplePage()
	action := &page.Widgets[2].Rows[0].Cells[4]
	*action = CellView{Kind: "actions", Display: "menu", MenuID: "menu-1", RowName: "docs-01", Actions: []CellView{*action}}
	page.Widgets = append(page.Widgets, WidgetView{
		Type: "sparkline", DOMID: "w3", Unit: "MB",
		Spark: Sparkline([]SparkDatum{{Value: 10}, {Value: 90}, {Value: 35}}, nil, nil),
	})
	html := renderSample(t, page)
	for _, want := range []string{
		`popovertarget="menu-1"`, `aria-haspopup="menu"`, `aria-label="Actions docs-01"`,
		`id="menu-1" popover role="menu"`, `role="menuitem"`,
		`id="menu-1-title">Actions for docs-01</`,
		"Latest", "Scale min 10MB", "Scale max 90MB",
		`id="spark-w3-0"`, `id="spark-w3-1"`, `id="spark-w3-2"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	_, menu, _ := strings.Cut(html, `id="menu-1" popover`)
	_, after, _ := strings.Cut(menu, `</div>`)
	if !strings.Contains(after, `<dialog id="confirm-docs-01"`) {
		t.Error("a question must remain usable after its menu closes")
	}
}

func TestViewActionClicksDoNotQueue(t *testing.T) {
	page := samplePage()
	rows := page.Widgets[2].Rows[:2]
	page.Widgets[2].Rows = rows
	button := &rows[0].Cells[4]
	button.ActionView = ActionView{Label: "Start", Post: "/actions/start"}
	page.Widgets = append(page.Widgets, WidgetView{Type: "button", ActionView: button.ActionView})
	rows[0].Cells = append(rows[0].Cells, CellView{
		Kind: "actions", Display: "menu", MenuID: "options", Actions: []CellView{*button},
	})
	markup := renderSample(t, page)
	buttons := strings.Split(markup, `hx-post="/actions/`)[1:]
	if len(buttons) != 4 {
		t.Fatalf("want a widget, a row, a menu item and a confirmation, got %d actions", len(buttons))
	}
	for _, b := range buttons {
		tag, _, _ := strings.Cut(b, ">")
		if !strings.Contains(tag, `hx-trigger="click queue:none"`) {
			t.Errorf("another click can queue a duplicate POST for %s", tag)
		}
	}
}
