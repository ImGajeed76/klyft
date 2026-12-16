package server

import (
	"maps"
	"os"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// Expr consumes the values directly. Keep the unavailable names alongside
// them so replacing a value also replaces its dependency on failed reads.
type bindings struct {
	// Only views track edits and uncertain labels. Both follow exactly
	// the same replacements as the values and unavailable names.
	effects      []filterEffect
	unidentified map[string]bool
	values       eval.Scope
	failed       map[string]bool
}

// Each set asks the same question about a different source: would
// replacing one of these names affect the value being published?
func (b bindings) dependencies(yield func(map[string]bool) bool) {
	if b.failed != nil && !yield(b.failed) {
		return
	}
	b.viewDependencies(yield)
}

func (b bindings) viewDependencies(yield func(map[string]bool) bool) {
	if b.unidentified != nil && !yield(b.unidentified) {
		return
	}
	for _, effect := range b.effects {
		if !yield(effect.names) {
			return
		}
	}
}

func replaceDependency(names map[string]bool, name string, depends bool) {
	if depends {
		names[name] = true
	} else {
		delete(names, name)
	}
}

type binding struct {
	value       any
	unavailable bool
}

// A successful blank can intentionally select a default. An evaluation
// error must travel with the value so it cannot make that decision.
func (s *Server) resolveValue(name string, v config.Value, scope bindings) binding {
	value, err := s.value(v, scope.values)
	if err != nil {
		s.log.Warn("cannot evaluate value", "name", name)
	}
	return binding{value: value, unavailable: err != nil || s.readsAny(v.Expr, scope.failed)}
}

func (b bindings) set(name string, result binding) {
	b.values[name] = result.value
	if b.failed != nil {
		replaceDependency(b.failed, name, result.unavailable)
	}
}

func (b bindings) clone() bindings {
	return bindings{values: maps.Clone(b.values), failed: maps.Clone(b.failed)}
}

// Inline steps share the caller's bindings. A standalone form starts with
// only its constants and the inputs it resolves in declaration order.
func (s *Server) stepScope(step klyftStep, outer bindings) bindings {
	if step.form.Inline {
		return outer
	}
	local := bindings{values: s.conf().Global.LocalScope(step.form.Constants), failed: make(map[string]bool)}
	for _, name := range step.form.InputOrder {
		local.set(name, s.resolveStepInput(name, step.form.Input[name], step.wiring[name], outer, local))
	}
	return local
}

// Only the source that supplied the input can make it unavailable.
func (s *Server) resolveStepInput(name string, decl config.InputDecl, wired config.Expr, outer, own bindings) binding {
	if !wired.IsZero() {
		return s.resolveValue(name, config.Value{Expr: wired}, outer)
	}
	if decl.Env != "" {
		if v, ok := os.LookupEnv(decl.Env); ok {
			return binding{value: v}
		}
	}
	if !decl.Default.IsZero() {
		return s.resolveValue(name, decl.Default, own)
	}
	if decl.Env != "" {
		if decl.Required {
			s.log.Warn("step input", "input", name, "error", "required, and "+decl.Env+" is not set")
		}
		// Match the request resolver's empty value for an unset environment variable.
		return binding{value: ""}
	}
	return binding{}
}

// A failed expression does not publish an override. Preserve any previous
// binding, including its failure, and propagate dependencies of a missing result.
func (s *Server) publishForm(form *config.Form, local, outer bindings) {
	for name, expr := range form.Output {
		unavailable := s.readsAny(expr, local.failed)
		v, err := s.exprCache().Eval(string(expr), local.values)
		if err != nil {
			s.log.Warn("form output", "form", form.ID, "output", name, "error", err)
			if unavailable {
				outer.failed[name] = true
			}
			continue
		}
		outer.set(name, binding{value: v, unavailable: unavailable})
	}
}

// A verified key remains useful to consumers such as another lookup.
// A button needs both the key and a trustworthy label for the user.
func (b bindings) forActions() bindings {
	if len(b.unidentified) != 0 {
		b.failed = maps.Clone(b.failed)
		maps.Copy(b.failed, b.unidentified)
	}
	return b
}
