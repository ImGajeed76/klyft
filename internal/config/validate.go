package config

import (
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"

	"github.com/ImGajeed76/klyft/internal/theme"
)

// Validate checks a loaded config and reports every problem it can find.
//
// This is where klyft earns the constraints it imposes elsewhere. Because
// blocks run top to bottom and every unit declares its interface, the set of
// names in scope at any point is knowable here, so a request wired to a value
// that does not exist yet is caught before anything runs.
//
// Like Load, it collects rather than stopping at the first problem.
func Validate(cfg *Config) Diagnostics {
	return validateLoaded(cfg, nil)
}

// Only a file with a load error can explain an otherwise missing reference.
// Match the full file path, so a typo elsewhere still has its own diagnostic.
func validateLoaded(cfg *Config, loadErrors Diagnostics) Diagnostics {
	var diags Diagnostics

	v := &validator{cfg: cfg, diags: &diags}
	if loadErrors.HasErrors() {
		v.broken = make(map[string]bool)
		for _, d := range loadErrors {
			if d.Severity == SeverityError {
				v.broken[d.File] = true
			}
		}
	}

	if !cfg.globalFailed {
		v.checkGlobal()
	}
	for _, id := range sortedRequestIDs(cfg) {
		v.checkRequest(cfg.Request[id])
	}
	for _, id := range sortedFormIDs(cfg) {
		v.checkForm(cfg.Form[id])
	}
	for _, id := range sortedKlyftIDs(cfg) {
		v.checkKlyft(cfg.Klyft[id])
	}
	for _, id := range sortedViewIDs(cfg) {
		v.checkView(cfg.View[id])
	}

	return diags
}

func (v *validator) failedUnit(kind, id string) bool {
	if len(v.broken) == 0 || id == "" || path.Clean(id) != id || path.IsAbs(id) {
		return false
	}
	ns, name := path.Split(id)
	return v.broken[path.Join(ns, kind, name+".toml")]
}

type validator struct {
	broken  map[string]bool
	capture map[string][]string
	cfg     *Config
	diags   *Diagnostics
}

// expr compiles one expression from config, reporting a located error.
// It returns nil when the expression was omitted or failed to compile.
func (v *validator) expr(file, where string, e Expr) *eval.Template {
	if e.IsZero() {
		return nil
	}
	t, err := eval.Compile(string(e))
	if err != nil {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s: %v", where, err),
		})
		return nil
	}
	if v.cfg.globalFailed {
		return t
	}
	for _, key := range t.MemberNames(BuiltinGlobal) {
		if _, ok := v.cfg.Global.Constants[key]; !ok {
			v.diags.Errorf(file, 0, "%s reads unknown global constant %q", where, key)
		}
	}
	return t
}

// checkScope reports any name an expression reads that is not in scope.
func (v *validator) checkScope(file, where string, t *eval.Template, scope *Scope, builtins ...string) {
	if t == nil {
		return
	}
	allowed := make(map[string]bool, len(builtins))
	for _, b := range builtins {
		allowed[b] = true
	}

	for _, dep := range t.Deps() {
		if dep == BuiltinGlobal || allowed[dep] {
			continue
		}
		if origin, ok := scope.names[dep]; ok {
			// Inline poll sends see the response from the first request.
			// Only caller bindings need to travel with the button.
			if v.capture != nil && origin != fromResponse {
				v.captureRead(dep, t)
			}
			continue
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s reads %q, which is not in scope here", where, dep),
			Detail:   inScopeDetail(scope),
			Hint:     v.suggestName(dep, scope, allowed),
		})
	}
}

// inScopeDetail renders what a reader can use instead.
func inScopeDetail(scope *Scope) string {
	if scope.Len() == 0 {
		return "Nothing is in scope at this point."
	}
	return "in scope here:  " + strings.Join(scope.Names(), "  ")
}

// suggestName offers the closest available name, which turns a rejection into a
// fix when the cause is a typo.
func (v *validator) suggestName(want string, scope *Scope, builtins map[string]bool) string {
	candidates := scope.Names()
	for b := range builtins {
		candidates = append(candidates, b)
	}
	slices.Sort(candidates)
	return hintNearest(want, candidates)
}

