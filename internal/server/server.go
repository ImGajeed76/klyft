// Package server serves klyft's web interface.
//
// A klyft holds no accounts of its own. The visitor supplies whatever
// credentials the config declares as inputs, klyft keeps them in an httpOnly
// cookie and forwards them upstream, and the upstream decides what they may do.
// There is no authorization logic here to get wrong.
package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/theme"
	"github.com/ImGajeed76/klyft/internal/web"
)

// Options configures a server.
type Options struct {
	Config *config.Config
	Logger *slog.Logger

	// Root is the config directory, so a reload can re-read it.
	Root string

	// FixedUpstream pins every generation of a simulated project to one API.
	FixedUpstream *url.URL
}

// Server is klyft's HTTP interface.
type Server struct {
	live   live
	root   string
	log    *slog.Logger
	tmpl   *web.Templates
	runs   *RunStore
	opts   Options
	router *http.ServeMux

	// elementIDs numbers the DOM ids klyft invents for elements that refer to
	// each other by id. Unique within one page is the whole requirement, so two
	// renders may number differently: each pair is swapped in together.
	elementIDs atomic.Uint64
}

// nextElementID returns an id nothing else on the page holds.
func (s *Server) nextElementID(kind string) string {
	return kind + "-" + strconv.FormatUint(s.elementIDs.Add(1), 36)
}

// conf and exprCache read the configuration in force.
//
// Accessors rather than fields, so a reload can replace the whole thing without
// every handler having to know that it can change. A handler that reads conf()
// once and uses it throughout sees a consistent config even if a reload lands
// mid-request.
func (s *Server) conf() *config.Config   { return s.live.Config() }
func (s *Server) exprCache() *eval.Cache { return s.live.Cache() }

// New builds a server over a loaded config.
func New(opts Options) (*Server, error) {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}

	s := &Server{
		root:   opts.Root,
		log:    log,
		tmpl:   web.NewTemplates(),
		runs:   NewRunStore(),
		opts:   opts,
		router: http.NewServeMux(),
	}
	s.live.Swap(opts.Config)

	// Parsing at startup rather than on the first request that happens to hit a
	// broken template.
	if err := s.tmpl.Check(); err != nil {
		return nil, err
	}

	s.routes()
	return s, nil
}

func (s *Server) routes() {
	s.router.Handle("GET "+web.AssetPrefix, web.AssetHandler())

	s.router.HandleFunc("GET /favicon.svg", s.handleFavicon)
	s.router.HandleFunc("GET /{$}", s.handleIndex)
	s.router.HandleFunc("GET /views/{id...}", pageOnly(s.handleView))
	s.router.HandleFunc("POST /views/{id...}", sameSiteOnly(s.handleView))
	s.router.HandleFunc("GET /klyfts/{id...}", s.routeKlyft)
	s.router.HandleFunc("POST /klyfts/{id...}", sameSiteOnly(s.routeKlyft))
	s.router.HandleFunc("GET /unlock", s.handleUnlockForm)
	s.router.HandleFunc("POST /unlock", sameSiteOnly(s.handleUnlockSubmit))
	s.router.HandleFunc("POST /once/{run}/{index}", sameSiteOnly(s.handleClaim))
	s.router.HandleFunc("POST /forget", sameSiteOnly(s.handleForget))
	s.router.HandleFunc("POST "+themePath, sameSiteOnly(s.handleTheme))
	s.router.HandleFunc("POST "+web.RunPanelPath, sameSiteOnly(s.handleRunPanel))
	s.router.HandleFunc("POST /inline/{request...}", sameSiteOnly(s.handleInline))
	s.router.HandleFunc("POST /actions/{request...}", sameSiteOnly(s.handleAction))
}

// The Sec-Fetch-* words klyft reads, spelled once. Two middlewares decide from
// the same vocabulary, and a browser's answer means nothing if they disagree
// about how it is written.
const (
	fetchSameOrigin = "same-origin"
	fetchNone       = "none"
	fetchNavigate   = "navigate"
	fetchDocument   = "document"
)

