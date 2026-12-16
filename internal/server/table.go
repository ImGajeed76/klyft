package server

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

type tableItem struct {
	index      int
	value, key any
}

func compareItems(a, b tableItem) int {
	if order, ok := eval.CompareNumbers(a.key, b.key); ok {
		return order
	}
	if _, ok := eval.Number(a.key); ok {
		return -1
	}
	if _, ok := eval.Number(b.key); ok {
		return 1
	}
	return strings.Compare(eval.Stringify(a.key), eval.Stringify(b.key))
}

// The source index stays with a row through sorting and paging.
func (s *Server) buildTable(view *config.View, w *config.Widget, local bindings, out *web.WidgetView, values formValues, reset bool, filters actionFilters) {
	scope := local.values
	sortField := "_sort_" + out.DOMID
	sortKey := values.One(sortField)
	if clicked := values.One("_sort"); strings.HasPrefix(clicked, out.DOMID+".") {
		if clicked == sortKey {
			sortKey = "-" + clicked
		} else {
			sortKey = clicked
		}
		reset = true
	}
	shown, sortBy := s.tableColumns(view, w, out, scope, sortKey, sortField)
	items := s.items(view, w, scope)
	rows := make([]tableItem, len(items))
	for i, item := range items {
		rows[i] = tableItem{index: i, value: item}
		if !sortBy.IsZero() {
			rows[i].key = s.evalIn("sort_by", sortBy, rowScopeOf(scope, item, i))
		}
	}
	if !sortBy.IsZero() {
		direction := 1
		if strings.HasPrefix(sortKey, "-") {
			direction = -1
		}
		slices.SortStableFunc(rows, func(a, b tableItem) int { return direction * compareItems(a, b) })
	}
	base := s.tableActionScope(w, local.failed)
	base.filters = filters
	for _, item := range pageRows(rows, out, w.PageSize, values, reset) {
		button := base
		button.values = rowScopeOf(scope, item.value, item.index)
		var name string
		if !button.contextUnavailable {
			label, ok := s.targetName(w.RowName, button.values)
			name = label
			button.contextUnavailable = !ok
		}
		var row web.RowView
		for _, c := range shown {
			cell := s.columnActionScope(button, c, local.failed)
			row.Cells = append(row.Cells, s.buildCell(c, cell, name))
		}
		out.Rows = append(out.Rows, row)
	}
}

// Use the same context for failed reads and pending filter edits. The
// caption identifies every action in the row, even when its input is fixed.
// Visibility reads the outer scope. Only row expressions shadow row and index.
func (s *Server) tableActionScope(w *config.Widget, names map[string]bool) buttonScope {
	if len(names) == 0 {
		return buttonScope{}
	}
	row := maps.Clone(names)
	unavailable := s.readsAny(w.Source.Expr, names)
	row[config.BuiltinRow] = unavailable
	row[config.BuiltinIndex] = unavailable
	return buttonScope{
		bindings:           bindings{failed: row},
		contextUnavailable: s.readsAny(w.Visible, names) || s.readsAny(w.RowName, row),
	}
}

func (s *Server) columnActionScope(row buttonScope, c *config.Column, outer map[string]bool) buttonScope {
	row.contextUnavailable = row.contextUnavailable || s.readsAny(c.Visible, outer)
	return row
}

func pageRows(rows []tableItem, out *web.WidgetView, size int, values formValues, reset bool) []tableItem {
	if size <= 0 || len(rows) <= size {
		return rows
	}
	field := "_page_" + out.DOMID
	page := atoiOr(values.One(field), 1)
	if reset {
		page = 1
	}
	out.Pages = 1 + (len(rows)-1)/size
	out.Page = min(max(1, page), out.Pages)
	out.Previous = out.Page - 1
	out.Next = out.Page + 1
	out.TableState = append(out.TableState, web.HiddenValue{Field: field, Value: strconv.Itoa(out.Page)})
	start := (out.Page - 1) * size
	return rows[start:min(start+size, len(rows))]
}

func (s *Server) buildCell(c *config.Column, button buttonScope, name string) web.CellView {
	local := button.values
	cell := web.CellView{Kind: string(c.Type), Text: s.text(c.Value, local), RowName: name, Align: c.Align, Mono: c.Mono}
	switch c.Type {
	default: // The default and explicit text columns share the same presentation.
		cell.Tone = s.render(string(c.Tone), local)
	case config.WidgetBadge:
		cell.BadgeClass = web.BadgeClassFor(s.render(string(c.Tone), local))
	case config.WidgetButton:
		cell.Text = c.Label
		cell.ActionView = s.actionView(&c.Action, c.Label, c.Disabled, button)
	case config.WidgetLink:
		cell.Href = s.render(string(c.Href), local)
		cell.NewTab = c.NewTab
	case config.WidgetProgress:
		value := s.evalIn("value", c.Value, local)
		bound := s.evalIn("max", c.Max, local)
		v, ok := eval.Number(value)
		scale, valid := eval.Number(bound)
		if ok && valid && scale > 0 {
			track := web.Track(v, scale, s.render(string(c.Tone), local), c.Label)
			cell.Track = &track
			unit := unitSuffix(c.Unit)
			cell.Text += unit + " / " + track.Scale + unit
		} else {
			cell.Text = "Unavailable"
		}
	case config.WidgetActions:
		cell.Display = c.Display
		cell.Text = c.Label
		cell.MenuID = s.nextElementID("actions")
		for i := range c.Actions {
			a := &c.Actions[i]
			action := s.actionView(&a.Action, a.Label, a.Disabled, button)
			cell.Actions = append(cell.Actions, web.CellView{Text: a.Label, RowName: name, ActionView: action, IconOnly: c.Display == "icons"})
		}
	}
	return cell
}

func (s *Server) tableColumns(view *config.View, w *config.Widget, out *web.WidgetView, scope eval.Scope, sortKey, sortField string) ([]*config.Column, config.Value) {
	shown := make([]*config.Column, 0, len(w.Column))
	var sortBy config.Value
	for i := range w.Column {
		c := &w.Column[i]
		if !s.shown(c.Visible, scope, "column visible", view.ID) {
			continue
		}
		shown = append(shown, c)
		column := web.ColumnView{Label: c.Label, Align: c.Align}
		if c.Type == config.WidgetButton {
			column.Label = ""
		}
		if c.Sortable || !c.SortBy.IsZero() {
			column.Sort = out.DOMID + "." + strconv.Itoa(i)
			if strings.TrimPrefix(sortKey, "-") == column.Sort {
				sortBy = c.Value
				if !c.SortBy.IsZero() {
					sortBy = config.Value{Expr: c.SortBy}
				}
				column.Direction = "ascending"
				if strings.HasPrefix(sortKey, "-") {
					column.Direction = "descending"
				}
				out.TableState = append(out.TableState, web.HiddenValue{Field: sortField, Value: sortKey})
			}
		}
		out.Columns = append(out.Columns, column)
	}
	return shown, sortBy
}
