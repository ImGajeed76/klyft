package server

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strconv"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// handleView renders one view.
func (s *Server) handleView(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	view, ok := s.conf().View[id]
	if !ok {
		s.renderMessage(w, r, http.StatusNotFound, "No such view",
			"There is no view called "+id+".",
			"Check the sidebar entry in klyft.toml, or the file name under views/.")
		return
	}

	if !s.hasCredentials(r) {
		http.Redirect(w, r, "/unlock", http.StatusSeeOther)
		return
	}

	page := s.page(r, viewTitle(view), "/views/"+id)
	if d := view.Refresh.Duration(); d > 0 {
		page.Refresh = view.Refresh.String()
		// Milliseconds rather than the config's own spelling, because htmx parses
		// only its own duration syntax and "1m30s" is not one of its. Whole
		// seconds would drop the remainder and reach "every 0s", which htmx reads
		// as no trigger at all; load refuses anything under a millisecond, so
		// this cannot.
		page.RefreshEvery = strconv.FormatInt(d.Milliseconds(), 10)
		page.RefreshURL = "/views/" + id
	}

	scope, failures := s.runViewChain(r.Context(), view, s.credentials(r))
	page.Widgets = s.buildWidgets(view, scope)

	// A failed request leaves its outputs unset, so widgets downstream render
	// empty. Saying so at the top is what stops a reader concluding the data is
	// genuinely empty when the upstream is simply down.
	if len(failures) > 0 {
		page.Notice = &web.Notice{
			Text: failures[0],
			More: len(failures) - 1,
		}
	}

	if err := s.tmpl.Render(w, http.StatusOK, "view", page); err != nil {
		s.log.Error("rendering view", "view", id, "error", err)
	}
}

func viewTitle(v *config.View) string {
	if v.Title != "" {
		return v.Title
	}
	return v.ID
}

// runViewChain executes a view's request blocks in document order.
//
// Blocks only affect what comes below them, so this is a single pass with no
// invalidation logic: each request's outputs are merged into the scope the next
// block sees.
func (s *Server) runViewChain(
	ctx context.Context, view *config.View, creds map[string]string,
) (eval.Scope, []string) {
	scope := eval.Scope{}
	var failures []string

	exec := s.executorFor(creds)

	for _, ref := range view.Blocks {
		if ref.Kind != config.BlockRequest || ref.Index >= len(view.Request) {
			continue
		}
		call := &view.Request[ref.Index]

		res := s.runBlock(ctx, exec, call, scope)
		if res == nil {
			continue
		}
		switch res.Outcome {
		case run.OutcomeOK:
			// Outputs are already merged.
		case run.OutcomeSkipped:
			// Deliberate, so nothing to report.
		case run.OutcomeFailed, run.OutcomeError, run.OutcomeTimedOut:
			failures = append(failures, call.Use+": "+res.Message)
			s.log.Warn("view request failed",
				"view", view.ID, "request", call.Use,
				"outcome", string(res.Outcome), "message", res.Message)
		}
	}
	return scope, failures
}

func (s *Server) lookupRequest(id string) *config.Request { return s.conf().Request[id] }

// executorFor builds an executor for one visitor's credentials.
func (s *Server) executorFor(creds map[string]string) *run.Executor {
	exec := run.NewExecutor(&s.conf().Global, s.exprCache(), creds, s.lookupRequest)
	exec.Warn = s.log.Warn
	return exec
}

// runBlock runs one request block from a chain that draws a page, merging what
// it produced into the scope the blocks below will see.
//
// Every block the config wrote runs. klyft cannot tell a read from a write: a
// GET deletes things in plenty of APIs, and the method is the only signal it
// has. A block on a page that redraws is one the author put there.
//
// Returns nil when the block did not run: unknown, or disabled.
func (s *Server) runBlock(
	ctx context.Context, exec *run.Executor, call *config.UseRef, scope eval.Scope,
) *run.Result {
	target, ok := s.conf().Request[call.Use]
	if !ok || s.callDisabled(call, scope) {
		return nil
	}

	res := exec.Do(ctx, target, call.Input, scope)
	// Unconditional because a request only declares outputs once it has
	// succeeded; anything else leaves them empty.
	maps.Copy(scope, res.Outputs)
	return res
}

