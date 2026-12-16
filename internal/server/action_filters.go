package server

import (
	"strings"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/web"
)

// Treat each editable filter as a potential unavailable input. The same
// dependency checks that protect actions during an outage tell the browser
// which destinations are out of date while it waits for a new render.
type filterEffect struct {
	field string
	names map[string]bool
}

func (b *bindings) trackEdit(element *web.ElementView) {
	if element == nil || !element.Collects || element.Disabled || element.LabelsUnavailable {
		return
	}
	b.effects = append(b.effects, filterEffect{field: element.Field, names: map[string]bool{element.Name: true}})
}

type actionFilters map[*config.Action]string

// Compute once per column, independent of the number of rendered rows.
func (s *Server) actionFilters(w *config.Widget, effects []filterEffect) actionFilters {
	if len(effects) == 0 || (w.Type != config.WidgetTable && w.Type != config.WidgetButton) {
		return nil
	}
	out := make(actionFilters)
	for _, effect := range effects {
		scope := buttonScope{bindings: bindings{failed: effect.names}}

		record := func(a *config.Action, disabled config.Expr) {
			if s.actionUnavailable(*a, disabled, scope) {
				out[a] = strings.TrimSpace(out[a] + " " + effect.field)
			}
		}
		if w.Type == config.WidgetButton {
			scope.contextUnavailable = s.readsAny(w.Visible, effect.names)
			record(&w.Action, w.Disabled)
			continue
		}
		row := s.tableActionScope(w, effect.names)
		for i := range w.Column {
			c := &w.Column[i]
			scope = s.columnActionScope(row, c, effect.names)
			if c.Type == config.WidgetButton {
				record(&c.Action, c.Disabled)
			}
			for j := range c.Actions {
				action := &c.Actions[j]
				record(&action.Action, action.Disabled)
			}
		}
	}
	return out
}
