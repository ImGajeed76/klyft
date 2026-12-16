package config

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"
)

// Validation of request files: the interface a request declares, what it puts
// on the wire, and the poll block that makes it asynchronous.

// checkRequest validates one request file.
//
// A request's scope is just its declared inputs, plus builtins that are only
// available in specific places: response after the call has been made, poll
// inside the poll conditions.
func (v *validator) checkRequest(r *Request) {
	file := r.File
	scope := v.base(file, r.Constants)
	v.checkInputDecls(file, r.Input, r.InputOrder, scope)
	v.checkExchange(r, scope)
}

func (v *validator) checkExchange(r *Request, scope *Scope) {
	file := r.File
	if r.Send.Path.IsZero() {
		v.diags.Errorf(file, 0, "request has no path")
	}

	v.checkPathAuthority(r)
	v.checkPathResolves(r)

	// The wire block sees the inputs and nothing else: it runs before any
	// response exists. It may read the credential only when the path certainly
	// stays on the base URL, because a block that reads one writes it wherever
	// the request goes: klyft withholding the Authorization header from a
	// foreign host means nothing if the config puts the token in the path.
	offBase := v.pathMayLeaveBase(r)
	v.checkWireExpr(file, "path", r.Send.Path, scope, offBase)
	for _, block := range []struct {
		what string
		m    map[string]Value
	}{{"header", r.Send.Header}, {"query", r.Send.Query}, {"body", r.Send.Body}} {
		for _, name := range sortedMapKeys(block.m) {
			where := fmt.Sprintf("%s %q", block.what, name)
			if val := block.m[name]; val.IsExpr() {
				v.checkWireExpr(file, where, val.Expr, scope, offBase)
			}
		}
	}
	// Not the credential: disabled and success are evaluated over the request's
	// own inputs, which the executor builds with the credential left out, so a
	// name allowed here would be missing there.
	v.checkExprInScope(file, "disabled", r.Disabled, scope)

	// success and output run after the call, so they may read the response.
	v.checkExprInScope(file, "success", r.Response.Success, scope, ResponseBuiltins...)
	v.checkExprInScope(file, "error", r.Response.Error, scope, ResponseBuiltins...)
	for _, name := range sortedMapKeys(r.Output) {
		v.refuseSuppliedName(file, "output", name)
		if name == BuiltinGlobal {
			v.diags.Errorf(file, 0, "output cannot declare reserved name %q", name)
		}
		v.checkExprInScope(file, fmt.Sprintf("output %q", name), r.Output[name], scope, r.ResultNames()...)
	}

	v.checkMeta(r, scope)

	if r.Poll != nil {
		v.checkPoll(r, scope)
	}
}

// checkMeta scope-checks meta the same way as an output, against the request's
// inputs and its response.
func (v *validator) checkMeta(r *Request, scope *Scope) {
	for _, name := range r.MetaOrder {
		if t := v.metaExpr(r.File, name, r.Meta[name]); t != nil {
			v.checkScope(r.File, metaWhere(name), t, scope, r.ResultNames()...)
		}
	}
}

func metaWhere(name string) string { return fmt.Sprintf("meta %q", name) }

// MetaCredentialDetail is why a credential in [meta] is refused.
//
// Exported because the docs quote it word for word, so a reader can match the
// page against their terminal, and a test reads it from here to check they
// still agree. Reworded in one place only, the quote goes stale silently.
const MetaCredentialDetail = "Meta is sent to the browser and kept in its storage, so a credential\n" +
	"named here would outlive the run."

// metaExpr parses one meta entry and refuses a credential in it, answering nil
// when there is nothing left to scope-check.
//
// The credential rule is the reader-facing Detail below; this only says which
// entries reach it.
func (v *validator) metaExpr(file, name string, expr Expr) *eval.Template {
	where := metaWhere(name)

	t := v.exprOf(file, where, Value{Expr: expr})
	if t == nil || !readsCredential(t) {
		return t
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  where + " reads a credential",
		Detail:   MetaCredentialDetail,
		Hint:     "Describe what happened, not what it authenticated with.",
	})
	return nil
}

// checkPathResolves refuses a relative path with nothing to resolve against.
//
// Otherwise the request builds fine and fails on the first click, which is the
// shape of error klyft exists to catch earlier.
func (v *validator) checkPathResolves(r *Request) {
	path := strings.TrimSpace(string(r.Send.Path))
	if v.cfg.globalFailed || v.cfg.Global.API.BaseURL != "" || path == "" {
		return
	}
	if pathMayBeAbsolute(path) {
		return
	}

	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     r.File,
		Summary:  fmt.Sprintf("path %q is relative and there is no base_url", path),
		Detail:   "A relative path has nothing to resolve against, so this request\ncannot be sent.",
		Hint:     "Set base_url in " + GlobalFile + ", or write the full URL into the path.",
	})
}

