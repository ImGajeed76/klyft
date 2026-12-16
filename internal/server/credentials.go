package server

import (
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/web"
)

// Cookie names klyft sets.
const (
	// credentialCookiePrefix precedes a credential's own name, so several can
	// coexist without a scheme of their own.
	//nolint:gosec // G101: a cookie name prefix, not a credential
	credentialCookiePrefix = "klyft-cred-"
	// themeCookie stores a display preference. Not a secret.
	themeCookie = "klyft-theme"
)

// Where app.js posts a theme change, and under what name. The script spells
// both by hand, so TestTheScriptPostsTheThemeWhereKlyftListens pins them.
const (
	themePath  = "/theme"
	themeField = "theme"
)

// credentials collects what this visitor has supplied.
//
// Input credentials come from httpOnly cookies, which page JavaScript cannot
// read; klyft attaches them server-side. Environment credentials never leave
// the process at all.
func (s *Server) credentials(r *http.Request) map[string]string {
	return s.live.current.Load().credentials(r)
}

func (g *generation) credentials(r *http.Request) map[string]string {
	cfg := g.cfg
	out := make(map[string]string, len(cfg.Global.Credential))

	for i := range cfg.Global.Credential {
		c := &cfg.Global.Credential[i]

		if c.Env != "" {
			if v, ok := os.LookupEnv(c.Env); ok {
				out[c.Name] = v
			}
			continue
		}
		if !c.Input {
			continue
		}
		if cookie, err := r.Cookie(credentialCookiePrefix + c.Name); err == nil {
			if value, err := url.PathUnescape(cookie.Value); err == nil {
				out[c.Name] = value
			}
		}
	}
	return out
}

// inputCredentials returns the credentials a visitor must supply themselves.
func (s *Server) inputCredentials() []*config.Credential {
	return s.live.current.Load().inputCredentials()
}

func (g *generation) inputCredentials() []*config.Credential {
	cfg := g.cfg
	var out []*config.Credential
	for i := range cfg.Global.Credential {
		if cfg.Global.Credential[i].Input {
			out = append(out, &cfg.Global.Credential[i])
		}
	}
	return out
}

// hasCredentials reports whether every input credential has been supplied.
func (s *Server) hasCredentials(r *http.Request) bool {
	_, ok := s.live.current.Load().checkCredentials(r)
	return ok
}

func (g *generation) checkCredentials(r *http.Request) (map[string]string, bool) {
	supplied := g.credentials(r)
	for _, c := range g.inputCredentials() {
		if supplied[c.Name] == "" {
			return nil, false
		}
	}
	return supplied, true
}

// handleUnlockForm asks for whatever the config declared as input credentials.
func (s *Server) handleUnlockForm(w http.ResponseWriter, r *http.Request) {
	needed := s.inputCredentials()
	if len(needed) == 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	page := s.page(r, "", "")
	page.Unlock = &web.Unlock{Fields: credentialFields(needed)}

	if err := s.tmpl.Render(w, http.StatusOK, "unlock", page); err != nil {
		s.log.Error("rendering unlock", "error", err)
	}
}

// handleUnlockSubmit stores supplied credentials in httpOnly cookies.
func (s *Server) handleUnlockSubmit(w http.ResponseWriter, r *http.Request) {
	if err := readForm(w, r); err != nil {
		http.Error(w, "could not read the form", http.StatusBadRequest)
		return
	}

	needed := s.inputCredentials()
	missing := make([]string, 0, len(needed))

	for _, c := range needed {
		value := r.PostFormValue(c.Name)
		if value == "" {
			missing = append(missing, c.Name)
			continue
		}

		// Secure only over TLS: klyft is commonly reached over a private
		// network or a tunnel, and a Secure cookie on plain HTTP is simply
		// never stored, which looks like the form not working. HttpOnly and
		// SameSite=Strict are unconditional.
		//nolint:gosec // G124: Secure is conditional on TLS by necessity, see above
		http.SetCookie(w, &http.Cookie{
			Name: credentialCookiePrefix + c.Name,
			// net/http drops non-ASCII bytes and cookie separators otherwise.
			Value:    url.PathEscape(value),
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   r.TLS != nil,
			Expires:  time.Now().AddDate(0, 1, 0),
		})
	}

	if len(missing) > 0 {
		page := s.page(r, "", "")
		page.Unlock = &web.Unlock{
			Fields: credentialFields(needed),
			Error:  "Every field is required.",
		}
		if err := s.tmpl.Render(w, http.StatusBadRequest, "unlock", page); err != nil {
			s.log.Error("rendering unlock", "error", err)
		}
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// credentialFields turns credential declarations into form fields.
func credentialFields(creds []*config.Credential) []web.UnlockField {
	out := make([]web.UnlockField, 0, len(creds))
	for _, c := range creds {
		label := c.Label
		if label == "" {
			label = c.Name
		}
		out = append(out, web.UnlockField{
			Name:    c.Name,
			Visible: c.Type == "text",
			Label:   label,
			Help:    c.Help,
		})
	}
	return out
}

// handleForget clears stored credentials.
//
// Every escape hatch needs a way out, and a tool holding someone's upstream
// token should be able to let go of it on request.
func (s *Server) handleForget(w http.ResponseWriter, r *http.Request) {
	if resultOwner(r) != "" {
		setResultOwner(w, r, "")
	}
	for _, c := range s.inputCredentials() {
		//nolint:gosec // G124: an expiring cookie carries no value to protect
		http.SetCookie(w, &http.Cookie{
			Name:     credentialCookiePrefix + c.Name,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			MaxAge:   -1,
		})
	}
	http.Redirect(w, r, "/unlock", http.StatusSeeOther)
}
