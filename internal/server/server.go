// Package server serves klyft's web interface.
//
// A klyft holds no accounts of its own. The visitor supplies whatever
// credentials the config declares as inputs, klyft keeps them in an httpOnly
// cookie and forwards them upstream, and the upstream decides what they may do.
// There is no authorization logic here to get wrong.
package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

// Options configures a server.
type Options struct {
	Config *config.Config
	Logger *slog.Logger

	// Root is the config directory, so a reload can re-read it.
	Root string

	// Debug turns on the grid overlay and refuses write requests, so a config
	// author can work against a real upstream without changing it.
	Debug bool
	// AllowWrite permits writes in debug mode.
	AllowWrite bool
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

	s.router.HandleFunc("GET /{$}", s.handleIndex)
	s.router.HandleFunc("GET /views/{id}", s.handleView)
	s.router.HandleFunc("GET /klyfts/{id}", s.handleKlyft)
	s.router.HandleFunc("POST /klyfts/{id}", s.handleKlyft)
	s.router.HandleFunc("POST /klyfts/{id}/submit", s.handleKlyftSubmit)
	s.router.HandleFunc("GET /klyfts/{id}/run/{run}", s.handleKlyftRun)
	s.router.HandleFunc("GET /unlock", s.handleUnlockForm)
	s.router.HandleFunc("POST /unlock", s.handleUnlockSubmit)
	s.router.HandleFunc("POST /forget", s.handleForget)
	s.router.HandleFunc("POST /theme", s.handleTheme)
	s.router.HandleFunc("GET /runs/{id}", s.handleRun)
	s.router.HandleFunc("POST /actions/{request}", s.handleAction)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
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

	for _, entry := range s.conf().Global.Sidebar {
		switch {
		case entry.Divider:
			continue
		case entry.View != "":
			http.Redirect(w, r, "/views/"+entry.View, http.StatusSeeOther)
			return
		case entry.Klyft != "":
			http.Redirect(w, r, "/klyfts/"+entry.Klyft, http.StatusSeeOther)
			return
		}
	}

	s.renderMessage(w, r, http.StatusOK, "Nothing configured",
		"This klyft has no sidebar entries yet.",
		"Add a [[sidebar]] block to klyft.toml pointing at a view or a klyft.")
}

// sidebarFor builds the navigation, marking the current location.
func (s *Server) sidebarFor(current string) []web.NavEntry {
	out := make([]web.NavEntry, 0, len(s.conf().Global.Sidebar))

	for i := range s.conf().Global.Sidebar {
		e := &s.conf().Global.Sidebar[i]
		if e.Divider {
			out = append(out, web.NavEntry{Divider: true})
			continue
		}

		entry := web.NavEntry{Name: e.Name, Icon: e.Icon}
		switch {
		case e.View != "":
			entry.Href = "/views/" + e.View
		case e.Klyft != "":
			entry.Href = "/klyfts/" + e.Klyft
		}
		entry.Active = entry.Href == current
		out = append(out, entry)
	}
	return out
}

// page builds the shell every surface shares.
func (s *Server) page(r *http.Request, title, current string) web.Page {
	return web.Page{
		SiteTitle: s.conf().Global.TitleOrDefault(),
		Title:     title,
		Theme:     themeFromCookie(r),
		Sidebar:   s.sidebarFor(current),
		Grid:      web.Grid{Scale: config.DefaultGridScale},
	}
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
	value := r.FormValue("theme")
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
