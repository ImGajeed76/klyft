package server

import (
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

func (s *Server) prose(v config.Value, scope eval.Scope) (string, eval.Prose) {
	if v.IsExpr() {
		return s.proseString(string(v.Expr), scope)
	}
	if str, ok := v.Literal.(string); ok {
		return s.proseString(str, scope)
	}
	return eval.Stringify(v.Literal), nil
}

func (s *Server) proseString(src string, scope eval.Scope) (string, eval.Prose) {
	if src == "" {
		return "", nil
	}
	t, err := s.exprCache().Get(src)
	if err != nil {
		return "", nil
	}
	raw, spans, err := t.EvalProse(scope)
	if err != nil {
		s.log.Warn("evaluating text", "expr", src, "error", err)
		return "", nil
	}
	return raw, spans
}