// sameSiteOnly refuses a post that another site caused the browser to make.
//
// klyft has no session to hang a CSRF token on, so this reads what the browser
// already tells it. SameSite=Strict on the credential cookie was the only
// defence before, and it is no defence at all when the credentials come from
// `env`: nothing is asked of the visitor, so every request looks unlocked.
func sameSiteOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
			if !fetchSiteIsOwn(site) {
				http.Error(w, refusedCrossSite, http.StatusForbidden)
				return
			}
		} else if !originMatchesHost(r) {
			http.Error(w, refusedCrossSite, http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// refusedCrossSite is what both middlewares say, so a reader who sees it in a
// log or a network pane finds one answer.
const refusedCrossSite = "refused a cross-site request"

// maxFormBytes bounds any form klyft reads.
//
// Every one of them is small: a handful of answers, a theme word, or the run
// history, whose own cap on how many runs it will read is only knowable after
// parsing. A megabyte is far above all of them.
//
// Not a guard against the visitor, who can already reach everything this
// instance can. It is that reading an unbounded body is work klyft does before
// it knows what it was asked for.
const maxFormBytes = 1 << 20

// readForm parses a posted form, bounded. One function so a new endpoint
// cannot quietly be the unbounded one.
func readForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	return r.ParseForm()
}

// fetchSiteIsOwn reports whether the browser called this klyft's own request.
//
// One predicate, because both middlewares decide from it. Two spellings would
// be two answers to a security question, and nothing would fail.
//
// same-site counts as another site: the cookie is shared across a registrable
// domain, so a neighbouring subdomain reaches it even though the browser does
// not call that cross-site.
func fetchSiteIsOwn(site string) bool {
	return site == fetchSameOrigin || site == fetchNone
}

// isSpeculative reports whether the browser is guessing rather than being told.
//
// A prefetch sends the same Mode and Dest as a real navigation, so without this
// the navigation exception readmits the thing it was written to exclude: a page
// can list a klyft in its speculation rules and have the browser draw it, with
// no click and nothing on screen. The header is the only thing that separates
// the two.
//
// Any value, not just "prefetch": prerender is the same argument, and a word
// klyft has not heard of is not a reason to treat a guess as a person.
func isSpeculative(r *http.Request) bool {
	return r.Header.Get("Sec-Purpose") != "" ||
		// What Chrome sent before Sec-Purpose, still emitted by some clients.
		strings.EqualFold(r.Header.Get("Purpose"), "prefetch")
}

// originMatchesHost is the fallback for a browser that sends no Sec-Fetch-Site.
//
// Origin is absent on a same-origin form post from some of them, so only a
// mismatch is a refusal; a missing one leaves a command-line client working.
//
// Host only, deliberately. klyft serves plain HTTP, so behind a proxy
// terminating TLS the browser's origin is https and klyft's is not.
func originMatchesHost(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

// pageOnly refuses a GET that another site made for a subresource.
//
// Drawing a view or a step runs the config's request blocks, and klyft cannot
// tell a read from a write: a GET deletes things in plenty of APIs, and a klyft
// takes its step 0 values from the query. So `<img src="http://klyft/klyfts/x
// ?target=y">` on any page a person visits fires that work, with no click and
// nothing to see. sameSiteOnly covers the same hole on every POST; this is the
// GET half of it.
//
// A navigation is still allowed from anywhere, because a link to a klyft in a
// chat window is an ordinary way to reach one and the person following it sees
// what happens. An image, a script, a stylesheet or an iframe is not that, and
// no legitimate one of those addresses a view.
func pageOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site := r.Header.Get("Sec-Fetch-Site")
		switch {
		// Nothing said, so ask the other question before taking silence for
		// consent. A cors-mode request carries Origin without Sec-Fetch-Site on
		// an older browser, and that pair is worth catching.
		//
		// It does not close the hole, and the limit is worth knowing. A no-cors
		// GET, which is what an image tag makes, carries no Origin at all; and
		// browsers send Sec-Fetch-* only to origins they consider potentially
		// trustworthy, which is any https origin and plain http on loopback, but
		// not plain http at a LAN address. Bound that way klyft is handed
		// nothing and cannot tell a page's image from a command line. TLS is
		// what restores the headers, and with them this whole guard.
		case site == "":
			if !originMatchesHost(r) {
				http.Error(w, refusedCrossSite, http.StatusForbidden)
				return
			}
		case fetchSiteIsOwn(site):
			// klyft's own page, or a typed address.
		case r.Header.Get("Sec-Fetch-Mode") == fetchNavigate &&
			r.Header.Get("Sec-Fetch-Dest") == fetchDocument &&
			!isSpeculative(r):
			// A person following a link, who will see the page it draws.
		default:
			http.Error(w, refusedCrossSite, http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	nonce := newNonce()
	setSecurityHeaders(w, nonce)

	if !s.hostAllowed(r.Host) {
		http.Error(w, "refused a request for another host", http.StatusMisdirectedRequest)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), nonceKey{}, nonce))
	if s.log.Enabled(r.Context(), slog.LevelDebug) {
		// The matched route pattern omits actual paths, query values and form data.
		start := time.Now()
		defer func() { s.log.Debug("HTTP request", "route", r.Pattern, "elapsed", time.Since(start)) }()
	}
	s.router.ServeHTTP(w, r)
}

// hostAllowed refuses a request addressed to a name this instance is not.
//
// This is what closes DNS rebinding. A page on evil.example whose name is made
// to resolve to 127.0.0.1 becomes same-origin with a klyft on loopback, so the
// Sec-Fetch-Site check passes and the page can both act and read the answers.
// The one thing it cannot forge is the Host header, which still says
// evil.example.
//
// Only enforced while klyft is on loopback. A wider bind is already a decision
// the operator made, and reaching such an instance through a proxy means
// arriving under a name only they know.
func (s *Server) hostAllowed(host string) bool {
	if s.conf().Global.BindsBeyondLoopback() {
		return true
	}

	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	return name == "" || config.IsLoopbackHost(name)
}

// nonceKey carries the per-response script nonce from the header to the page
// that has to repeat it.
type nonceKey struct{}

// newNonce returns a value for one response's inline script.
//
// A nonce rather than a hash of the script: the inline block is written in a
// template, and a hash would be a constant somewhere else that silently stops
// matching the day someone edits it.
func newNonce() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// Without a usable nonce the safe answer is a policy that admits no
		// inline script at all, rather than one with a guessable hole.
		return ""
	}
	// URL alphabet, so the value never needs HTML escaping in the attribute
	// that has to repeat it exactly.
	return base64.RawURLEncoding.EncodeToString(buf[:])
}

