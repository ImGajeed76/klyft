package run

import (
	"fmt"
	"os"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// resolveInputs works out the values a request runs with. See resolveInput for
// the order of authority; a caller cannot override a value the request pinned,
// which is the point of pinning it.
func (b *Builder) resolveInputs(
	r *config.Request, wiring map[string]config.Expr, scope, supplied eval.Scope,
) (eval.Scope, error) {
	local := make(eval.Scope, len(r.Input)+1)

	// Credentials are addressable as credential.<name> wherever a request may
	// attach one.
	if len(b.credentials) > 0 {
		local[config.BuiltinCredential] = credentialScope(b.credentials)
	}

	// Sorted, so a default reading a sibling sees the same order klyft checked at
	// load, and so a config cannot depend on Go's map iteration.
	for _, name := range sortedKeys(r.Input) {
		decl := r.Input[name]
		v, err := b.resolveInput(name, decl, wiring[name], scope, local, supplied)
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
// A fixed value beats the call site's wiring, which beats a value the caller
// already resolved, which beats the environment, which beats the declared
// default. Nothing reads the surrounding scope by name: an unwired input is
// undefined.
// own is the request's inputs resolved so far, which is what a value or a
// default reads. Not the caller's scope: a request receives only its declared
// inputs, and reading past them lets a name nobody wired reach it, and makes a
// default disagree with the value the call site actually supplied.
func (b *Builder) resolveInput(
	name string, decl config.InputDecl, wired config.Expr, scope, own, supplied eval.Scope,
) (any, error) {
	switch {
	case !decl.Value.IsZero():
		return b.evalInput(name, decl.Value, own)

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
		// The default first, then the refusal. A declared default is a value, and
		// load already counts one as satisfying `required`, so erroring ahead of
		// it would refuse at run time what it accepted at load.
		if !decl.Default.IsZero() {
			return b.evalInput(name, decl.Default, own)
		}
		if decl.Required {
			return nil, fmt.Errorf("input %q needs environment variable %s, which is not set", name, decl.Env)
		}
		return "", nil

	case !decl.Default.IsZero():
		return b.evalInput(name, decl.Default, own)

	default:
		return nil, nil
	}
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
	out, err := b.cache.Eval(string(v.Expr), scope)
	if err == nil {
		// Every wire block goes through here, which with the path is the whole of
		// what the docs sanction reading a credential in. What one of them made of
		// a credential is what goes on the wire, so it is what an upstream can
		// hand back and what the scrub has to know.
		b.noteSecret(string(v.Expr), scope, eval.Stringify(out), b.stringifyRender)
	}
	return out, err
}
