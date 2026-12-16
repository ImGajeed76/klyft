package config

import (
	"net"
	"strings"
)

// DefaultPort is klyft's listening port: KLYFT on a phone keypad.
const DefaultPort = 55938

// DefaultBind keeps klyft on the machine it runs on until a config says
// otherwise.
//
// klyft carries the operator's upstream credentials and authenticates nobody:
// authorization is the upstream's job, and an instance whose credentials come
// from env asks a visitor for nothing at all. Listening on every interface by
// default would hand the API to anyone who can reach the port.
const DefaultBind = "127.0.0.1"

// ProductName is what an instance calls itself when its config does not.
const ProductName = "klyft"

// AttachMode says where a credential is placed on an outgoing request.
type AttachMode string

// Where a credential can be placed on an outgoing request.
const (
	AttachHeader AttachMode = "header"
	AttachCookie AttachMode = "cookie"
	AttachQuery  AttachMode = "query"
)

// attachNames is the vocabulary a diagnostic offers, from the constants above
// rather than a second copy of them.
func attachNames() []string {
	return []string{string(AttachHeader), string(AttachCookie), string(AttachQuery)}
}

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
	Input bool   `toml:"input"`
	Type  string `toml:"type"`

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

// ServerConfig covers how klyft listens.
type ServerConfig struct {
	Port int `toml:"port"`

	// Bind is the address to listen on, defaulting to loopback.
	//
	// klyft holds the operator's upstream credentials and has no accounts of
	// its own, so reaching the port is reaching the API. Anything wider than
	// loopback is a decision, and a decision belongs in the file.
	Bind string `toml:"bind"`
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
	Constants map[string]any `toml:"constants"`
	File      string         `toml:"-"`

	// PortWritten records that server.port was in the file, so a written zero
	// can be told from an absent key. Only the file can say which, and one of
	// them is a port nothing can bind.
	PortWritten bool `toml:"-"`

	Server     ServerConfig   `toml:"server"`
	API        APIConfig      `toml:"api"`
	Credential []Credential   `toml:"credential"`
	Sidebar    []SidebarEntry `toml:"sidebar"`

	// Title names the instance in the browser tab and the sidebar header.
	Title string `toml:"title"`

	Theme ThemeConfig `toml:"theme"`
}

// ThemeConfig is how a config restyles klyft.
//
// The names are shadcn's, and so are the palettes behind them, so a design put
// together in their picker transfers by copying the words. Anything left unset
// keeps klyft's default.
type ThemeConfig struct {
	// BaseColor supplies the neutrals: backgrounds, borders, muted text.
	BaseColor string `toml:"base_color"`
	// Accent overrides the primary colour on top of the base.
	Accent string `toml:"accent"`
	// Radius names a corner size: none, small, default, medium, large.
	Radius string `toml:"radius"`

	// Preset is a shadcn preset code such as "b3Z38FSGjA", which carries every
	// choice in the string itself. Whatever it names is overridden by any field
	// set explicitly above, so a code is a starting point rather than a
	// replacement for saying what you mean.
	Preset string `toml:"preset"`
}

// BindsBeyondLoopback reports whether klyft is reachable from another machine.
//
// Decided on the address rather than on the spelling: "::1" and "localhost" are
// loopback too, and comparing against DefaultBind would call them wide.
func (g *Global) BindsBeyondLoopback() bool {
	return !IsLoopbackHost(g.BindOrDefault())
}

// IsLoopbackHost reports whether a host name or address is this machine.
//
// EqualFold matters: bind = "Localhost" is loopback, and treating it as wide
// turns the rebinding guard off without saying anything.
func IsLoopbackHost(name string) bool {
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(name, "[]"))
	return ip != nil && ip.IsLoopback()
}

// BindOrDefault returns the address to listen on.
func (g *Global) BindOrDefault() string {
	if g.Server.Bind == "" {
		return DefaultBind
	}
	return g.Server.Bind
}

// PortOrDefault returns the configured port, or DefaultPort.
func (g *Global) PortOrDefault() int {
	if g.Server.Port <= 0 {
		return DefaultPort
	}
	return g.Server.Port
}

// TLSVerifyOrDefault reports whether upstream certificates are checked by
// default. Requests may override it individually.
func (g *Global) TLSVerifyOrDefault() bool {
	return boolOr(g.API.TLSVerify, true)
}

// TitleOrDefault returns the instance title, defaulting to the product name.
func (g *Global) TitleOrDefault() string {
	if g.Title == "" {
		return ProductName
	}
	return g.Title
}

// Config is a fully loaded configuration: the global settings plus every unit,
// keyed by id.
type Config struct {
	InlineActions map[string]*Request
	// Root is the directory this was loaded from.
	Root string
	// CheckedFiles lists the TOML files the loader tried to read, including
	// those that failed to decode. The global file comes first.
	CheckedFiles []string

	Global       Global
	globalFailed bool

	Request map[string]*Request
	Form    map[string]*Form
	Klyft   map[string]*Klyft
	View    map[string]*View
}