// setSecurityHeaders states what a klyft page is allowed to do.
//
// klyft embeds every asset and talks to nothing but its own origin, so the
// policy can be strict without costing anything. frame-ancestors is the one
// that matters most: a klyft in someone else's iframe posts same-site, so the
// Sec-Fetch-Site check would pass and a click could be aimed at it.
//
// style-src allows inline, because a handful of attributes carry a computed
// transform or height. Those values come from the server, never from an
// upstream, and a style is not a script.
func setSecurityHeaders(w http.ResponseWriter, nonce string) {
	script := "'self'"
	if nonce != "" {
		script += " 'nonce-" + nonce + "'"
	}
	h := w.Header()
	h.Set("Content-Security-Policy", strings.Join([]string{
		"default-src 'self'",
		"script-src " + script,
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data:",
		"connect-src 'self'",
		"frame-ancestors 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"object-src 'none'",
	}, "; "))
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")

	// A half-finished flow travels in hidden inputs on every page, a secret the
	// visitor typed included, so none of it belongs in a disk cache.
	//
	// The two routes worth caching, hashed assets and the favicon, set their own
	// value over this.
	h.Set("Cache-Control", "no-store")
}

// handleIndex sends a visitor to the first thing the sidebar points at.
//
// There is no landing page of klyft's own: the config decides what this
// instance is for, and inventing a dashboard would be klyft having an opinion
// about content it knows nothing about.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if !s.hasCredentials(r) {
		http.Redirect(w, r, "/unlock", http.StatusSeeOther)
		return
	}

	cfg := s.conf()
	for i := range cfg.Global.Sidebar {
		if href := entryHref(&cfg.Global.Sidebar[i]); href != "" {
			http.Redirect(w, r, href, http.StatusSeeOther)
			return
		}
	}

	s.renderMessage(w, r, http.StatusOK, "Nothing configured",
		"This klyft has no sidebar entries yet.",
		"Add a [[sidebar]] block to klyft.toml pointing at a view or a klyft.")
}

