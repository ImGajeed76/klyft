package server

import (
	"crypto/rand"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// A Results URL is enough for public facts. Private outputs also require
// the originating browser. The cookie contains no upstream data.
const ownerCookie = "klyft-result-owner"

func resultOwner(r *http.Request) string {
	c, err := r.Cookie(ownerCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func setResultOwner(w http.ResponseWriter, r *http.Request, owner string) {
	//nolint:gosec // G124: follow the same loopback HTTP policy as Unlock.
	c := &http.Cookie{Name: ownerCookie, Value: owner, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
	if owner == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func ensureResultOwner(w http.ResponseWriter, r *http.Request) string {
	if owner := resultOwner(r); owner != "" {
		return owner
	}
	owner := rand.Text()
	setResultOwner(w, r, owner)
	return owner
}

// Keep these separate from Run. Even a full run snapshot for history,
// logging or polling must never include the values or the owner cookie.
type privateResults struct {
	owner   string
	fields  []run.Detail
	expires time.Time
}

// Remove private values before the remaining outputs enter shared scope.
func (p *privateResults) collect(call *config.UseRef, result *run.Result) {
	for _, label := range call.OnceOrder {
		if value := result.TakePrivate(call.Once[label]); value != "" {
			p.fields = append(p.fields, run.Detail{Name: label, Value: value})
		}
	}
}

func (s *RunStore) keepPrivate(id string, result *privateResults) {
	if len(result.fields) == 0 || result.owner == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result.expires = time.Now().Add(runTTL)
	s.private[id] = result
	// Expire even on a quiet instance where another run might never start.
	time.AfterFunc(runTTL, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.private[id] == result {
			delete(s.private, id)
		}
	})
}

func (p *privateResults) available(owner string) bool {
	return p != nil && owner != "" && p.owner == owner && time.Now().Before(p.expires)
}

func (s *RunStore) privateFields(id, owner string) []web.OneTimeField {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.private[id]
	if !p.available(owner) {
		return nil
	}
	fields := make([]web.OneTimeField, 0, len(p.fields))
	for i, field := range p.fields {
		var path string
		if field.Value != "" {
			path = "/once/" + id + "/" + strconv.Itoa(i)
		}
		fields = append(fields, web.OneTimeField{Label: field.Name, Path: path})
	}
	return fields
}

// Claim and erase under one lock, including when two tabs click together.
func (s *RunStore) claim(id, owner string, index int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.private[id]
	if !p.available(owner) || index < 0 || index >= len(p.fields) {
		return ""
	}
	value := p.fields[index].Value
	p.fields[index].Value = ""
	return value
}

func (s *Server) handleClaim(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	value := s.runs.claim(r.PathValue("run"), resultOwner(r), index)
	if value == "" {
		http.Error(w, "This value is no longer available.", http.StatusGone)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// An interrupted transfer must not put a claimed secret back on the server.
	if _, err := io.WriteString(w, value); err != nil {
		s.log.Warn("one-time result delivery interrupted")
	}
}