// callDisabled reports whether a call site turned itself off. Separate from the
// request file's own `disabled`: the same request is often wanted in one place
// and not in another.
func (s *Server) callDisabled(call *config.UseRef, scope eval.Scope) bool {
	return s.off(call.Disabled, scope, "call site disabled", call.Use)
}

// buildWidgets evaluates each widget against the scope the chain produced.
//
// Evaluation happens here rather than in a template, so a config author's
// expression cannot fail a render halfway through and a template cannot quietly
// skip one.
func (s *Server) buildWidgets(view *config.View, scope eval.Scope) []web.WidgetView {
	out := make([]web.WidgetView, 0, len(view.Widget))

	for _, ref := range view.Blocks {
		if ref.Kind != config.BlockWidget || ref.Index >= len(view.Widget) {
			continue
		}
		w := &view.Widget[ref.Index]

		if !s.shown(w.Visible, scope, "widget visible", view.ID) {
			continue
		}

		widget := s.buildWidget(view, w, scope)
		widget.DOMID = fmt.Sprintf("w%d", ref.Index)
		out = append(out, widget)
	}
	return out
}

func (s *Server) buildWidget(view *config.View, w *config.Widget, scope eval.Scope) web.WidgetView {
	out := web.WidgetView{
		Type:       string(w.Type),
		Label:      w.Label,
		Span:       w.SpanOrDefault(),
		MaxHeight:  w.MaxHeight,
		Empty:      s.text(w.Empty, scope),
		ActionView: s.actionView(w.Action, w.Label, scope),
	}

	if !w.Value.IsZero() {
		out.Value = s.render(string(w.Value), scope)
	}
	if w.Type == config.WidgetBadge {
		out.BadgeClass = web.BadgeClassFor(s.render(string(w.Tone), scope))
	}
	out.Disabled = s.off(w.Disabled, scope, "widget disabled", view.ID)

	switch w.Type {
	case config.WidgetTable:
		out.Columns, out.Rows = s.buildTable(view, w, scope)
	case config.WidgetProgress:
		s.buildProgress(view, w, scope, &out)
	case config.WidgetBar:
		s.buildBars(view, w, scope, &out)
	case config.WidgetSparkline:
		points, skipped := s.series(view, w, scope)
		out.Spark = web.Sparkline(points,
			s.bound(view, "sparkline min", w.Min, scope),
			s.bound(view, "sparkline max", w.Max, scope))
		if out.Spark == nil && skipped > 0 {
			out.Problem = problemNoValues
		}
	default:
		// stat, text, badge and button are drawn from the fields already set
		// above and need nothing built for them.
	}
	return out
}

// buildProgress measures one value against the scale the config declared.
//
// A number klyft cannot read leaves no fill and no value, and says which one it
// was. It does not fall back to the author's `empty` sentence: that sentence
// describes a source with nothing in it, which is a different thing.
func (s *Server) buildProgress(
	view *config.View, w *config.Widget, scope eval.Scope, out *web.WidgetView,
) {
	value, okValue := s.number(view, "progress value", w.Value, scope)
	scale, okMax := s.number(view, "progress max", w.Max, scope)
	switch {
	case !okValue:
		out.Problem, out.Value = problemValue, ""
		return
	case !okMax:
		out.Problem, out.Value = problemMax, ""
		return
	case scale <= 0:
		// A scale of zero or less has no proportion to give. Drawing 0% would
		// state an answer to a question that has none.
		out.Problem, out.Value = problemMaxZero, ""
		return
	}
	track := web.Track(value, scale, s.render(string(w.Tone), scope), w.Label)
	out.Track = &track
}

