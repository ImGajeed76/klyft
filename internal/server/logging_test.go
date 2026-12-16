package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestFormFailureLogs(t *testing.T) {
	up := &upstream{Server: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "private upstream message", http.StatusBadGateway)
	}))}
	t.Cleanup(up.Close)
	files := fixture()
	// Expr's evaluation errors can include the entire offending value.
	files["requests/read.toml"] += `
[response]
error = "{{ int(response) }}"
[meta]
title = "{{ int(response) }}"
detail = "{{ int(response) }}"
`
	files["forms/pick.toml"] = "[[request]]\nuse = \"read\"\n" + files["forms/pick.toml"]

	for _, level := range []slog.Level{slog.LevelError, slog.LevelWarn, slog.LevelInfo, slog.LevelDebug} {
		t.Run(level.String(), func(t *testing.T) {
			var logs strings.Builder
			s := newServer(t, up, files, func(o *Options) {
				o.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: level}))
			})
			get(t, s, "/klyfts/flow", unlocked())
			line := logs.String()
			if !strings.Contains(line, `level=ERROR msg="form request" request=read outcome=failed status=502`) ||
				strings.Contains(line, "private") || strings.Contains(line, suppliedToken) {
				t.Errorf("expected only a status for the failed form request, got %q", line)
			}
		})
	}
}

// Runs finish asynchronously, so wait for the log write itself.
type logLines chan string

func (lines logLines) Write(p []byte) (int, error) {
	lines <- string(p)
	return len(p), nil
}

func TestRunFailureLogs(t *testing.T) {
	up := newUpstream(t)
	up.Close()
	lines := make(logLines, 4)
	s := newServer(t, up, fixture(), func(o *Options) {
		o.Logger = slog.New(slog.NewTextHandler(lines, &slog.HandlerOptions{Level: slog.LevelError}))
	})
	check := func(msg string) {
		t.Helper()
		select {
		case line := <-lines:
			if !strings.Contains(line, `level=ERROR msg="`+msg+`"`) ||
				!strings.Contains(line, "request=write outcome=error cause=unreachable") ||
				strings.Contains(line, "private") || strings.Contains(line, suppliedToken) {
				t.Errorf("expected a cause without private details, got %q", line)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %s log", msg)
		}
	}

	awaitSubmit(t, s, post(t, s, "/actions/write?target=private", nil, unlocked()))
	check("run finished")
	values := url.Values{formField(0, "target"): {"private"}}
	awaitSubmit(t, s, submitSteps(t, s, "/klyfts/flow", values, 0))
	check("submit step")
}
