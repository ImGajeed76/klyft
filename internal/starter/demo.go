package starter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/ImGajeed76/klyft/examples"
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/skiff"
)

const skiffPath = "skiff"

// DemoConfig loads the bundled, read-only Skiff project.
func DemoConfig() (*config.Config, error) {
	files, err := fs.Sub(examples.Skiff, skiffPath)
	if err != nil {
		return nil, err
	}
	cfg, ds := config.LoadFS(files)
	ds = append(ds, config.Validate(cfg)...)
	if ds.HasErrors() {
		return nil, fmt.Errorf("invalid embedded demo: %w", ds)
	}
	return cfg, nil
}

// StartDemoAPI starts a private simulator for the lifetime of the web server.
// Reloading a project keeps the same endpoint and simulated deployments.
func StartDemoAPI(logger *slog.Logger) (*url.URL, func(), error) {
	var lc net.ListenConfig
	listener, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, fmt.Errorf("starting the demo API: %w", err)
	}
	endpoint := &url.URL{Scheme: "http", Host: listener.Addr().String(), Path: "/v1"}
	return endpoint, startDemoAPI(listener, logger), nil
}

func startDemoAPI(listener net.Listener, logger *slog.Logger) func() {
	api := &http.Server{Handler: skiff.New(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if serveErr := api.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Error("demo API stopped", "error", serveErr)
		}
	}()
	return func() {
		if closeErr := api.Close(); closeErr != nil {
			logger.Warn("closing the demo API", "error", closeErr)
		}
	}
}