// buildBars measures every item of a source against one scale.
//
// The scale is evaluated once against the view rather than per row, so the rows
// are comparable to each other, which is the only reason to draw them together.
func (s *Server) buildBars(
	view *config.View, w *config.Widget, scope eval.Scope, out *web.WidgetView,
) {
	scale, ok := s.number(view, "bar max", w.Max, scope)
	switch {
	case !ok:
		out.Problem = problemMax
		return
	case scale <= 0:
		out.Problem = problemMaxZero
		return
	}

	items := s.items(view, w, scope)
	bars := make([]web.BarView, 0, len(items))
	skipped := 0
	for i, item := range items {
		rowScope := rowScopeOf(scope, item, i)
		value, isNumber := s.number(view, "bar value", w.Value, rowScope)
		if !isNumber {
			skipped++
			continue
		}
		label := s.render(string(w.RowName), rowScope)
		bars = append(bars, web.BarView{
			Label: label,
			Value: s.render(string(w.Value), rowScope),
			Track: web.Track(value, scale, s.render(string(w.Tone), rowScope), label),
		})
	}

	// A source with items in it, none of which measured, is not an empty
	// source. Saying "nothing is deployed" above a table listing four services
	// is klyft describing a state that did not happen.
	if len(bars) == 0 && skipped > 0 {
		out.Problem = problemNoValues
		return
	}
	out.Bars = bars
}

// series is a sparkline's points, skipping any item whose value is not a
// number rather than dropping the whole line for one bad reading. The count of
// what it skipped is how the caller tells a bad series from an empty one.
func (s *Server) series(
	view *config.View, w *config.Widget, scope eval.Scope,
) (points []web.SparkDatum, skipped int) {
	items := s.items(view, w, scope)
	points = make([]web.SparkDatum, 0, len(items))
	for i, item := range items {
		rowScope := rowScopeOf(scope, item, i)
		v, ok := s.number(view, "sparkline value", w.Value, rowScope)
		if !ok {
			skipped++
			continue
		}
		points = append(points, web.SparkDatum{Value: v, Label: s.render(string(w.RowName), rowScope)})
	}
	return points, skipped
}

// items evaluates a widget's source into the list it iterates.
func (s *Server) items(view *config.View, w *config.Widget, scope eval.Scope) []any {
	source, err := s.exprCache().Eval(string(w.Source), scope)
	if err != nil {
		s.log.Warn("widget source", "view", view.ID, "type", w.Type, "error", err)
		return nil
	}
	items, _ := eval.List(source)
	return items
}

// What a quantity widget says when klyft, rather than the data, is the reason
// it drew nothing. Written once so the three widgets cannot word it three ways.
const (
	problemValue    = "value is not a number"
	problemMax      = "max is not a number"
	problemMaxZero  = "max is not above zero"
	problemNoValues = "no value is a number"
)

// bound evaluates one end of a declared scale, or answers nil when the config
// declared none. A bound that will not evaluate is also nil: the line then
// scales to its own data, which is what an undeclared bound does.
func (s *Server) bound(
	view *config.View, where string, e config.Expr, scope eval.Scope,
) *float64 {
	if e.IsZero() {
		return nil
	}
	value, ok := s.number(view, where, e, scope)
	if !ok {
		return nil
	}
	return &value
}

// number evaluates one expression as a number, warning rather than failing the
// page when it is not one. A widget that cannot measure draws its empty state.
func (s *Server) number(
	view *config.View, where string, e config.Expr, scope eval.Scope,
) (float64, bool) {
	v, err := s.exprCache().Eval(string(e), scope)
	if err != nil {
		s.log.Warn(where, "view", view.ID, "error", err)
		return 0, false
	}
	out, ok := eval.Number(v)
	if !ok {
		s.log.Warn(where+" is not a number", "view", view.ID, "value", eval.Stringify(v))
	}
	return out, ok
}

