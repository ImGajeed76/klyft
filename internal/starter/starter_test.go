package starter

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/server"
)

func TestStarterUsesRealRequest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new project", "dashboard")
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	cfg, ds, err := config.LoadAndValidate(dir)
	if err != nil || len(ds) != 0 {
		t.Fatalf("starter must verify cleanly: %v %v", err, ds)
	}
	if cfg.Global.API.BaseURL != "https://example.invalid" {
		t.Errorf("unexpected placeholder: %s", cfg.Global.API.BaseURL)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/services" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if _, writeErr := w.Write([]byte(`[{"name":"service-from-upstream","status":"running"}]`)); writeErr != nil {
			t.Error(writeErr)
		}
	}))
	defer upstream.Close()
	cfg.Global.API.BaseURL = upstream.URL
	srv, err := server.New(server.Options{Config: cfg, Root: dir})
	if err != nil {
		t.Fatal(err)
	}
	out := httptest.NewRecorder()
	srv.ServeHTTP(out, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/views/overview", nil))
	if out.Code != http.StatusOK || !strings.Contains(out.Body.String(), "service-from-upstream") {
		t.Fatalf("overview did not display API response (status %d)", out.Code)
	}
}

func TestExportMatchesShippedExample(t *testing.T) {
	dir := t.TempDir()
	if err := Export(dir); err != nil {
		t.Fatal(err)
	}
	if _, ds, err := config.LoadAndValidate(dir); err != nil || ds.HasErrors() {
		t.Fatalf("exported config: %v %v", err, ds)
	}
	src := os.DirFS("../../examples/skiff")
	if err := fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".toml") {
			return err
		}
		want, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		got, err := os.ReadFile(filepath.Join(dir, path))
		if !bytes.Equal(want, got) {
			t.Errorf("different contents for %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestProjectConflictLeavesFilesAlone(t *testing.T) {
	for name, create := range map[string]func(string) error{"init": Init, "export": Export} {
		t.Run(name, func(t *testing.T) {
			for _, conflict := range []string{"klyft.toml", "views/overview.toml", "team/requests/existing.toml", "klyfts", "forms"} {
				t.Run(conflict, func(t *testing.T) {
					dir := t.TempDir()
					existing := filepath.Join(dir, conflict)
					if err := os.MkdirAll(filepath.Dir(existing), 0o750); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := create(dir); err == nil {
						t.Fatal("expected conflict")
					}
					if got, err := os.ReadFile(existing); err != nil || string(got) != "keep" {
						t.Fatal("existing file changed")
					}
					entries, err := os.ReadDir(dir)
					if err != nil || len(entries) != 1 {
						t.Errorf("partial files left in project: %v, %v", entries, err)
					}
				})
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := create(dir); err != nil {
				t.Fatal(err)
			}
			if err := create(dir); err == nil {
				t.Fatal("repeat must fail")
			}
			if got, err := os.ReadFile(filepath.Join(dir, "README.md")); err != nil || string(got) != "keep" {
				t.Fatal("unrelated file changed")
			}
			outside := t.TempDir()
			for _, suffix := range []string{"link", "project/views"} {
				root := t.TempDir()
				link := filepath.Join(root, suffix)
				if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, link); err != nil {
					t.Fatal(err)
				}
				if err := create(filepath.Join(root, strings.Split(suffix, "/")[0])); err == nil {
					t.Fatal("followed symlink")
				}
				if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
					t.Fatal("wrote outside destination")
				}
			}
		})
	}
}

func TestDemoLivesOnlyInMemory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("TMPDIR", dir)
	cfg, err := DemoConfig()
	if err != nil {
		t.Fatal(err)
	}
	endpoint, closeDemo, err := StartDemoAPI(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDemo)
	if cfg.Root != "" || cfg.Global.Title != "Skiff" {
		t.Fatalf("unexpected root %s, title %s", cfg.Root, cfg.Global.Title)
	}
	if _, newErr := server.New(server.Options{Config: cfg, FixedUpstream: endpoint}); newErr != nil {
		t.Fatal(newErr)
	}
	if files, readErr := os.ReadDir(dir); readErr != nil || len(files) != 0 {
		t.Fatalf("unexpected files: %v %v", files, readErr)
	}
	if endpoint.Hostname() != "127.0.0.1" || endpoint.Port() == "" {
		t.Fatalf("invalid demo API %v", endpoint)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint.String()+"/projects", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var projects struct{ Data []struct{ ID string } }
	if err := json.NewDecoder(res.Body).Decode(&projects); err != nil || len(projects.Data) == 0 || projects.Data[0].ID != "atlas" {
		t.Fatalf("unexpected demo response: %v %v", projects, err)
	}
	closeDemo()
	if resp, err := http.DefaultClient.Do(req); err == nil {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("demo still running after cleanup")
	}
}

func TestDemoSelectionOutputs(t *testing.T) {
	cfg, err := DemoConfig()
	if err != nil {
		t.Fatal(err)
	}
	cache := eval.NewCache()
	for _, tc := range []struct{ form, field, id string }{
		{"project", "project", "atlas"},
		{"target", "environment", "staging"},
	} {
		expr := string(cfg.Form[tc.form].Output[tc.field])
		scope := eval.Scope{tc.field: nil}
		if value, err := cache.Eval(expr, scope); err != nil || value != nil {
			t.Errorf("empty %s produced %v, %v", tc.field, value, err)
		}
		scope[tc.field] = map[string]any{"id": tc.id}
		if value, err := cache.Eval(expr, scope); err != nil || value != tc.id {
			t.Errorf("selected %s produced %v, %v", tc.field, value, err)
		}
	}
}

func TestEditedDemoKeepsSimulatorOnReload(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	endpoint, stop, err := StartDemoAPI(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("demo contacted the project API")
	}))
	defer other.Close()
	writeView := func(title, path string) {
		t.Helper()
		content := `title = "` + title + `"
[[request]]
[request.send]
path = "` + path + `"
[request.output]
projects = "{{ response.data }}"
[[widget]]
type = "table"
source = "{{ projects }}"
[[widget.column]]
label = "Project"
value = "{{ row.id }}"
`
		if writeErr := os.WriteFile(filepath.Join(dir, "views", "overview.toml"), []byte(content), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err = os.WriteFile(filepath.Join(dir, config.GlobalFile), []byte("[api]\nbase_url = \""+other.URL+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeView("Initial", "/projects")
	cfg, ds, err := config.LoadAndValidate(dir)
	if err != nil || ds.HasErrors() {
		t.Fatal(ds, err)
	}
	srv, err := server.New(server.Options{Config: cfg, Root: dir, FixedUpstream: endpoint, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	check := func(title string, wantProjects bool) {
		t.Helper()
		out := httptest.NewRecorder()
		srv.ServeHTTP(out, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/views/overview", nil))
		body := out.Body.String()
		if out.Code != http.StatusOK || !strings.Contains(body, title) || strings.Contains(body, "atlas") != wantProjects {
			t.Errorf("unexpected %s view, status %d, projects present %t", title, out.Code, strings.Contains(body, "atlas"))
		}
	}
	check("Initial", true)
	writeView("Edited", "/projects")
	if err = srv.Reload(); err != nil {
		t.Fatal(err)
	}
	check("Edited", true)
	writeView("Absolute", other.URL+"/projects")
	if err = srv.Reload(); err != nil {
		t.Fatal(err)
	}
	check("Absolute", false)
}
