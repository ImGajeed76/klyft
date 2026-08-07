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
		// Seconds rather than the config's own spelling: htmx parses its own
		// duration syntax, and "1m30s" is not one of its.
		page.RefreshEvery = strconv.Itoa(int(d.Seconds()))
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

	exec := run.NewExecutor(&s.conf().Global, s.exprCache(), creds, s.lookupRequest)

	for _, ref := range view.Blocks {
		if ref.Kind != config.BlockRequest || ref.Index >= len(view.Request) {
			continue
		}
		call := &view.Request[ref.Index]

		res := s.runReadBlock(ctx, exec, call, scope)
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
	return run.NewExecutor(&s.conf().Global, s.exprCache(), creds, s.lookupRequest)
}

// runReadBlock runs one request block from a chain that draws a page, merging
// what it produced into the scope the blocks below will see.
//
// The read-only test lives here rather than at each call site because it is the
// rule that keeps writes out of anything a GET renders, and three chains draw:
// a view, a form, and a klyft between its steps. Written out three times, a
// fourth chain has to remember it. A form and a klyft refuse a write at load,
// so there this is the second guard; a view only warns, because a view is the
// one chain anything can trigger and it has to refuse writes itself.
//
// Returns nil when the block did not run, which is not a failure: a disabled
// call site and a request that is not a read both mean the config asked for
// nothing here.
func (s *Server) runReadBlock(
	ctx context.Context, exec *run.Executor, call *config.UseRef, scope eval.Scope,
) *run.Result {
	target, ok := s.conf().Request[call.Use]
	if !ok || !target.IsSafe() || s.callDisabled(call, scope) {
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
	off, err := s.exprCache().EvalBool(string(call.Disabled), scope)
	if err != nil {
		s.log.Warn("call site disabled", "request", call.Use, "error", err)
		return false
	}
	return off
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

		visible, err := s.exprCache().EvalBool(string(w.Visible), scope)
		if err != nil {
			s.log.Warn("widget visible", "view", view.ID, "error", err)
		}
		if !w.Visible.IsZero() && !visible {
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
		ActionView: s.actionView(w.Action, scope),
	}

	if !w.Value.IsZero() {
		out.Value = s.render(string(w.Value), scope)
	}
	if w.Type == config.WidgetBadge {
		out.BadgeClass = web.BadgeClassFor(out.Value)
	}
	if disabled, err := s.exprCache().EvalBool(string(w.Disabled), scope); err == nil {
		out.Disabled = disabled
	}

	if w.Type == config.WidgetTable {
		out.Columns, out.Rows = s.buildTable(view, w, scope)
	}
	return out
}

// actionView renders everything a button needs except whether it is disabled,
// which a widget and a column each declare in their own right.
//
// Shared because a button in a table row and a button beside a stat differ in
// what scope they read, and in nothing else.
//
// It says where the button goes and nothing about what it means: klyft has no
// idea what a request does, so it picks no icon. The config says, or it stays
// bare.
func (s *Server) actionView(a config.Action, scope eval.Scope) web.ActionView {
	out := web.ActionView{
		Icon:        a.Icon,
		ButtonClass: web.ButtonClassFor(a.Style),
		Confirm:     s.confirmText(a, scope),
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
		if !c.Visible.IsZero() {
			visible, err := s.exprCache().EvalBool(string(c.Visible), scope)
			if err != nil {
				s.log.Warn("column visible", "view", view.ID, "error", err)
			}
			if !visible {
				continue
			}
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

	items, ok := source.([]any)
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
	rowScope := make(eval.Scope, len(parent)+8)
	for k, v := range parent {
		rowScope[k] = v
	}
	rowScope[config.BuiltinRow] = item
	rowScope[config.BuiltinIndex] = index

	// Flatten the row's own fields so a column can write {{ name }} rather than
	// {{ row.name }}, and so a request wired for a form works unchanged here.
	//
	// A row that is not an object, a list of plain strings, contributes no
	// fields; it is still reachable as `row`.
	fields, isObject := item.(map[string]any)
	if isObject {
		for k, v := range fields {
			rowScope[k] = v
		}
	}

	cells := make([]web.CellView, 0, len(w.Column))
	for i := range w.Column {
		if !shown[i] {
			continue
		}
		cells = append(cells, s.buildCell(&w.Column[i], rowScope, fields))
	}
	return cells
}

func (s *Server) buildCell(c *config.Column, rowScope eval.Scope, fields map[string]any) web.CellView {
	cell := web.CellView{Kind: string(config.WidgetText), Text: s.render(string(c.Value), rowScope)}

	switch c.Type {
	case config.WidgetBadge:
		cell.Kind = string(config.WidgetBadge)
		cell.BadgeClass = web.BadgeClassFor(cell.Text)

	case config.WidgetButton:
		cell.Kind = string(config.WidgetButton)
		cell.Text = c.Label
		cell.RowName = rowLabel(fields)
		cell.ActionView = s.actionView(c.Action, rowScope)

	case config.WidgetStat, config.WidgetTable, config.WidgetText:
		// Rendered as text.
	default:
		// An unset type is the common case and means text.
	}

	if disabled, err := s.exprCache().EvalBool(string(c.Disabled), rowScope); err == nil {
		cell.Disabled = disabled
	}
	cell.Mono = c.Mono
	return cell
}

// confirmText renders the question a button asks before it fires.
//
// A destructive one never loses it. The config asked for a confirmation, and an
// expression that came out empty, because it read a field this row does not
// have, would otherwise leave an irreversible action one click away. The
// fallback says only what `destructive` already declared, so klyft is not
// guessing what the request does.
func (s *Server) confirmText(a config.Action, scope eval.Scope) string {
	if text := s.text(a.Confirm, scope); text != "" {
		return text
	}
	if a.IsDestructive() {
		return "This cannot be undone. Continue?"
	}
	return ""
}

// rowLabel picks something human to name a row by, so a button's accessible
// label can say which one it acts on.
func rowLabel(fields map[string]any) string {
	for _, key := range []string{"name", "title", "hostname", "id"} {
		if v, ok := fields[key]; ok {
			if s := eval.Stringify(v); s != "" {
				return s
			}
		}
	}
	return ""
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
