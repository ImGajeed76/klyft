package server

import (
	"sync/atomic"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// live holds the config every request reads.
//
// An atomic pointer rather than a mutex because reads vastly outnumber writes:
// every request reads it, and a reload happens when someone edits a file.
type live struct {
	current  atomic.Pointer[config.Config]
	compiled atomic.Pointer[eval.Cache]
}

// Config returns the configuration in force.
func (l *live) Config() *config.Config { return l.current.Load() }

// Cache returns the expression cache belonging to the current config.
func (l *live) Cache() *eval.Cache { return l.compiled.Load() }

// Swap installs a new configuration.
//
// The whole thing is replaced at once, so no request can ever see half of one
// config and half of another. The expression cache is replaced with it, because
// a cached compile belongs to the config it came from and keeping it would let
// a stale expression outlive the file it was written in.
//
// A request already in flight keeps the config it started with, since it holds
// its own pointer. That is deliberate: a klyft flow part way through should
// finish against the definitions it began with rather than switch underneath
// the person running it.
func (l *live) Swap(cfg *config.Config) {
	l.current.Store(cfg)
	l.compiled.Store(eval.NewCache())
}

// Reload validates a config directory and installs it if it is sound.
//
// Nothing is swapped until validation passes. A reload that lands a broken
// config is worse than one that never happens: the server was working a moment
// ago, and now it is not, for a reason nobody asked for.
func (s *Server) Reload() error {
	cfg, diags, err := config.Load(s.root)
	if err != nil {
		s.log.Error("reload: cannot read the config", "error", err)
		return err
	}
	diags = append(diags, config.Validate(cfg)...)

	if diags.HasErrors() {
		errs, _ := diags.Counts()
		s.log.Error("reload refused: keeping the running config",
			"errors", errs, "detail", diags.Error())
		return diags
	}

	if _, warns := diags.Counts(); warns > 0 {
		s.log.Warn("reload: config has warnings", "warnings", warns, "detail", diags.Error())
	}

	s.live.Swap(cfg)
	s.log.Info("config reloaded",
		"requests", len(cfg.Request), "forms", len(cfg.Form),
		"klyfts", len(cfg.Klyft), "views", len(cfg.View))
	return nil
}
