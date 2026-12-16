package server

import (
	"sync/atomic"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// Publish the config and everything compiled for it in one operation.
type live struct {
	current atomic.Pointer[generation]
}

type generation struct {
	cfg     *config.Config
	cache   *eval.Cache
	actions *actionCodec
}

// Config returns the configuration in force.
func (l *live) Config() *config.Config { return l.current.Load().cfg }

// Cache returns the expression cache belonging to the current config.
func (l *live) Cache() *eval.Cache { return l.current.Load().cache }

// Swap installs a new configuration. Actions already accepted keep their snapshot.
func (l *live) Swap(cfg *config.Config) {
	l.current.Store(&generation{cfg: cfg, cache: eval.NewCache(), actions: newActionCodec(cfg)})
}

// Reload validates a config directory and installs it if it is sound.
//
// Nothing is swapped until validation passes. A reload that lands a broken
// config is worse than one that never happens: the server was working a moment
// ago, and now it is not, for a reason nobody asked for.
func (s *Server) Reload() error {
	cfg, diags, err := config.LoadAndValidate(s.root)
	if err != nil {
		s.log.Error("reload: cannot read the config", "error", err)
		return err
	}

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
