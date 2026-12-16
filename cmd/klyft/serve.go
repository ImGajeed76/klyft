package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ImGajeed76/klyft/internal/cli"
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/server"
	"github.com/ImGajeed76/klyft/internal/service"
	"github.com/ImGajeed76/klyft/internal/skiff"
	"github.com/ImGajeed76/klyft/internal/starter"
)

func (o options) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: o.logLevel}))
}

func (c console) serve(cfg *config.Config, opt options) int {
	bind, port := cfg.Global.BindOrDefault(), cfg.Global.PortOrDefault()
	opts := server.Options{Config: cfg, Root: cfg.Root, Logger: opt.logger()}
	if opt.name == cmdDemoName {
		bind = config.DefaultBind
		endpoint, stop, err := starter.StartDemoAPI(opts.Logger)
		if err != nil {
			c.err.Errorf("Cannot start the demo: %v", err)
			return 1
		}
		defer stop()
		opts.FixedUpstream = endpoint
	}
	if opt.port > 0 {
		port = opt.port
	}
	handler, err := server.New(opts)
	if err != nil {
		c.err.Errorf("Cannot start klyft: %v", err)
		return 1
	}
	listener := c.listen(cfg.Root, bind, port, opt)
	if listener == nil {
		return 1
	}

	// Bind before advertising the server or registering it for apply. Failed
	// starts must leave every running project's reload target intact.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	hup := make(chan os.Signal, 1)
	var reload bool
	if cfg.Root != "" {
		signal.Notify(hup, syscall.SIGHUP)
		defer signal.Stop(hup)
		cleanup, regErr := service.Register(cfg.Root, bind, port, opt.port > 0)
		if regErr != nil {
			c.err.Warning("Reload unavailable: " + regErr.Error())
		} else {
			defer cleanup()
			reload = true
		}
	}
	c.ready(cfg, listener.Addr().String(), reload, opt)
	return c.runServer(listener, handler, stop, hup, handler.Reload)
}

func (c console) listen(root, bind string, port int, opt options) net.Listener {
	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	var lc net.ListenConfig
	listener, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		c.bindError(root, addr, opt, err)
		return nil
	}
	return listener
}

func (c console) demoAPI(opt options) int {
	port := opt.port
	if port == 0 {
		port = 8500
	}
	listener := c.listen("", config.DefaultBind, port, opt)
	if listener == nil {
		return 1
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	c.out.Field("Skiff API", cli.Link("http://"+listener.Addr().String()+"/v1"))
	c.out.Line(cli.Description("Skiff demo data resets when you stop the server."))
	c.stopHint()
	api, logger := skiff.New(), opt.logger()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logger.Debug("Skiff request", "method", r.Method)
		api.ServeHTTP(w, r)
	})
	return c.runServer(listener, handler, stop, nil, nil)
}

func (c console) runServer(listener net.Listener, handler http.Handler, stop, hup <-chan os.Signal, reload func() error) int {
	// A write can wait through a whole upstream request chain. Each request
	// already has its own timeout, so do not add a shorter write deadline.
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	for {
		select {
		case <-hup:
			//nolint:errcheck,gosec // Reload logs validation errors and keeps the previous configuration.
			reload()
		case <-stop:
			return c.shutdown(srv)
		case err := <-done:
			c.err.Errorf("Server stopped: %v", err)
			return 1
		}
	}
}

func (c console) shutdown(s *http.Server) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		c.err.Errorf("Stopping server: %v", err)
		return 1
	}
	return 0
}

func (o options) serverFlags(port int) string {
	var flags string
	if port > 0 {
		flags += " --port " + strconv.Itoa(port)
	}
	if o.levelSet {
		flags += " --log-level " + strings.ToLower(o.logLevel.String())
	}
	return flags
}

func (o options) startCommand(root string) string {
	if o.apiOnly {
		return "klyft demo --api-only"
	}
	if root == "" {
		return "klyft demo"
	}
	return projectCommand(o.name, root)
}

func (c console) bindError(root, addr string, opt options, err error) {
	if !errors.Is(err, syscall.EADDRINUSE) {
		c.err.Errorf("Cannot listen on %s: %v", addr, err)
		return
	}
	cmd := opt.startCommand(root)
	if root != "" {
		c.err.Field(projectLabel, root)
	}
	c.err.Errorf("%s is already in use.", addr)
	if root != "" {
		running, lookupErr := service.RunningAddress(root)
		switch {
		case lookupErr == nil:
			c.err.Row("Running", 7, cli.Link("http://"+browserAddress(running)))
			c.err.Suggest("Reload", projectCommand(cmdApplyName, root))
			return
		case !errors.Is(lookupErr, service.ErrNotRunning):
			c.err.Errorf("Cannot identify the running server: %v", lookupErr)
			return
		}
	}
	example := 8080
	if _, port, splitErr := net.SplitHostPort(addr); splitErr == nil && port == strconv.Itoa(example) {
		example++
	}
	c.err.Suggest("Example", cmd+opt.serverFlags(example))
}

func browserAddress(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); err == nil && ip != nil && ip.IsUnspecified() {
		return net.JoinHostPort("localhost", port)
	}
	return addr
}

func (c console) ready(cfg *config.Config, addr string, reload bool, opt options) {
	host := browserAddress(addr)
	if host != addr {
		c.out.Field("Listening", addr)
	}
	url := cli.Link("http://" + host)
	if cfg.Root == "" {
		c.out.Row("Open", 4, url)
		c.out.Line(cli.Description("Use any made-up username and API token."))
	} else {
		c.out.Field("Open", url)
		c.out.Field(projectLabel, cfg.Root)
		if opt.name != cmdDemoName && cfg.Global.BindsBeyondLoopback() {
			c.err.Warning("Listening beyond localhost. Anyone who can reach this port can use the upstream API.")
		}
		if c.out.Interactive() {
			c.reloadHint(cfg.Root, reload, opt)
		}
	}
	if opt.name == cmdDemoName {
		c.out.Line(cli.Description("Skiff demo data resets when you stop the server."))
	}
	c.stopHint()
}

func (c console) stopHint() {
	if c.out.Interactive() {
		c.out.Blank()
		c.out.Line("Press Ctrl+C to stop.")
	}
}

func (c console) reloadHint(root string, registered bool, opt options) {
	if !registered {
		c.out.Command("Restart", opt.startCommand(root)+opt.serverFlags(opt.port))
		return
	}
	if _, err := service.RunningAddress(root); err == nil || errors.Is(err, service.ErrMultipleServers) {
		c.out.Line("Reload is unavailable while multiple servers use this project.")
		return
	}
	c.out.Command("Reload", projectCommand(cmdApplyName, root))
}