// checkBaseURL refuses a base carrying parts a request would silently discard.
//
// A request joins only the base's scheme, host and path, so a query or fragment
// here is dropped without a word and an api_key put in the query reaches
// nothing.
func (v *validator) checkBaseURL(file, raw string) {
	if raw == "" {
		return
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		v.diags.Errorf(file, 0, "base_url is not a valid URL: %v", err)
		return
	}

	for _, part := range []struct{ name, value, hint string }{
		{"a query", parsed.RawQuery, "For an API key, use a credential with attach = \"query\"."},
		{"a fragment", parsed.Fragment, "Drop it; it is never sent."},
	} {
		if part.value == "" {
			continue
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  "base_url carries " + part.name + ", which no request would send",
			Detail:   "Requests join their own path onto the scheme, host and path only.",
			Hint:     part.hint,
		})
	}
}

// checkGlobal validates klyft.toml.
func (v *validator) checkGlobal() {
	g := &v.cfg.Global
	file := GlobalFile

	v.checkData(file, "global", g.Constants)
	v.checkTheme(file, g.Theme)
	v.checkBaseURL(file, g.API.BaseURL)

	// A written zero would fall through to the default, serving a port the
	// config did not ask for. Absent and written-but-unusable are different
	// things, which is the distinction Duration already draws for "0s".
	if g.PortWritten {
		v.checkPort(file, g.Server.Port)
	}

	credentials := make(map[string]bool, len(g.Credential))
	for i := range g.Credential {
		c := &g.Credential[i]
		switch {
		case c.Name == "":
			v.diags.Errorf(file, 0, "credential %d has no name", i+1)
		case credentials[c.Name]:
			v.diags.Errorf(file, 0, "duplicate credential %q", c.Name)
		default:
			credentials[c.Name] = true
		}

		// Two sources contradict each other, and klyft would have to pick one.
		// It picks env, so the unlock screen asks a question whose answer is
		// then discarded, and with the variable unset the instance never
		// unlocks at all.
		if c.Input && c.Env != "" {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("credential %q both asks and reads the environment", c.Name),
				Detail: "input asks the visitor and env reads a variable. klyft cannot do\n" +
					"both, so one of them would be a line that does nothing.",
				Hint: "Keep input = true to ask, or env to read it, not both.",
			})
		}

		if !c.Input && c.Env == "" {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("credential %q has no source", c.Name),
				Detail:   "Set input = true to ask the visitor for it, or env = \"...\" to read it\nfrom the environment.",
			})
		}

		v.checkCredential(file, c)

		// The wrapper around the secret, rendered every time a request attaches
		// this credential. Unchecked, a mistake here surfaces on the first call
		// a visitor makes rather than at load.
		//
		// Only credential is in scope: the block is global, so it cannot know
		// which request is attaching it or what that request declared.
		credScope := NewScope()
		v.checkExprInScope(file, fmt.Sprintf("credential %q value", c.Name),
			c.Value, credScope, BuiltinCredential)
	}

	// A config with nothing in the sidebar loads, starts, and presents no way to
	// reach anything. Nothing about that is an error, which is exactly why it
	// needs saying: the failure is that klyft looks fine and does nothing.
	if len(g.Sidebar) == 0 && !v.broken[GlobalFile] {
		v.diags.Add(Diagnostic{
			Severity: SeverityWarning,
			File:     file,
			Summary:  "no sidebar entries, so nothing is reachable",
			Detail:   "klyft will start, but every page is a dead end.",
			Hint:     "Add a [[sidebar]] block pointing at a view or a klyft.",
		})
	}

	for i := range g.Sidebar {
		v.checkSidebarEntry(file, i, &g.Sidebar[i])
	}
}

// Prompt settings and attachment are independent of the credential's name.
func (v *validator) checkCredential(file string, c *Credential) {
	if c.Type != "" && (!c.Input || (c.Type != "text" && c.Type != "secret")) {
		v.diags.Errorf(file, 0, "credential %q type requires input = true and must be text or secret", c.Name)
	}
	switch c.Attach {
	case AttachHeader:
		if c.Header == "" {
			v.diags.Errorf(file, 0, "credential %q attaches to a header but names none", c.Name)
		}
	case AttachCookie:
		if c.Cookie == "" {
			v.diags.Errorf(file, 0, "credential %q attaches to a cookie but names none", c.Name)
		}
	case AttachQuery:
		if c.Query == "" {
			v.diags.Errorf(file, 0, "credential %q attaches to a query parameter but names none", c.Name)
		}
	case "":
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("credential %q does not say where to attach", c.Name),
			Detail:   "Set attach to one of: header, cookie, query.",
		})
	default:
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("credential %q has unknown attach %q", c.Name, c.Attach),
			Hint:     hintNearest(string(c.Attach), attachNames()),
		})
	}
}