// maskExpressions blanks the inside of every expression so a path can be
// classified by its shape rather than its text.
//
// An expression body may contain any character, including the / ? and # that
// decide where an authority ends and the : that opens one. Those belong to the
// expression, not to the URL, and reading them as structure is how
// "ht{{ a ? 'tp' : 'tp' }}://elsewhere" passed for a relative path. Length and
// delimiters are preserved, so an index into the result indexes the original.
func maskExpressions(path string) string {
	out := []byte(path)
	for i := 0; i < len(out); {
		open := strings.Index(path[i:], exprOpen)
		if open < 0 {
			break
		}
		open += i
		body := open + len(exprOpen)

		end := strings.Index(path[body:], exprClose)
		if end < 0 {
			// Never closed. Compiling refuses it, but until then nothing inside
			// may be read as structure either.
			for j := body; j < len(out); j++ {
				out[j] = 'x'
			}
			break
		}
		end += body
		for j := body; j < end; j++ {
			out[j] = 'x'
		}
		i = end + len(exprClose)
	}
	return string(out)
}

// schemePosition returns the index of the "://" that makes a path absolute, or
// -1 when there is none.
//
// Only one with no /, ? or # before it counts: a "://" further along is
// somebody else's URL being carried as a path segment or a query parameter.
func schemePosition(path string) int {
	masked := maskExpressions(path)
	scheme := strings.Index(masked, "://")
	if scheme < 0 || strings.ContainsAny(masked[:scheme], "/?#") {
		return -1
	}
	return scheme
}

// pathMayBeAbsolute reports whether a path could resolve on its own.
//
// Separate from authorityIsDynamic below, which asks the different question of
// whether an expression lands in the host.
func pathMayBeAbsolute(path string) bool {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, exprOpen) {
		return true
	}
	return schemePosition(path) >= 0
}

// checkWireExpr scope-checks one wire expression, refusing a credential when
// the request does not certainly stay on the base URL.
//
// Compiled once: calling the scope check separately would report a syntax error
// in the same expression twice.
func (v *validator) checkWireExpr(file, where string, e Expr, scope *Scope, offBase bool) {
	t := v.expr(file, where, e)
	if t == nil {
		return
	}
	if offBase && readsCredential(t) {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  where + " reads a credential, and this request does not stay on the base URL",
			Detail: "klyft withholds credentials from another host, but a wire block that\n" +
				"reads one writes it wherever the request goes, which defeats that.",
			Hint: "Point the path at the base URL, or drop the credential from this block.",
		})
	}
	// Allowed here so the refusal above is the only thing reported.
	v.checkScope(file, where, t, scope, BuiltinCredential)
}

// A dynamic authority can leave any base. For literal absolute URLs we
// need a decoded global file to make the comparison.
func (v *validator) pathMayLeaveBase(r *Request) bool {
	path := string(r.Send.Path)
	if authorityIsDynamic(path) {
		return true
	}
	// The authority is literal, so it is complete before any expression.
	if cut := strings.Index(path, exprOpen); cut >= 0 {
		path = path[:cut]
	}
	target, err := url.Parse(path)
	if err != nil {
		return true
	}
	if !target.IsAbs() || v.cfg.globalFailed {
		return false
	}
	base, err := url.Parse(v.cfg.Global.API.BaseURL)
	if err != nil || !base.IsAbs() {
		return true
	}
	return !SameOrigin(base, target)
}

// readsCredential reports whether an expression reads a credential. One place,
// because both callers are security gates: if the dependency list ever changed
// granularity, one would be updated and the other would keep passing tokens.
func readsCredential(t *eval.Template) bool {
	return t != nil && slices.Contains(t.Deps(), BuiltinCredential)
}

// SameOrigin reports whether two URLs address the same host over the same
// scheme.
//
// Exported because the loader decides from it whether a wire block may name a
// credential, and the builder decides from it whether to attach one. If those
// two ever learned different rules, a config would verify clean and behave
// differently.
func SameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// checkPathAuthority looks at whether an expression decides which host is
// called, rather than only which resource.
//
// A dynamic host plus a named credential lets a run-time value pick where the
// token goes. See Send.Credential for the rule that names it opts out of.
func (v *validator) checkPathAuthority(r *Request) {
	if !authorityIsDynamic(string(r.Send.Path)) {
		return
	}

	// len, not nil: `credential = []` decodes to an empty slice and means send
	// nothing, so it has no token to put anywhere.
	if len(r.Send.Credential) > 0 {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     r.File,
			Summary:  "path chooses its host with an expression, and the request names credentials",
			Detail: "Naming credentials sends them whatever host the path resolves to, and\n" +
				"an expression means that host is decided when the request runs.",
			Hint: "Write the host into the path, or drop the credential list and let the base URL rule apply.",
		})
		return
	}

	v.diags.Add(Diagnostic{
		Severity: SeverityWarning,
		File:     r.File,
		Summary:  "path chooses its host with an expression",
		Detail: "Whatever the expression resolves to is what klyft connects to, which\n" +
			"is worth being sure of when the value comes from a form or a response.",
		Hint: "If the host is fixed, write it into the path.",
	})
}

