package server

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"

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

	path := "/views/" + routeID(id)
	page := s.page(r, viewTitle(view), path)
	page.RefreshURL = path
	if d := view.Refresh.Duration(); d > 0 {
		page.Refresh = view.Refresh.String()
		// Milliseconds rather than the config's own spelling, because htmx parses
		// only its own duration syntax and "1m30s" is not one of its. Whole
		// seconds would drop the remainder and reach "every 0s", which htmx reads
		// as no trigger at all; load refuses anything under a millisecond, so
		// this cannot.
		page.RefreshEvery = strconv.FormatInt(d.Milliseconds(), 10)
	}

	if r.Method == http.MethodPost && readForm(w, r) != nil {
		http.Error(w, "invalid filters", http.StatusBadRequest)
		return
	}
	widgets, failures, query := s.walkView(r, view)
	page.Widgets = widgets
	if r.Method == http.MethodPost {
		location := page.RefreshURL
		if len(query) != 0 {
			location += "?" + query.Encode()
		}
		w.Header().Set("HX-Replace-Url", location)
	}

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

// A widget sees only the blocks above it, even if a later request
// replaces one of the names it uses.
func (s *Server) walkView(r *http.Request, view *config.View) ([]web.WidgetView, []string, url.Values) {
	scope := s.conf().Global.LocalScope(view.Constants)
	exec := s.executorFor(s.credentials(r))
	values := formValues(r.PostForm)
	// A table action can post a new filter before its debounced redraw.
	resetPage := values.Has("_filter_changed") || strings.HasPrefix(r.Header.Get("HX-Trigger-Name"), filterPrefix)
	query := url.Values{}
	var widgets []web.WidgetView
	var failures []string
	local := bindings{values: scope, failed: make(map[string]bool), unidentified: make(map[string]bool)}
	for _, ref := range view.Blocks {
		switch ref.Kind {
		case config.BlockRequest:
			call := &view.Request[ref.Index]
			res := s.runBlock(r.Context(), exec, call, local)
			if res != nil && res.Outcome != run.OutcomeOK && res.Outcome != run.OutcomeSkipped {
				failures = append(failures, call.Use+": "+res.Message)
			}
		case config.BlockCompute:
			s.compute(local, ref, view.Compute)
		case config.BlockSection:
			section := view.Section[ref.Index]
			description, spans := s.proseString(section.Description, nil)
			widgets = append(widgets, web.WidgetView{Type: config.BlockSection, Label: section.Title, Value: description, ValueProse: spans})
		case config.BlockElement:
			e := &view.Element[ref.Index]
			filter := s.filterWidget(r, view, e, local, query)
			local.trackEdit(filter.Element)
			widgets = append(widgets, filter)
		case config.BlockWidget:
			w := &view.Widget[ref.Index]
			if !s.shown(w.Visible, scope, "widget visible", view.ID) {
				continue
			}
			filters := s.actionFilters(w, local.effects)
			widgetScope := local.forActions()
			widget := s.buildWidget(view, w, widgetScope, filters)
			widget.DOMID = fmt.Sprintf("w%d", ref.Index)
			if w.Type == config.WidgetTable {
				widget.URL = "/views/" + routeID(view.ID)
				s.buildTable(view, w, widgetScope, &widget, values, resetPage, filters)
			}
			widgets = append(widgets, widget)
		}
	}
	return widgets, failures, query
}

const filterPrefix = "filter_"

func (s *Server) filterWidget(r *http.Request, view *config.View, e *config.Element, local bindings, query url.Values) web.WidgetView {
	values := formValues(r.PostForm)
	field := filterPrefix + e.Name
	if r.Method == http.MethodGet && e.URL {
		values = make(formValues)
		if vs, ok := r.URL.Query()[e.Name]; ok {
			values.Set(field, vs...)
		}
	}
	element, visible, unavailable := s.buildElement(e, values, filterPrefix, local)
	if !visible {
		// A failed visibility dependency can hide a filter for one refresh.
		// Preserve the bookmark as well as the form, without exposing a value.
		if unavailable && e.URL && values.Has(field) && (e.Type.HasOptions() || !followsDefault(e, values, field)) {
			syncStoredFilter(query, e, values, field)
		}
		hidden := web.WidgetView{Type: "hidden"}
		for _, key := range []string{field, autoPrefix + field} {
			for _, v := range values.All(key) {
				hidden.TableState = append(hidden.TableState, web.HiddenValue{Field: key, Value: v})
			}
		}
		return hidden
	}
	element.SetPostTo("/views/" + routeID(view.ID))
	if e.URL {
		syncFilter(query, e, &element, values)
	}
	return web.WidgetView{Element: &element, Type: config.BlockElement, Span: e.Span}
}

