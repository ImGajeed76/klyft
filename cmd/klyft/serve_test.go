package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ImGajeed76/klyft/internal/service"
)

func TestBusyPort(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("RUNTIME_DIRECTORY", "")
	root := filepath.Join(t.TempDir(), "project '1'")
	invoke(t, 0, "init", root)
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	example := "8080"
	if port == example {
		example = "8081"
	}
	for _, tc := range []struct {
		args []string
		cmd  string
	}{
		{[]string{"serve", root, "-p", port, "--log-level", "DEBUG"}, projectCommand(cmdServeName, root)},
		{[]string{"demo", "--log-level=debug", "-p", port}, "klyft demo"},
		{[]string{"demo", apiOnlyFlag, "--log-level=debug", "-p", port}, "klyft demo --api-only"},
		{[]string{"demo", "-c", root, "--log-level=debug", "-p", port}, projectCommand(cmdDemoName, root)},
	} {
		out, msg := invoke(t, 1, tc.args...)
		if out != "" || !strings.Contains(msg, tc.cmd+" --port "+example+" --log-level debug") {
			t.Errorf("unrelated busy port: %s %s", out, msg)
		}
	}

	// Registration locks are visible only from another process. The child
	// should discover this server without signalling it or starting a second.
	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := service.Register(root, "127.0.0.1", number, true)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	// The interactive startup check must not drop our own registration lock.
	if _, lookupErr := service.RunningAddress(root); !errors.Is(lookupErr, service.ErrNotRunning) {
		t.Fatalf("server discovered itself as another instance: %v", lookupErr)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestBusyProjectCommand$")
	cmd.Env = append(os.Environ(), "KLYFT_TEST_BUSY_ROOT="+root, "KLYFT_TEST_BUSY_PORT="+port, "XDG_RUNTIME_DIR="+t.TempDir(), "GORACE=atexit_sleep_ms=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("checking duplicate start: %v\n%s", err, out)
	}
}

func TestBusyProjectCommand(t *testing.T) {
	root := os.Getenv("KLYFT_TEST_BUSY_ROOT")
	if root == "" {
		t.Skip("started by TestBusyPort")
	}
	port := os.Getenv("KLYFT_TEST_BUSY_PORT")
	out, msg := invoke(t, 1, "serve", "--port", port, root)
	if out != "" || !strings.Contains(msg, "http://127.0.0.1:"+port) || !strings.Contains(msg, projectCommand(cmdApplyName, root)) || strings.Contains(msg, "--port") {
		t.Errorf("duplicate start: %s %s", out, msg)
	}
}
