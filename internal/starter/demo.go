package starter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/ImGajeed76/klyft/examples"
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/skiff"
)

const skiffPath = "skiff"

// Demo loads the embedded Skiff files and starts their private upstream.
// The caller must stop the upstream when the demo server exits.
func Demo(logger *slog.Logger) (*config.Config, func(), error) {
	files, err := fs.Sub(examples.Skiff, skiffPath)
	if err != nil {
		return nil, nil, err
	}
	cfg, ds := config.LoadFS(files)
	ds = append(ds, config.Validate(cfg)...)
	if ds.HasErrors() {
		return nil, nil, fmt.Errorf("invalid embedded demo: %w", ds)
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, fmt.Errorf("starting the demo API: %w", err)
	}
	cfg.Global.API.BaseURL = "http://" + listener.Addr().String() + "/v1"
	return cfg, startDemoAPI(listener, logger), nil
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