// A radio group or toggle also posts an empty fallback. A checked value
// wins in either order, and a deliberate clear needs an explicit empty key.
func syncStoredFilter(query url.Values, e *config.Element, values formValues, field string) {
	for _, key := range values.All(field) {
		if key != "" {
			query.Add(e.Name, key)
			if e.Type != config.ElementMultiselect {
				return
			}
		}
	}
	if !query.Has(e.Name) && !followsDefault(e, values, field) {
		query.Set(e.Name, "")
	}
}

func syncFilter(query url.Values, e *config.Element, element *web.ElementView, values formValues) {
	if element.ChoicesUnavailable && !element.SelectionRemoved {
		syncStoredFilter(query, e, values, element.Field)
		return
	}
	// A URL has no automatic marker. Saving a fallback here would make
	// it a manual edit on reload. A pending choice likewise needs to
	// stay absent because an explicit empty key means the user cleared it.
	if element.Automatic && (element.AnswerUnavailable || e.Type.HasOptions() && element.Value == "") {
		return
	}
	if e.Type == config.ElementMultiselect && len(element.Values) > 0 {
		query[e.Name] = element.Values
	} else {
		query.Set(e.Name, element.Value)
	}
}

// executorFor builds an executor for one visitor's credentials.
func (s *Server) executorFor(creds map[string]string) *run.Executor {
	return s.executorFrom(s.live.current.Load(), creds)
}

func (s *Server) executorFrom(g *generation, creds map[string]string) *run.Executor {
	exec := run.NewExecutor(&g.cfg.Global, g.cache, creds, func(id string) *config.Request {
		return g.cfg.Request[id]
	})
	exec.SetFixedUpstream(s.opts.FixedUpstream)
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
	ctx context.Context, exec *run.Executor, call *config.UseRef, local bindings,
) *run.Result {
	target := s.requestTarget(call)
	if target == nil || s.disabledLiteral(target.Disabled) || s.disabledLiteral(call.Disabled) {
		return nil
	}
	var res *run.Result
	if !s.callDisabled(call, local.values) {
		res = exec.Do(ctx, target, call.Input, local.values)
	}
	s.publishRequest(local, call, target, res)
	return res
}

// callDisabled reports whether a call site turned itself off. Separate from the
// request file's own `disabled`: the same request is often wanted in one place
// and not in another.
func (s *Server) callDisabled(call *config.UseRef, scope eval.Scope) bool {
	return s.off(call.Disabled, scope, "call site disabled", call.Use)
}

