package web

import (
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/run"
)

func TestRunDetailsPairTitleAndOutcome(t *testing.T) {
	panel := samplePanel()
	row := &panel.Rows[0]
	row.IsKlyft, row.Expanded, row.DialogID = true, true, ""
	row.Steps = []RunStepRowView{
		{Label: "Deploy worker to staging", Titled: true, DialogID: "deploy-step", Outcome: "ok", Elapsed: "4.304s"},
		{Label: "run-migrations", Outcome: "ok", Elapsed: "4.305s"},
	}
	html := renderPanel(t, panel)
	_, tail, found := strings.Cut(html, `<dialog id="deploy-step"`)
	dialog, _, _ := strings.Cut(tail, "</dialog>")
	if !found || !strings.Contains(dialog, ">Deploy worker to staging</h2>") || !strings.Contains(dialog, ">ok<") {
		t.Error("step dialog needs a visible heading and status")
	}
	if strings.Index(dialog, ">ok<") < strings.Index(dialog, "</h2>") {
		t.Error("the status precedes the dialog title, offsetting it from the details")
	}
	for _, want := range []string{`name="open" value="run-1" checked`, "4.304s", "4.305s"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in expanded panel", want)
		}
	}
}

func TestResultDistinguishesHomeAndRepeatAndNamesSteps(t *testing.T) {
	page := klyftPage()
	page.Klyft.IsResult = true
	page.Klyft.RepeatHref = "/klyfts/create-vm"
	page.Klyft.RunSteps = []RunStepView{
		{Request: "deploy", Title: "Deploy worker to staging", Outcome: "ok"},
		{Request: "run-migrations", Outcome: "skipped"},
	}
	body := renderSample(t, page)
	for _, want := range []string{`href="/"`, ">Home<", ">Run another<", "Deploy worker to staging", "run-migrations"} {
		if !strings.Contains(body, want) {
			t.Errorf("result missing %q", want)
		}
	}
	_, tail, found := strings.Cut(body, "<summary")
	summary, _, _ := strings.Cut(tail, "</summary>")
	if !found || !strings.Contains(summary, "What ran") || !strings.Contains(summary, string(Icon("chevron-right", 14))) {
		t.Error("result disclosure should use the Runs indicator")
	}
}

func TestDoneLeadsWithResultsAndNamesTheHistoryLink(t *testing.T) {
	page := klyftPage()
	page.Klyft.Running = true
	const heading = `id="run-heading" tabindex="-1"`
	if !strings.Contains(renderSample(t, page), heading) {
		t.Error("Run needs a focus target before the first poll")
	}
	page.Klyft.RunDone = true
	page.Klyft.ResultHref = "/klyfts/deploy/run/1/result"
	page.Klyft.RepeatHref = "/klyfts/deploy"
	html := renderSample(t, page)
	if !strings.Contains(html, heading) {
		t.Error("Done needs the same focus target as Running")
	}
	results, repeat, home := strings.Index(html, ">See results<"), strings.Index(html, ">Run another<"), strings.Index(html, ">Home<")
	if results < 0 || repeat < results || home < repeat {
		t.Error("the phone action stack should lead with results and end with Home")
	}
	panel := samplePanel()
	panel.Rows[0].ResultHref = page.Klyft.ResultHref
	html = renderPanel(t, panel)
	_, link, found := strings.Cut(html, `href="`+page.Klyft.ResultHref+`"`)
	link, _, _ = strings.Cut(link, "</a>")
	if !found || !strings.Contains(link, ">Results<") || strings.Contains(link, "sm:hidden") {
		t.Error("the history link needs a visible destination at every width")
	}
}

func TestEmptyRunsIsAStatusOutsideTheDisclosure(t *testing.T) {
	page := klyftPage()
	page.Runs.Count = "none yet"
	page.RunsOpen = true
	body := renderSample(t, page)
	_, tail, _ := strings.Cut(body, `id="runs"`)
	panel, after, _ := strings.Cut(tail, "</details>")
	if !strings.Contains(after, ">none yet<") || strings.Contains(panel, ">none yet<") {
		t.Error("without rows, the status should be visible outside the disclosure")
	}
	if !strings.Contains(panel, "open data-runpanel") || !strings.Contains(panel, "data-runpanel-form") {
		t.Error("empty state must preserve expansion and the form for loading history")
	}
}

