package run

import (
	"fmt"
	"maps"
	"os"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// resolveInputs works out the values a request runs with. See resolveInput for
// the order of authority; only declared inputs cross a standalone boundary.
func (b *Builder) resolveInputs(
	r *config.Request, wiring map[string]config.Expr, scope, supplied eval.Scope, defaults map[string]bool,
) (eval.Scope, error) {
	local := b.global.LocalScope(r.Constants)
	if r.Inline {
		mergeCaller(local, scope)
	}

	// Credentials are addressable as credential.<name> wherever a request may
	// attach one.
	if len(b.credentials) > 0 {
		local[config.BuiltinCredential] = credentialScope(b.credentials)
	}

	for _, name := range r.InputOrder {
		decl := r.Input[name]
		v, err := b.resolveInput(name, decl, wiring[name], scope, local, supplied, defaults)
		if err != nil {
			return nil, err
		}
		local[name] = v

		// A required input that resolved to nothing means the value it depends
		// on has not been chosen yet. The chain always runs end to end, so this
		// is ordinary rather than exceptional: the request is skipped and the
		// blocks below it render with nothing.
		//
		// Without this a template list would be fetched with an empty node in
		// its path, and the upstream would answer something plausible for the
		// wrong question.
		if decl.Required && isBlank(v) {
			return nil, fmt.Errorf("%w: %q", ErrMissingRequired, name)
		}
	}
	return local, nil
}

// withInputs lays a request's resolved inputs over a scope, leaving the
// credential behind.
//
// A credential is addressable while a request is being built and nowhere after,
// so this is that boundary: everything reading a scope from here on gets the
// request's own values and no token.
func withInputs(base, resolved eval.Scope) eval.Scope {
	out := cloneScope(base)
	for name, v := range resolved {
		if name == config.BuiltinCredential {
			continue
		}
		out[name] = v
	}
	return out
}

// resolveInput finds one declared input's value, in order of authority.
//
// The call site wiring beats a value the caller
// already resolved, which beats the environment, which beats the declared
// default. Nothing reads the surrounding scope by name: an unwired input is
// undefined.
// own is the request's inputs resolved so far, which is what a value or a
// default reads. Not the caller's scope: a request receives only its declared
// inputs, and reading past them lets a name nobody wired reach it, and makes a
// default disagree with the value the call site actually supplied.
func (b *Builder) resolveInput(
	name string, decl config.InputDecl, wired config.Expr, scope, own, supplied eval.Scope, defaults map[string]bool,
) (any, error) {
	switch {
	case !wired.IsZero():
		v, err := b.cache.Eval(string(wired), scope)
		if err != nil {
			return nil, fmt.Errorf("input %q: %w", name, err)
		}
		return v, nil

	case supplied != nil && supplied[name] != nil:
		return supplied[name], nil

	case decl.Env != "":
		if v, ok := os.LookupEnv(decl.Env); ok {
			return v, nil
		}
	}
	if !decl.Default.IsZero() {
		// Record the branch actually used. A declared default has no
		// effect when explicit wiring or the environment supplied a value.
		if defaults != nil && decl.Default.IsExpr() {
			defaults[name] = true
		}
		return b.evalInput(name, decl.Default, own)
	}
	if decl.Env != "" {
		if decl.Required {
			return nil, fmt.Errorf("input %q needs environment variable %s, which is not set", name, decl.Env)
		}
		return "", nil
	}
	return nil, nil
}

func (b *Builder) evalInput(name string, v config.Value, scope eval.Scope) (any, error) {
	out, err := b.valueOf(v, scope)
	if err != nil {
		return nil, fmt.Errorf("input %q: %w", name, err)
	}
	return out, nil
}

// isBlank reports whether a resolved value counts as absent.
func isBlank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	default:
		return false
	}
}

// valueOf resolves a config value that may be a literal or an expression.
func (b *Builder) valueOf(v config.Value, scope eval.Scope) (any, error) {
	if !v.IsExpr() {
		return v.Literal, nil
	}
	return b.cache.Eval(string(v.Expr), scope)
}

// An inline call shares its caller's data. Credentials are supplied only by the builder.
func mergeCaller(local, scope eval.Scope) {
	maps.Copy(local, scope)
	delete(local, config.BuiltinCredential)
}