func (s *Server) buildWidget(view *config.View, w *config.Widget, local bindings, filters actionFilters) web.WidgetView {
	scope := local.values
	out := web.WidgetView{
		Type:      string(w.Type),
		Label:     w.Label,
		Span:      w.SpanOrDefault(),
		MaxHeight: w.MaxHeight,
	}

	out.Empty, out.EmptyProse = s.prose(w.Empty, scope)
	if w.Type == config.WidgetText {
		out.Value, out.ValueProse = s.prose(w.Value, scope)
	} else if !w.Value.IsZero() && !w.Type.IteratesRows() {
		out.Value = s.text(w.Value, scope)
	}
	if !w.Type.IteratesRows() || w.Type == config.WidgetSparkline {
		out.Tone = s.render(string(w.Tone), scope)
	}
	out.Unit = unitSuffix(w.Unit)
	if w.Type == config.WidgetBadge {
		out.BadgeClass = web.BadgeClassFor(s.render(string(w.Tone), scope))
	}
	switch w.Type {
	case config.WidgetButton:
		button := buttonScope{bindings: local, filters: filters, contextUnavailable: s.readsAny(w.Visible, local.failed)}
		out.ActionView = s.actionView(&w.Action, w.Label, w.Disabled, button)
	case config.WidgetLink:
		out.Href = s.render(string(w.Href), scope)
		out.NewTab = w.NewTab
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
		// Stat, text and badge are drawn from the fields already set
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
			Value: s.text(w.Value, rowScope),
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
	source, err := s.value(w.Source, scope)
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
	view *config.View, where string, e config.Value, scope eval.Scope,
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
	view *config.View, where string, e config.Value, scope eval.Scope,
) (float64, bool) {
	v, err := s.value(e, scope)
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

// Table and column visibility use the outer view scope, while the action
// itself can read the row. Preserve the visibility decision across that boundary.
type buttonScope struct {
	bindings
	filters            actionFilters
	contextUnavailable bool
}

// Check dependencies without evaluating the wiring. Filter edits use this
// same check to find affected actions before any new data arrives.
func (s *Server) actionUnavailable(a config.Action, disabled config.Expr, local buttonScope) bool {
	if local.contextUnavailable {
		return true
	}
	if len(local.failed) == 0 {
		return false
	}
	if s.readsAny(disabled, local.failed) || s.readsAny(a.Confirm.Expr, local.failed) || s.unavailableWiring(a.Input, local.failed) {
		return true
	}
	if a.Target != nil {
		for name := range a.Target.Captures {
			if local.failed[name] {
				return true
			}
		}
	}
	return false
}

func (s *Server) actionView(a *config.Action, label string, disabled config.Expr, local buttonScope) web.ActionView {
	scope := local.values
	out := web.ActionView{
		Filters:     local.filters[a],
		Icon:        a.Icon,
		Label:       label,
		ButtonClass: web.ButtonClassFor(a.Style),
	}
	query, available := s.actionQuery(a, disabled, local)
	if !available {
		out.Disabled = true
		out.DisabledReason = "Action data is unavailable."
		return out
	}
	out.Confirm, out.ConfirmProse = s.confirmText(*a, scope)
	// Whether the config declared one, not whether it rendered. The two differ
	// only when klyft could not word the question, and that is exactly when the
	// button must still ask rather than quietly become a plain one.
	if !a.Confirm.IsZero() {
		out.ConfirmID = s.nextElementID("confirm")
	}
	switch {
	case a.Target != nil:
		out.Payload, out.DisabledReason = s.live.current.Load().actions.encode(a.Target, scope)
		out.Disabled = out.DisabledReason != ""
		if !out.Disabled {
			out.Post = "/inline/" + routeID(a.Target.ID)
		}
	case a.Klyft != "":
		out.Href = "/klyfts/" + routeID(a.Klyft) + query
	case a.Request != "":
		out.Post = "/actions/" + routeID(a.Request) + query
	}
	out.Disabled = out.Disabled || s.off(disabled, scope, "action disabled", label)
	return out
}

func unitSuffix(unit string) string {
	if unit == "" {
		return ""
	}
	return " " + unit
}

func rowScopeOf(parent eval.Scope, item any, index int) eval.Scope {
	out := maps.Clone(parent)
	out[config.BuiltinRow] = item
	out[config.BuiltinIndex] = index
	return out
}

// confirmText renders the question a button asks before it fires.
//
// A missing name is filled in before rendering rather than after it comes out
// empty, because a question is usually part sentence: "DANGER: {{ service }} has
// {{ volumes }} attached volumes" with no volumes still renders non-empty, and
// what it renders is the claim with a hole in it. Filling first turns that into
// "has undefined attached volumes", which is the same warning admitting what it
// does not know.
//
// The expression's own source is the last resort, for when even that comes out
// empty. It asks something, which is the whole point of the field.
//
// `style` is not consulted. It says how to draw a button, not what pressing it
// does, and a sentence built from it would appear in no file.
func (s *Server) confirmText(a config.Action, scope eval.Scope) (string, eval.Prose) {
	if a.Confirm.IsZero() {
		return "", nil
	}
	if !a.Confirm.IsExpr() {
		return s.prose(a.Confirm, scope)
	}
	src := string(a.Confirm.Expr)
	if text, spans := s.renderUndefined(src, scope); text != "" {
		return text, spans
	}
	return src, nil
}

// undefinedValue is what stands in for a name the row did not carry. Spelled
// out rather than left blank, because "owned by undefined" says a value is
// missing and "owned by " reads like the value is empty.
const undefinedValue = "undefined"

// renderUndefined evaluates an expression with its missing names filled in.
//
// Only the names it reads, and only those the scope does not already hold, so
// nothing that did resolve is disturbed. A name reached through a member access
// is not covered, since the dependency is the root: the caller falls back again
// when this comes out empty.
func (s *Server) renderUndefined(src string, scope eval.Scope) (string, eval.Prose) {
	t, err := s.exprCache().Get(src)
	if err != nil {
		return "", nil
	}

	filled := make(eval.Scope, len(scope)+len(t.Deps()))
	maps.Copy(filled, scope)
	for _, dep := range t.Deps() {
		// Absent names only. A nil is a value the upstream sent, and an
		// expression written to handle one, `{{ note ?? 'none' }}`, must still
		// see it: klyft filling it in first would beat a config that was
		// already right, with a word that appears in no file.
		if _, ok := filled[dep]; !ok {
			filled[dep] = undefinedValue
		}
	}

	if row, ok := scope[config.BuiltinRow].(map[string]any); ok {
		copyRow := maps.Clone(row)
		for _, key := range t.MemberNames(config.BuiltinRow) {
			if _, present := row[key]; !present {
				copyRow[key] = undefinedValue
			}
		}
		filled[config.BuiltinRow] = copyRow
	}
	return s.proseString(src, filled)
}

// A configured name identifies a target. An expression error here must
// stay distinct from an omitted label, which can use its normal fallback.
func (s *Server) targetName(expr config.Expr, scope eval.Scope) (string, bool) {
	if expr.IsZero() {
		return "", true
	}
	text, err := s.exprCache().EvalString(string(expr), scope)
	return text, err == nil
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
