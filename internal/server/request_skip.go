package server

import (
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/run"
)

// A named request that disabled itself published nothing. Only the two
// switches can change that decision. Wiring reads the caller, while a
// default reads earlier inputs in the request's own scope.
func (s *Server) skippedDependencies(call *config.UseRef, target *config.Request, res *run.Result, names map[string]bool) bool {
	if len(names) == 0 {
		return false
	}
	if s.readsAny(call.Disabled, names) {
		return true
	}
	if target.Inline {
		return s.readsAny(target.Disabled, names)
	}
	local := make(map[string]bool)
	for _, name := range target.InputOrder {
		switch {
		case res.Defaulted[name]:
			local[name] = s.readsAny(target.Input[name].Default.Expr, local)
		case !call.Input[name].IsZero():
			local[name] = s.readsAny(call.Input[name], names)
		}
	}
	return s.readsAny(target.Disabled, local)
}
