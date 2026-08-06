package config

// DefaultPort is klyft's listening port: KLYFT on a phone keypad.
const DefaultPort = 55938

// AttachMode says where a credential is placed on an outgoing request.
type AttachMode string

// Where a credential can be placed on an outgoing request.
const (
	AttachHeader AttachMode = "header"
	AttachCookie AttachMode = "cookie"
	AttachQuery  AttachMode = "query"
)

// Credential is a secret attached to outgoing requests.
//
// Credentials are global and prompted on first visit. Where they attach is the
// security-relevant part: they go only to requests that resolve against the
// base URL, so an absolute URL to another host receives nothing and a token
// cannot walk to a third party because someone wrote a request against a public
// API.
type Credential struct {
	// Name identifies the credential in expressions, as credential.<name>.
	Name string `toml:"name"`

	// Input asks the visitor for this value and stores it in an httpOnly,
	// Secure, SameSite=Strict cookie. Page JavaScript can never read it; the
	// server attaches it. A credential that is not Input comes from Env.
	Input bool `toml:"input"`

	// Env reads the value from the process environment instead of asking.
	Env string `toml:"env"`

	Label string `toml:"label"`
	Help  string `toml:"help"`

	// Attach and the field names say where the value goes.
	Attach AttachMode `toml:"attach"`
	Header string     `toml:"header"`
	Cookie string     `toml:"cookie"`
	Query  string     `toml:"query"`

	// Value builds what is actually sent, so a token can be wrapped in whatever
	// scheme the upstream expects.
	Value Expr `toml:"value"`
}

// SidebarEntry is one row of navigation.
//
// An entry is a divider, or it points at exactly one destination.
type SidebarEntry struct {
	Icon string `toml:"icon"`
	Name string `toml:"name"`

	// View and Klyft are the destinations. Exactly one is set unless this is a
	// divider.
	View  string `toml:"view"`
	Klyft string `toml:"klyft"`

	// Divider draws a separator instead of a link.
	Divider bool `toml:"divider"`
}

// IsDivider reports whether this entry is a separator.
func (s *SidebarEntry) IsDivider() bool { return s.Divider }

// ServerConfig covers how klyft listens.
type ServerConfig struct {
	Port int `toml:"port"`

	// DebugPort is used by `klyft debug`, which binds its own port so a debug
	// instance can never be mistaken for the real one.
	DebugPort int `toml:"debug_port"`
}

// APIConfig covers the upstream klyft is pointed at.
type APIConfig struct {
	// BaseURL is what relative request paths resolve against. Optional: a
	// config whose requests all use absolute paths does not need one.
	BaseURL string `toml:"base_url"`

	// TLSVerify can be turned off for a self-signed upstream. Requests may
	// override it individually. Nil means verify.
	TLSVerify *bool `toml:"tls_verify"`

	// Timeout is the default bound on a single HTTP call, overridable per
	// request.
	Timeout Duration `toml:"timeout"`
}

// Global is klyft.toml: everything that is not a request, form, klyft, or view.
type Global struct {
	File string `toml:"-"`

	Server     ServerConfig   `toml:"server"`
	API        APIConfig      `toml:"api"`
	Credential []Credential   `toml:"credential"`
	Sidebar    []SidebarEntry `toml:"sidebar"`

	// Title names the instance in the browser tab and the sidebar header.
	Title string `toml:"title"`
}

// PortOrDefault returns the configured port, or DefaultPort.
func (g *Global) PortOrDefault() int {
	if g.Server.Port <= 0 {
		return DefaultPort
	}
	return g.Server.Port
}

// DebugPortOrDefault returns the debug port, defaulting to one above the main
// port so the two are adjacent but never the same.
func (g *Global) DebugPortOrDefault() int {
	if g.Server.DebugPort > 0 {
		return g.Server.DebugPort
	}
	return g.PortOrDefault() + 1
}

// VerifyTLS reports whether upstream certificates are checked by default.
func (g *Global) VerifyTLS() bool {
	return g.API.TLSVerify == nil || *g.API.TLSVerify
}

// TitleOrDefault returns the instance title, defaulting to the product name.
func (g *Global) TitleOrDefault() string {
	if g.Title == "" {
		return "klyft"
	}
	return g.Title
}

// Config is a fully loaded configuration: the global settings plus every unit,
// keyed by id.
type Config struct {
	// Root is the directory this was loaded from.
	Root string

	Global Global

	Request map[string]*Request
	Form    map[string]*Form
	Klyft   map[string]*Klyft
	View    map[string]*View
}