// actionView renders everything a button needs except whether it is disabled,
// which a widget and a column each declare in their own right.
func (s *Server) actionView(a config.Action, label string, scope eval.Scope) web.ActionView {
	out := web.ActionView{
		Icon:        a.Icon,
		Label:       label,
		ButtonClass: web.ButtonClassFor(a.Style),
		Confirm:     s.confirmText(a, scope),
	}
	// Whether the config declared one, not whether it rendered. The two differ
	// only when klyft could not word the question, and that is exactly when the
	// button must still ask rather than quietly become a plain one.
	if !a.Confirm.IsZero() {
		out.ConfirmID = s.nextElementID("confirm")
	}
	switch {
	case a.Klyft != "":
		out.Href = withInputs("/klyfts/"+a.Klyft, a.Input, scope, s)
	case a.Request != "":
		out.Post = withInputs("/actions/"+a.Request, a.Input, scope, s)
	}
	return out
}

// buildTable evaluates a table's source into rows.
//
// Row fields go into scope directly as well as under `row`, which is what lets
// a request declared for a form be reused from a table row without knowing it
// is in one.
func (s *Server) buildTable(
	view *config.View, w *config.Widget, scope eval.Scope,
) ([]web.ColumnView, []web.RowView) {
	// Once per table, not per row: a column is either there or it is not, and a
	// header with cells under only some rows would not line up.
	shown := make([]bool, len(w.Column))
	columns := make([]web.ColumnView, 0, len(w.Column))
	for i := range w.Column {
		c := &w.Column[i]
		if !s.shown(c.Visible, scope, "column visible", view.ID) {
			continue
		}
		shown[i] = true

		// A button column's label is the button's text, not a heading. Repeating
		// it above the column would read as a data heading for something that
		// is not data.
		if c.Type == config.WidgetButton {
			columns = append(columns, web.ColumnView{})
			continue
		}
		columns = append(columns, web.ColumnView{Label: c.Label})
	}

	source, err := s.exprCache().Eval(string(w.Source), scope)
	if err != nil {
		s.log.Warn("table source", "view", view.ID, "error", err)
		return columns, nil
	}

	items, ok := eval.List(source)
	if !ok {
		return columns, nil
	}

	rows := make([]web.RowView, 0, len(items))
	for i, item := range items {
		rows = append(rows, web.RowView{Cells: s.buildCells(w, item, i, scope, shown)})
	}
	return columns, rows
}

func (s *Server) buildCells(
	w *config.Widget, item any, index int, parent eval.Scope, shown []bool,
) []web.CellView {
	rowScope := rowScopeOf(parent, item, index)

	// Once per row, not per column: every button in a row names the same row.
	rowName := s.render(string(w.RowName), rowScope)

	cells := make([]web.CellView, 0, len(w.Column))
	for i := range w.Column {
		if !shown[i] {
			continue
		}
		cells = append(cells, s.buildCell(&w.Column[i], rowScope, rowName))
	}
	return cells
}

// rowScopeOf is what one item of a source looks like to an expression.
//
// One place, because a table row and a bar row are the same promise to a config
// author: `row`, `index`, and the item's own fields spelled bare so a request
// wired for a form works unchanged. A second copy would drift from the first.
//
// An item that is not an object, a list of plain strings, contributes no
// fields; it is still reachable as `row`.
func rowScopeOf(parent eval.Scope, item any, index int) eval.Scope {
	out := make(eval.Scope, len(parent)+8)
	maps.Copy(out, parent)
	out[config.BuiltinRow] = item
	out[config.BuiltinIndex] = index

	if fields, isObject := item.(map[string]any); isObject {
		maps.Copy(out, fields)
	}
	return out
}

