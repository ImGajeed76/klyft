package starter

import (
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"
	"testing/synctest"
)

// A nil channel fails on accept. Otherwise accept blocks until shutdown,
// where the listener reports an error to http.Server.Close.
type failingListener struct{ closed chan struct{} }

func (l failingListener) Addr() net.Addr { return &net.TCPAddr{} }

func (l failingListener) Accept() (net.Conn, error) {
	if l.closed == nil {
		return nil, errors.New("accept failed")
	}
	<-l.closed
	return nil, net.ErrClosed
}

func (l failingListener) Close() error {
	if l.closed != nil {
		close(l.closed)
	}
	return errors.New("close failed")
}

func TestDemoAPILogLevels(t *testing.T) {
	for _, level := range []slog.Level{slog.LevelError, slog.LevelWarn, slog.LevelInfo, slog.LevelDebug} {
		t.Run(level.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs strings.Builder
				logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: level}))
				stop := startDemoAPI(failingListener{}, logger)
				synctest.Wait()
				stop()
				if !strings.Contains(logs.String(), `level=ERROR msg="demo API stopped"`) {
					t.Errorf("missing demo API failure: %q", logs.String())
				}

				logs.Reset()
				stop = startDemoAPI(failingListener{closed: make(chan struct{})}, logger)
				synctest.Wait()
				stop()
				if level == slog.LevelError {
					if logs.Len() != 0 {
						t.Errorf("unexpected warning at error level: %q", logs.String())
					}
				} else if !strings.Contains(logs.String(), `level=WARN msg="closing the demo API"`) {
					t.Errorf("missing demo API shutdown warning: %q", logs.String())
				}
			})
		})
	}
}
