package config

import (
	"fmt"
	"slices"
	"strings"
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
	scope := NewScope()

	// No credential in an input. The wire blocks below read one directly, which
	// is the whole use for it, and an input that reads one launders it into a
	// name everything downstream may read: an [output] naming that input is
	// legal, so the token reaches the caller's scope, a widget, and the browser.
	// The refusal on [meta] reading a credential is defeated the same way.
	v.checkInputDecls(file, r.Input, scope)

	if r.Send.Path.IsZero() {
		v.diags.Errorf(file, 0, "request has no path")
	}

	v.checkPathAuthority(r)
	v.checkPathResolves(r)

	// The wire block sees the inputs and nothing else: it runs before any
	// response exists.
	v.checkExprInScope(file, "path", r.Send.Path, scope, BuiltinCredential)
	v.checkValueMap(file, "header", r.Send.Header, scope, BuiltinCredential)
	v.checkValueMap(file, "query", r.Send.Query, scope, BuiltinCredential)
	v.checkValueMap(file, "body", r.Send.Body, scope, BuiltinCredential)
	// Not the credential: disabled and success are evaluated over the request's
	// own inputs, which the executor builds with the credential left out, so a
	// name allowed here would be missing there.
	v.checkExprInScope(file, "disabled", r.Disabled, scope)

	// success and output run after the call, so they may read the response.
	v.checkExprInScope(file, "success", r.Send.Success, scope, BuiltinResponse)
	for _, name := range sortedMapKeys(r.Output) {
		v.checkExprInScope(file, fmt.Sprintf("output %q", name), r.Output[name], scope, BuiltinResponse)
	}

	v.checkMeta(r, scope)

	if r.Send.Poll != nil {
		v.checkPoll(r, scope)
	}
}

// checkMeta scope-checks meta the same way as an output, against the request's
// inputs and its response. A credential is rejected outright.
func (v *validator) checkMeta(r *Request, scope *Scope) {
	for _, name := range r.MetaOrder {
		expr, ok := r.Meta[name]
		if !ok {
			continue
		}
		where := fmt.Sprintf("meta %q", name)

		t := v.exprOf(r.File, where, Value{Expr: expr})
		if t == nil {
			continue
		}
		if slices.Contains(t.Deps(), BuiltinCredential) {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     r.File,
				Summary:  where + " reads a credential",
				Detail: "Meta is shown in the run panel, sent in the run JSON and kept in the\n" +
					"browser's storage. A credential named here would outlive the run.",
				Hint: "Describe what the request did, not what it authenticated with.",
			})
			continue
		}
		v.checkScope(r.File, where, t, scope, BuiltinResponse)
	}
}

// checkPathResolves refuses a relative path with nothing to resolve against.
//
// Otherwise the request builds fine and fails on the first click, which is the
// shape of error klyft exists to catch earlier.
func (v *validator) checkPathResolves(r *Request) {
	path := strings.TrimSpace(string(r.Send.Path))
	if v.cfg.Global.API.BaseURL != "" || path == "" {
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

// pathMayBeAbsolute reports whether a path could resolve on its own.
//
// A "://" further along is somebody else's URL being carried as a parameter, so
// only one in the scheme position counts. Separate from authorityIsDynamic
// below, which asks the different question of whether an expression lands in
// the host.
func pathMayBeAbsolute(path string) bool {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, exprOpen) {
		return true
	}
	scheme := strings.Index(path, "://")
	return scheme >= 0 && !strings.ContainsAny(path[:scheme], "/?#")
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

	scheme := strings.Index(path, "://")
	if scheme < 0 || scheme > open {
		// No "://" before it means the expression could render the scheme and
		// host itself.
		return strings.HasPrefix(strings.TrimSpace(path), exprOpen)
	}

	rest := path[scheme+len("://"):]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	return strings.Contains(rest[:end], exprOpen)
}

// checkPoll validates the block that makes a request async.
func (v *validator) checkPoll(r *Request, scope *Scope) {
	file := r.File
	p := r.Send.Poll

	target, ok := v.cfg.Request[p.Use]
	switch {
	case p.Use == "":
		v.diags.Errorf(file, 0, "poll block names no request to poll with")
	case !ok:
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("poll uses request %q, which does not exist", p.Use),
			Hint:     hintNearest(p.Use, sortedRequestIDs(v.cfg)),
		})
	case p.Use == r.ID:
		v.diags.Errorf(file, 0, "poll uses this same request, which would never terminate")
	case !target.IsSafe():
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("poll uses request %q, which is not a read", p.Use),
			Detail: "Polling asks whether an operation has finished, over and over.\n" +
				"A request that changes something would do it on every attempt,\n" +
				"and it rides through the checks that keep writes out of a view\n" +
				"and out of a form redrawn on every keystroke.",
			Hint: "Point use at the request that reports the status.",
		})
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
	v.checkUseInputs(file, "poll", target, p.Input, scope, BuiltinResponse)

	// The conditions read the poll result, not the original response.
	v.checkExprInScope(file, "poll until", p.Until, scope, BuiltinPoll, BuiltinResponse)
	v.checkExprInScope(file, "poll success", p.Success, scope, BuiltinPoll, BuiltinResponse)
	v.checkExprInScope(file, "poll error", p.Error, scope, BuiltinPoll, BuiltinResponse)
}

// checkInputDecls validates an [input] block, declaring each name as it goes.
//
// Sorted and incremental, because that is the order the value is resolved in:
// a default may read a sibling declared before it and not one after.
//
// A form's answers to its own inputs are evaluated against the step's wiring,
// where no credential is in scope, so the caller says whether one may be read.
func (v *validator) checkInputDecls(
	file string, in map[string]InputDecl, scope *Scope, builtins ...string,
) {
	for _, name := range sortedMapKeys(in) {
		decl := in[name]

		if decl.Env != "" && !decl.Value.IsZero() {
			v.diags.Errorf(file, 0, "input %q sets both env and value", name)
		}
		for _, part := range []struct {
			what string
			val  Value
		}{{"default", decl.Default}, {"value", decl.Value}} {
			where := fmt.Sprintf("input %q %s", name, part.what)
			if t := v.exprOf(file, where, part.val); t != nil {
				v.checkScope(file, where, t, scope, builtins...)
			}
		}
		scope.Declare(name, fromInput)
	}
}