// checkSidebarEntry makes sure navigation points somewhere real.
func (v *validator) checkSidebarEntry(file string, i int, e *SidebarEntry) {
	where := fmt.Sprintf("sidebar entry %d", i+1)

	if e.Divider {
		if e.View != "" || e.Klyft != "" || e.Name != "" {
			v.diags.Warnf(file, 0, "%s is a divider, so its other settings are ignored", where)
		}
		return
	}

	v.checkIcon(file, where, e.Icon)

	switch {
	case e.View != "" && e.Klyft != "":
		v.diags.Errorf(file, 0, "%s points at both a view and a klyft", where)
	case e.View != "":
		if _, ok := v.cfg.View[e.View]; !ok && !v.failedUnit(DirViews, e.View) {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s points at view %q, which does not exist", where, e.View),
				Hint:     hintNearest(e.View, sortedViewIDs(v.cfg)),
			})
		}
	case e.Klyft != "":
		if k, ok := v.cfg.Klyft[e.Klyft]; ok {
			v.checkDeclaredInputs(file, where, k.Input, nil, NewScope(), k.File, queryInputs)
		} else if !v.failedUnit(DirKlyfts, e.Klyft) {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s points at klyft %q, which does not exist", where, e.Klyft),
				Hint:     hintNearest(e.Klyft, sortedKlyftIDs(v.cfg)),
			})
		}
	default:
		v.diags.Errorf(file, 0, "%s points at nothing", where)
	}
}

// sorted*IDs give deterministic iteration over the config's maps.
func sortedRequestIDs(cfg *Config) []string { return sortedMapKeys(cfg.Request) }
func sortedFormIDs(cfg *Config) []string    { return sortedMapKeys(cfg.Form) }
func sortedKlyftIDs(cfg *Config) []string   { return sortedMapKeys(cfg.Klyft) }
func sortedViewIDs(cfg *Config) []string    { return sortedMapKeys(cfg.View) }

func sortedMapKeys[T any](m map[string]T) []string {
	return slices.Sorted(maps.Keys(m))
}

// checkPort refuses a port klyft cannot listen on.
//
// The range as well as the sign: 70000 verified clean and then failed at bind
// with "invalid port", which is exactly the surprise load time exists to catch.
func (v *validator) checkPort(file string, port int) {
	const highest = 65535
	if port > 0 && port <= highest {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  fmt.Sprintf("port %d is not a port klyft can listen on", port),
		Detail:   "A port runs from 1 to " + strconv.Itoa(highest) + ".",
		Hint:     "Omit the key to take the default of 55938.",
	})
}

// checkTheme rejects a theme klyft cannot render.
//
// At load rather than at render, because the failure mode otherwise is a page
// that quietly comes back in the default colours and leaves someone hunting for
// a typo in a colour name.
//
// A preset naming something klyft has no answer for is a warning, not an error.
// The parts it can honour still work, and refusing to start because a design
// asked for a font would be a worse trade than saying so and carrying on.
func (v *validator) checkTheme(file string, t ThemeConfig) {
	resolved, ignored, err := theme.Resolve(t.Preset, t.BaseColor, t.Accent, t.Radius)
	if err != nil {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  err.Error(),
			Detail:   "A preset code is the string shadcn's theme picker produces, such as b3Z38FSGjA.",
			Hint:     "Drop the preset and name base_color, accent and radius instead.",
		})
		return
	}

	for _, e := range resolved.Validate() {
		summary, detail, _ := strings.Cut(e.Error(), ", want one of: ")
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  "theme " + summary,
			Detail:   "Known values: " + detail,
		})
	}

	if len(ignored) > 0 {
		v.diags.Warnf(file, 0,
			"the preset asks for %s, which klyft does not have; the rest of it applies",
			strings.Join(ignored, ", "))
	}
}
