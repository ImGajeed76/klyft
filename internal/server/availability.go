package server

import (
	"maps"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
)

// A failed read can turn a required field into an optional one or relax
// another rule. A passing check cannot establish validity in that case.
func (s *Server) validationUnavailable(e *config.Element, failed map[string]bool) bool {
	if len(failed) == 0 {
		return false
	}
	for _, field := range e.Fields() {
		if s.readsAny(field.Value.Expr, failed) {
			return true
		}
	}
	for _, rule := range e.Validate {
		if s.readsAny(rule.Check, failed) {
			return true
		}
	}
	return false
}

// Check the whole plan before its first write. A later compute replaces
// its binding unconditionally. A submit may skip or omit an output, so
// it cannot prove that an unavailable binding will be replaced.
func (s *Server) submissionUnavailable(k *config.Klyft, failed map[string]bool) bool {
	if len(failed) == 0 {
		return false
	}
	// The prompt and review still refer to the final collection scope.
	plan := bindings{failed: maps.Clone(failed)}
	for _, ref := range k.Submission {
		if ref.Kind == config.BlockCompute {
			name := ref.Name
			replaceDependency(plan.failed, name, s.readsAny(k.Compute[ref.Index][name].Expr, plan.failed))
			continue
		}
		call := &k.Submit[ref.Index]
		// A guaranteed skip can neither use inputs nor publish outputs.
		// Other conditions can still change after an earlier submit.
		target := s.requestTarget(call)
		if target == nil || s.disabledLiteral(call.Disabled) || s.disabledLiteral(target.Disabled) {
			continue
		}
		if s.unavailableInput(call, plan.failed) {
			return true
		}
		if call.Target != nil {
			s.publishOutputs(plan.failed, call, call.Target, nil)
		}
	}
	return false
}

func (s *Server) requestTarget(call *config.UseRef) *config.Request {
	if call.Target != nil {
		return call.Target
	}
	return s.conf().Request[call.Use]
}

func (s *Server) disabledLiteral(expr config.Expr) bool {
	if expr.IsZero() {
		return false
	}
	condition, err := s.exprCache().Get(string(expr))
	return err == nil && condition.IsTrueLiteral()
}

func (s *Server) publishRequest(local bindings, call *config.UseRef, target *config.Request, res *run.Result) {
	// Only an executed request can replace a value. When a switch skips
	// the call, only a change to that switch could affect its outputs.
	if res != nil && res.Outcome == run.OutcomeOK {
		for name, value := range res.Outputs {
			if !isPrivateOutput(call, name) {
				local.values[name] = value
			}
		}
	} else if res != nil && res.Outcome != run.OutcomeSkipped {
		for name := range target.Output {
			local.failed[name] = true
		}
		return
	}
	for names := range local.dependencies {
		if s.requestDependsOn(call, target, res, names) {
			for name := range target.Output {
				if !isPrivateOutput(call, name) {
					names[name] = true
				}
			}
		} else if res != nil && res.Outcome == run.OutcomeOK {
			s.publishOutputs(names, call, target, res.Outputs)
		}
	}
}

func (s *Server) requestDependsOn(call *config.UseRef, target *config.Request, res *run.Result, names map[string]bool) bool {
	switch {
	case res == nil:
		return s.readsAny(call.Disabled, names)
	case res.Disabled:
		return s.skippedDependencies(call, target, res, names)
	default:
		return s.unavailableInput(call, names)
	}
}

// All sibling outputs read the same scope. Before execution we have no
// results, so dependencies can propagate but no value can be replaced.
func (s *Server) publishOutputs(names map[string]bool, call *config.UseRef, target *config.Request, outputs eval.Scope) {
	if len(names) == 0 {
		return
	}
	var prior map[string]bool
	if target.Inline {
		prior = maps.Clone(names)
		delete(prior, config.BuiltinCredential)
		for _, builtin := range target.ResultNames() {
			delete(prior, builtin)
		}
	}
	for name, expr := range target.Output {
		if isPrivateOutput(call, name) {
			continue
		}
		if s.readsAny(expr, prior) {
			names[name] = true
		} else if _, replaced := outputs[name]; replaced {
			delete(names, name)
		}
	}
}

func isPrivateOutput(call *config.UseRef, name string) bool {
	for _, output := range call.Once {
		if name == output {
			return true
		}
	}
	return false
}

func (s *Server) unavailableInput(call *config.UseRef, failed map[string]bool) bool {
	if s.readsAny(call.Disabled, failed) || s.unavailableWiring(call.Input, failed) {
		return true
	}
	r := call.Target
	if r == nil {
		return false
	}
	// Inline sends obtain credentials from the request builder. Response
	// and poll names become local only after their respective calls.
	failed = withoutNames(failed, []string{config.BuiltinCredential})
	if s.unavailableSend(&r.Send, failed) {
		return true
	}
	response := withoutNames(failed, config.ResponseBuiltins)
	if s.readsAny(r.Response.Success, response) {
		return true
	}
	p := r.Poll
	if p == nil {
		return false
	}
	poll := withoutNames(response, []string{config.BuiltinPoll})
	return s.unavailableWiring(p.Input, response) || s.unavailableSend(p.Send, response) ||
		s.readsAny(p.Until, poll) || s.readsAny(p.Success, poll)
}

func (s *Server) unavailableWiring(input map[string]config.Expr, failed map[string]bool) bool {
	for _, expr := range input {
		if s.readsAny(expr, failed) {
			return true
		}
	}
	return false
}

func (s *Server) unavailableSend(send *config.Send, failed map[string]bool) bool {
	if send == nil {
		return false
	}
	for _, fields := range []map[string]config.Value{send.Header, send.Query, send.Body} {
		for _, field := range fields {
			if s.readsAny(field.Expr, failed) {
				return true
			}
		}
	}
	return s.readsAny(send.Path, failed)
}

// Ignore names supplied by this phase without changing the caller's scope.
func withoutNames(names map[string]bool, local []string) map[string]bool {
	for _, name := range local {
		if names[name] {
			outer := maps.Clone(names)
			for _, shadow := range local {
				delete(outer, shadow)
			}
			return outer
		}
	}
	return names
}