// sidebarFor builds the navigation, marking the current location.
//
// One pointer for the whole walk, because a reload replaces the config
// wholesale: taking the length from one and an entry from the next reads past
// the end of a sidebar that just got shorter.
func (s *Server) sidebarFor(current string) []web.NavEntry {
	cfg := s.conf()
	out := make([]web.NavEntry, 0, len(cfg.Global.Sidebar))

	for i := range cfg.Global.Sidebar {
		e := &cfg.Global.Sidebar[i]
		if e.Divider {
			out = append(out, web.NavEntry{Divider: true})
			continue
		}

		entry := web.NavEntry{Name: e.Name, Icon: e.Icon, Href: entryHref(e)}
		switch {
		case e.View != "":
			if v, ok := cfg.View[e.View]; ok {
				fillEntry(&entry, viewTitle(v), v.Icon)
			}
		case e.Klyft != "":
			if k, ok := cfg.Klyft[e.Klyft]; ok {
				fillEntry(&entry, klyftTitle(k), k.Icon)
			}
		}
		entry.Active = entry.Href == current
		out = append(out, entry)
	}
	return out
}

// routeID preserves namespace separators while keeping characters such as
// #, ? and % in the file name. ServeMux decodes the path once for PathValue.
func routeID(id string) string {
	return (&url.URL{Path: id}).EscapedPath()
}

// entryHref is where a sidebar entry goes, or empty when it goes nowhere.
//
// One mapping, because the index redirects to the first entry that leads
// somewhere and the sidebar draws every one of them, and a third destination
// added to only one of those is a link the other never learns about.
func entryHref(e *config.SidebarEntry) string {
	switch {
	case e.Divider:
		return ""
	case e.View != "":
		return "/views/" + routeID(e.View)
	case e.Klyft != "":
		return "/klyfts/" + routeID(e.Klyft)
	}
	return ""
}

// fillEntry lets a view or klyft name and illustrate its own sidebar row.
//
// The entry still wins where it said something: one sidebar may point at a view
// twice under different names. Without this the title and icon a view declares
// were decoded and never read, so a config could say something that never
// happened.
func fillEntry(entry *web.NavEntry, title, icon string) {
	if entry.Name == "" {
		entry.Name = title
	}
	if entry.Icon == "" {
		entry.Icon = icon
	}
}

// page builds the shell every surface shares.
func (s *Server) page(r *http.Request, title, current string) web.Page {
	return web.Page{
		SiteTitle: s.conf().Global.TitleOrDefault(),
		Title:     title,
		Nonce:     nonceFrom(r),
		Theme:     themeFromCookie(r),
		ThemeCSS:  s.themeCSS(),
		Sidebar:   s.sidebarFor(current),
		CanForget: len(s.inputCredentials()) > 0 && s.hasCredentials(r),
		RunsOpen:  cookieIsSet(r, web.RunsOpenCookie),
		Runs:      seedRunPanel(),
	}
}

// nonceFrom returns the nonce this response's policy admits.
//
// Absent means the policy admitted none, so the script tag carries none either
// and the pair still agrees.
func nonceFrom(r *http.Request) string {
	nonce, ok := r.Context().Value(nonceKey{}).(string)
	if !ok {
		return ""
	}
	return nonce
}

// cookieIsSet reads a plain on/off preference the page wrote for itself.
//
// Absent means off, so a visitor who has never opened the panel gets the same
// shell as one who closed it.
func cookieIsSet(r *http.Request, name string) bool {
	c, err := r.Cookie(name)
	return err == nil && c.Value == "1"
}

// themeCSS renders the configured theme's token overrides.
//
// Rendered per page rather than cached: it is a map lookup and a string build
// over about thirty values, and a cache would have to be invalidated on reload,
// which is more machinery than the work it saves.
//
// A theme klyft cannot resolve produces nothing rather than an error. Loading
// already reported it, and a page that refuses to render because someone
// misspelled a colour would be a worse answer than one that renders in the
// default.
func (s *Server) themeCSS() template.CSS {
	c := s.conf().Global.Theme

	t, _, err := theme.Resolve(c.Preset, c.BaseColor, c.Accent, c.Radius)
	if err != nil {
		return ""
	}
	//nolint:gosec // G203: every byte comes from the embedded token tables,
	// selected by name. A config chooses which palette, never what is in it.
	return template.CSS(t.CSS())
}