func TestFieldErrorKeepsTheHintAndItsAccessibleDescription(t *testing.T) {
	page := klyftPage()
	field := &page.Klyft.Elements[3]
	field.Field = "project"
	field.Help = "Environments differ per project"
	field.HasMessages = true
	field.RequiredMessage = "Pick a project"
	before := renderSample(t, page)
	if !strings.Contains(before, `aria-describedby="h-project"`) {
		t.Error("before validation the hint alone should describe the field")
	}
	if strings.Contains(before, `id="m-project"`) {
		t.Error("an error that has not happened should not take up space")
	}
	field.Message = field.RequiredMessage
	field.Invalid = true
	body := renderSample(t, page)
	for _, want := range []string{field.Help, field.Message, `aria-describedby="h-project m-project"`, `aria-invalid="true"`} {
		if !strings.Contains(body, want) {
			t.Errorf("invalid field missing %q", want)
		}
	}
}

func TestResultStepsOpenOnlyRecordedDetails(t *testing.T) {
	page := klyftPage()
	page.Klyft.IsResult = true
	page.Klyft.RunSteps = []RunStepView{
		{Request: "deploy", Title: "Deploy worker", Details: []run.Detail{{Name: "Project", Value: "Atlas"}}},
		{Request: "migrate", Title: "Migrate worker"},
		{Request: "check", Message: "Still starting"},
	}
	html := renderSample(t, page)
	_, steps, _ := strings.Cut(html, "What ran")
	steps, _, _ = strings.Cut(steps, "</details>")
	if strings.Count(steps, `command="show-modal"`) != 2 || strings.Count(steps, "<dialog ") != 2 {
		t.Fatal("expected a details dialog for the recorded pair and message only")
	}
	for id, want := range map[string]string{
		"result-step-0": "Atlas",
		"result-step-2": "Still starting",
	} {
		_, dialog, found := strings.Cut(steps, `<dialog id="`+id+`"`)
		dialog, _, _ = strings.Cut(dialog, "</dialog>")
		if !found || !strings.Contains(dialog, want) || !strings.Contains(steps, `commandfor="`+id+`" command="show-modal"`) {
			t.Errorf("missing details or trigger for %q", want)
		}
		if strings.Contains(dialog, "data-runs-hold") {
			t.Error("reading a result should not pause updates to the independent Runs panel")
		}
	}
}

func TestNavigationControls(t *testing.T) {
	html := renderSample(t, samplePage())
	_, rest, _ := strings.Cut(html, "data-refresh")
	action, after, found := strings.Cut(rest, "</button>")
	if !found || !strings.Contains(action, "Refresh") || !strings.Contains(after, "Every 10s") {
		t.Error("the interval should sit outside the manual refresh button")
	}
	if !strings.Contains(html, `popovertarget="sidebar" popovertargetaction="hide"`) {
		t.Error("the drawer should have a visible close control")
	}
}

func TestTableKeepsColumnHeadersAtAllWidths(t *testing.T) {
	html := renderSample(t, samplePage())
	if strings.Contains(html, "stack-rows") || strings.Contains(html, "k-cell-label") {
		t.Error("mobile tables should keep their headers instead of repeating them for every row")
	}
	if strings.Contains(html, "Scroll horizontally") {
		t.Error("the scroll affordance should not take a separate row")
	}
}

func TestInlineActionsKeepTheirConfiguredTarget(t *testing.T) {
	page := samplePage()
	action := &page.Widgets[2].Rows[0].Cells[4]
	*action = CellView{Kind: "actions", RowName: "worker in staging", Actions: []CellView{*action}}
	html := renderSample(t, page)
	if !strings.Contains(html, ">worker in staging</span>") {
		t.Error("inline actions need visible row context when identifying columns scroll away")
	}
}