func (s *Server) buildCell(c *config.Column, rowScope eval.Scope, rowName string) web.CellView {
	cell := web.CellView{Kind: string(config.WidgetText), Text: s.render(string(c.Value), rowScope)}

	switch c.Type {
	case config.WidgetBadge:
		cell.Kind = string(config.WidgetBadge)
		cell.BadgeClass = web.BadgeClassFor(s.render(string(c.Tone), rowScope))

	case config.WidgetButton:
		cell.Kind = string(config.WidgetButton)
		cell.Text = c.Label
		cell.RowName = rowName
		cell.ActionView = s.actionView(c.Action, c.Label, rowScope)

	case config.WidgetStat, config.WidgetTable, config.WidgetText:
		// Rendered as text.
	default:
		// An unset type is the common case and means text.
	}

	cell.Disabled = s.off(c.Disabled, rowScope, "column disabled", c.Label)
	cell.Mono = c.Mono
	return cell
}

// confirmText renders the question a button asks before it fires.
//
// A question klyft was not given is not asked. `style` says how to draw a
// button, not what pressing it does, and inventing a sentence from it puts
// words on the screen that appear in no file.
// confirmText renders the question a button asks before it fires.
//
// A declared confirm is never dropped. It used to be: the render swallowed its
// error and returned empty, and an empty question drew a button with no
// question at all. That failed per row. A table where the API omitted one
// field on one item drew nine guarded buttons and one that deleted on a single
// click, with nothing on screen telling them apart, and `verify` could not
// catch it because row fields are values that arrive at run time.
//
// So the question degrades instead. First as written; then with `undefined`
// standing in for whatever was missing, which still names the row and the
// action; and failing that the expression's own source, which is at least
// something the reader can go and look up. Every one of those asks.
func (s *Server) confirmText(a config.Action, scope eval.Scope) string {
	if a.Confirm.IsZero() {
		return ""
	}
	if text := s.text(a.Confirm, scope); text != "" {
		return text
	}
	if !a.Confirm.IsExpr() {
		return ""
	}
	src := string(a.Confirm.Expr)
	if text := s.renderUndefined(src, scope); text != "" {
		return text
	}
	return src
}

// undefinedValue is what stands in for a name the row did not carry. Spelled
// out rather than left blank, because "owned by undefined" says a value is
// missing and "owned by " reads like the value is empty.
const undefinedValue = "undefined"

// renderUndefined retries an expression with its missing names filled in.
//
// Only the names it reads, and only those the scope does not already hold, so
// nothing that did resolve is disturbed. A name reached through a member access
// is not covered, since the dependency is the root: the caller falls back again
// when this comes out empty.
func (s *Server) renderUndefined(src string, scope eval.Scope) string {
	t, err := s.exprCache().Get(src)
	if err != nil {
		return ""
	}

	filled := make(eval.Scope, len(scope)+len(t.Deps()))
	maps.Copy(filled, scope)
	for _, dep := range t.Deps() {
		if v, ok := filled[dep]; !ok || v == nil {
			filled[dep] = undefinedValue
		}
	}

	out, err := s.exprCache().EvalString(src, filled)
	if err != nil {
		return ""
	}
	return out
}

// render evaluates an expression to display text, swallowing errors.
//
// A widget whose expression fails renders empty rather than failing the page.
// The chain always runs end to end, and one broken expression should not cost a
// reader the rest of their dashboard.
func (s *Server) render(src string, scope eval.Scope) string {
	if src == "" {
		return ""
	}
	out, err := s.exprCache().EvalString(src, scope)
	if err != nil {
		s.log.Warn("evaluating expression", "expr", src, "error", err)
		return ""
	}
	return out
}

// text renders a config Value, which may be a literal or an expression.
func (s *Server) text(v config.Value, scope eval.Scope) string {
	if !v.IsExpr() {
		return eval.Stringify(v.Literal)
	}
	return s.render(string(v.Expr), scope)
}