// handleFavicon draws the mark for the browser tab.
//
// Generated rather than a file on disk, because its colour follows the
// configured theme and a static asset could not. Served unauthenticated: it is
// six rectangles and a colour, and a tab icon that only appears after unlocking
// would look like a broken instance.
func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	c := s.conf().Global.Theme
	t, _, err := theme.Resolve(c.Preset, c.BaseColor, c.Accent, c.Radius)

	primary, plate := "", ""
	if err == nil {
		primary, plate = t.PrimaryDark(), t.BackgroundDark()
	}

	w.Header().Set("Content-Type", "image/svg+xml")
	// A tab icon changes only when the config does, and a reload restarts the
	// process, so a short cache costs nothing and saves a request per page.
	w.Header().Set("Cache-Control", "public, max-age=300")
	//nolint:errcheck,gosec // a half-written favicon has nowhere to report to:
	// the status line is already sent and the tab simply keeps its old icon.
	w.Write([]byte(web.FaviconSVG(primary, plate)))
}

// themeFromCookie reads a stored preference.
//
// Returns empty when there is none, so the page renders no class and the
// browser decides before first paint. Guessing here and letting the client
// correct it is what produces a flash.
func themeFromCookie(r *http.Request) string {
	c, err := r.Cookie(themeCookie)
	if err != nil {
		return ""
	}
	switch c.Value {
	case web.ThemeDark, web.ThemeLight:
		return c.Value
	default:
		return ""
	}
}

// handleTheme stores a theme preference so the server can render it next time
// without the client having to correct a guess.
func (s *Server) handleTheme(w http.ResponseWriter, r *http.Request) {
	if err := readForm(w, r); err != nil {
		http.Error(w, "could not read the form", http.StatusBadRequest)
		return
	}

	value := r.PostFormValue(themeField)
	if value != web.ThemeDark && value != web.ThemeLight {
		http.Error(w, "unknown theme", http.StatusBadRequest)
		return
	}

	// Deliberately readable by the page: the theme is a display preference, not
	// a secret, and the inline script needs it before first paint.
	//nolint:gosec // G124: HttpOnly off by design, Secure conditional on TLS
	http.SetCookie(w, &http.Cookie{
		Name:     themeCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: false,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		Expires:  time.Now().AddDate(1, 0, 0),
	})
	w.WriteHeader(http.StatusNoContent)
}

// renderMessage shows a full-page message inside the normal shell, so a
// problem still looks like part of the app rather than a browser error.
func (s *Server) renderMessage(
	w http.ResponseWriter, r *http.Request, status int, title, body, hint string,
) {
	page := s.page(r, title, "")
	page.Message = &web.Message{Title: title, Body: body, Hint: hint}

	if err := s.tmpl.Render(w, status, "message", page); err != nil {
		s.log.Error("rendering message", "error", err)
	}
}

func (s *Server) routeKlyft(w http.ResponseWriter, r *http.Request) {
	// Validation, collection and the detached submit must see one config.
	// Share the run store and renderer, but give this request its own live pointer.
	request := &Server{log: s.log, tmpl: s.tmpl, runs: s.runs, opts: s.opts}
	request.live.current.Store(s.live.current.Load())
	request.dispatchKlyft(w, r)
}

// Namespaced IDs can span path segments. Resolve an exact unit before
// interpreting a suffix as run navigation.
func (s *Server) dispatchKlyft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.Method == http.MethodPost {
		if owner, ok := strings.CutSuffix(id, "/submit"); ok && s.conf().Klyft[owner] != nil && r.URL.Query().Get("_draw") != "1" {
			r.SetPathValue("id", owner)
			s.handleKlyftSubmit(w, r)
			return
		}
		s.handleKlyft(w, r)
		return
	}
	if s.conf().Klyft[id] == nil {
		for _, suffix := range []string{"/run/", "/result/"} {
			if i := strings.LastIndex(id, suffix); i >= 0 && !strings.Contains(id[i+len(suffix):], "/") {
				r.SetPathValue("id", id[:i])
				r.SetPathValue("run", id[i+len(suffix):])
				if suffix == "/run/" {
					s.handleKlyftRun(w, r)
				} else {
					s.handleKlyftResult(w, r)
				}
				return
			}
		}
	}
	pageOnly(s.handleKlyft)(w, r)
}