// authorityIsDynamic reports whether an expression lands in the authority:
// everything between "://" and the next / ? or #, userinfo and port included.
// A relative path has none.
func authorityIsDynamic(path string) bool {
	open := strings.Index(path, exprOpen)
	if open < 0 {
		return false
	}

	scheme := schemePosition(path)
	if scheme < 0 {
		// Relative, unless the whole value is an expression, which could render
		// its own scheme and host.
		return strings.HasPrefix(strings.TrimSpace(path), exprOpen)
	}
	if open < scheme {
		// The expression is in the scheme, so it decides how the rest is read:
		// "htt{{ p }}://elsewhere" is an absolute URL nothing here can see.
		return true
	}

	rest := maskExpressions(path)[scheme+len("://"):]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	return strings.Contains(rest[:end], exprOpen)
}

// checkPoll validates the block that makes a request async.
func (v *validator) checkPoll(r *Request, scope *Scope) {
	file := r.File
	p := r.Poll

	target, ok := v.cfg.Request[p.Use]
	switch {
	case p.Send != nil:
		outer := scope.Clone()
		for _, name := range ResponseBuiltins {
			outer.Declare(name, fromResponse)
		}
		v.checkExchange(&Request{File: file, Send: *p.Send, Inline: true}, outer)
	case p.Use == "":
		v.diags.Errorf(file, 0, "poll block names no request to poll with")
	case !ok && v.failedUnit(DirRequests, p.Use):
		// The target already has a load error.
	case !ok:
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("poll uses request %q, which does not exist", p.Use),
			Hint:     hintNearest(p.Use, sortedRequestIDs(v.cfg)),
		})
	case !r.Inline && p.Use == r.ID:
		v.diags.Errorf(file, 0, "poll uses this same request, which would never terminate")
	case target.Poll != nil:
		// Each attempt sends one request. A nested poll's final response
		// would never be available to the target's output expressions.
		v.diags.Errorf(file, 0, "poll uses request %q, which has its own poll block", p.Use)
	}

	if p.Until.IsZero() {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  "poll block has no until condition",
			Detail:   "Without one klyft cannot know when the operation has finished,\nand would poll until the timeout every time.",
		})
	}

	// Poll wiring runs after the first call, so it may read that response.
	v.checkUseInputs(file, "poll", target, p.Input, scope, ResponseBuiltins...)

	// The conditions read the poll result, not the original response.
	v.checkExprInScope(file, "poll until", p.Until, scope, PollBuiltins...)
	v.checkExprInScope(file, "poll success", p.Success, scope, PollBuiltins...)
	v.checkExprInScope(file, "poll error", p.Error, scope, PollBuiltins...)
}

// refuseSuppliedName refuses a declaration that takes a name klyft already
// supplies in the same file.
//
// Both an input and an output are names the author will read back later, and
// the builtin wins wherever they meet: an input named `credential` broke the
// credential's own wrapper, and an output named `response` loses to the parsed
// body in every expression that follows it. The mistake is silent either way.
func (v *validator) refuseSuppliedName(file, what, name string) {
	if !slices.Contains(RequestBuiltins, name) {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  fmt.Sprintf("%s %q is a name klyft supplies", what, name),
		Detail:   "Reserved here: " + strings.Join(RequestBuiltins, ", ") + ".",
		Hint:     "Call the " + what + " something else.",
	})
}

// noteCredentialVariable says when an input reads the environment variable a
// credential reads.
//
// Every check that keeps a credential in its place watches `credential.<name>`.
// Through `env` the same secret arrives as an ordinary value, free to go to any
// host or onto a page, and none of those checks can see it. A warning and not a
// refusal: naming the variable twice is a deliberate line in the config, and
// klyft does not decide the author meant something else.
func (v *validator) noteCredentialVariable(file, name, variable string) {
	if variable == "" {
		return
	}
	for i := range v.cfg.Global.Credential {
		c := &v.cfg.Global.Credential[i]
		if c.Env != variable {
			continue
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityWarning,
			File:     file,
			Summary: fmt.Sprintf("input %q reads the variable credential %q reads",
				name, c.Name),
			Detail: "klyft attaches a credential itself and checks every place one could\n" +
				"leave. Held in an input it is an ordinary value, and none of that applies.",
			Hint: "Intended for a token the API wants somewhere klyft does not put it. " +
				"If not, name a different variable.",
		})
	}
}

// checkInputDecls validates an [input] block, declaring each name as it goes.
func (v *validator) checkInputDecls(file string, in map[string]InputDecl, order []string, scope *Scope) {
	for _, name := range order {
		decl := in[name]
		v.refuseSuppliedName(file, "input", name)
		v.noteCredentialVariable(file, name, decl.Env)
		where := fmt.Sprintf("input %q default", name)
		v.checkScope(file, where, v.exprOf(file, where, decl.Default), scope)
		v.declare(file, scope, name, fromInput)
	}
}

// ResultNames lists the builtins in scope after this request completes.
func (r *Request) ResultNames() []string {
	if r.Poll != nil {
		return PollBuiltins
	}
	return ResponseBuiltins
}
