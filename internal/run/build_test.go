package run

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// decodeRequest parses a request file the way the loader does, so these tests
// exercise the same shapes a real config produces.
func decodeRequest(t *testing.T, src string) *config.Request {
	t.Helper()
	r, _, err := config.DecodeRequest("test", "requests/test.toml", src)
	if err != nil {
		t.Fatalf("decoding request: %v", err)
	}
	return r
}

func decodeGlobal(t *testing.T, src string) *config.Global {
	t.Helper()
	g := &config.Global{File: config.GlobalFile}
	if _, err := toml.Decode(src, g); err != nil {
		t.Fatalf("decoding global: %v", err)
	}
	return g
}

const baseGlobal = `
[api]
base_url = "https://pve.example.test/api2/json"
tls_verify = false
`

// TestBuildGolden pins the exact bytes klyft sends. A wrong body does not
// crash, it quietly creates the wrong thing upstream, which is why this is the
// most valuable test in the package.
func TestBuildGolden(t *testing.T) {
	tests := []struct {
		name    string
		global  string
		request string
		wiring  map[string]config.Expr
		scope   eval.Scope

		wantMethod string
		wantURL    string
		wantBody   string
		wantHeader map[string]string
	}{
		{
			name:       "plain GET",
			global:     baseGlobal,
			request:    "[send]\nmethod = \"GET\"\npath = \"/nodes\"\n",
			wantMethod: "GET",
			wantURL:    "https://pve.example.test/api2/json/nodes",
		},
		{
			name:   "path interpolation",
			global: baseGlobal,
			request: `
[input]
node = { required = true }

[send]
path = "/nodes/{{ node }}/qemu"
`,
			wiring:     map[string]config.Expr{"node": "{{ chosen }}"},
			scope:      eval.Scope{"chosen": "panther"},
			wantMethod: "GET",
			wantURL:    "https://pve.example.test/api2/json/nodes/panther/qemu",
		},
		{
			// The case that breaks against a real API: JSON decoding makes every
			// number a float64, and a naive render produces 9001.000000.
			name:   "numeric path segment from decoded JSON",
			global: baseGlobal,
			request: `
[input]
template = { required = true }

[send]
method = "POST"
path = "/qemu/{{ template }}/clone"
`,
			wiring:     map[string]config.Expr{"template": "{{ tmpl }}"},
			scope:      eval.Scope{"tmpl": float64(9001)},
			wantMethod: "POST",
			wantURL:    "https://pve.example.test/api2/json/qemu/9001/clone",
		},
		{
			// Types must survive into JSON: true is a boolean, 146 a number.
			name:   "body preserves types",
			global: baseGlobal,
			request: `
[input]
vmid = { required = true }
name = { required = true }

[send]
method = "POST"
path = "/clone"

[send.body]
newid = "{{ vmid }}"
name = "{{ name }}"
full = true
cores = 2
`,
			wiring: map[string]config.Expr{
				"vmid": "{{ id }}",
				"name": "{{ guest }}",
			},
			scope:      eval.Scope{"id": float64(146), "guest": "web-01"},
			wantMethod: "POST",
			wantURL:    "https://pve.example.test/api2/json/clone",
			wantBody:   `{"cores":2,"full":true,"name":"web-01","newid":146}`,
			wantHeader: map[string]string{"Content-Type": "application/json"},
		},
		{
			name:   "query parameters",
			global: baseGlobal,
			request: `
[send]
path = "/cluster/resources"

[send.query]
type = "vm"
`,
			wantMethod: "GET",
			wantURL:    "https://pve.example.test/api2/json/cluster/resources?type=vm",
		},
		{
			name:   "explicit headers",
			global: baseGlobal,
			request: `
[send]
path = "/x"

[send.header]
Accept = "application/json"
`,
			wantMethod: "GET",
			wantURL:    "https://pve.example.test/api2/json/x",
			wantHeader: map[string]string{"Accept": "application/json"},
		},
		{
			name:   "absolute path ignores the base url",
			global: baseGlobal,
			request: `
[send]
path = "https://api.github.test/repos/x/y/tags"
`,
			wantMethod: "GET",
			wantURL:    "https://api.github.test/repos/x/y/tags",
		},
		{
			name:       "relative path with no base url is an error case, absolute works",
			global:     "",
			request:    "[send]\npath = \"https://only.example.test/x\"\n",
			wantMethod: "GET",
			wantURL:    "https://only.example.test/x",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var global *config.Global
			if tt.global != "" {
				global = decodeGlobal(t, tt.global)
			} else {
				global = &config.Global{}
			}

			b := NewBuilder(global, eval.NewCache(), nil)
			built, err := b.Build(decodeRequest(t, tt.request), tt.wiring, tt.scope)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}

			if built.Method != tt.wantMethod {
				t.Errorf("method: got %q, want %q", built.Method, tt.wantMethod)
			}
			if built.URL != tt.wantURL {
				t.Errorf("url:\n got %q\nwant %q", built.URL, tt.wantURL)
			}
			if got := string(built.Body); got != tt.wantBody {
				t.Errorf("body:\n got %s\nwant %s", got, tt.wantBody)
			}
			for k, want := range tt.wantHeader {
				if got := built.Header.Get(k); got != want {
					t.Errorf("header %s: got %q, want %q", k, got, want)
				}
			}
		})
	}
}

// TestBodyIsDeterministic guards the golden tests themselves: Go map iteration
// is randomised, so an unsorted build would make the bytes differ between runs
// and the goldens meaningless.
func TestBodyIsDeterministic(t *testing.T) {
	req := decodeRequest(t, `
[send]
method = "POST"
path = "/x"

[send.body]
alpha = 1
bravo = 2
charlie = 3
delta = 4
echo = 5
`)
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

	first, err := b.Build(req, nil, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for range 20 {
		again, err := b.Build(req, nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if string(again.Body) != string(first.Body) {
			t.Fatalf("body differs between builds:\n%s\n%s", first.Body, again.Body)
		}
	}
}

// TestCredentialsStayOnTheBaseHost is the security-relevant rule: a request
// against another host must not carry the upstream's token.
func TestCredentialsStayOnTheBaseHost(t *testing.T) {
	global := decodeGlobal(t, baseGlobal+`
[[credential]]
name = "pve_token"
input = true
attach = "header"
header = "Authorization"
value = "PVEAPIToken={{ credential.pve_token }}"
`)
	creds := map[string]string{"pve_token": "root@pam!ui=secret"}
	b := NewBuilder(global, eval.NewCache(), creds)

	t.Run("relative path receives the credential", func(t *testing.T) {
		built, err := b.Build(decodeRequest(t, "[send]\npath = \"/nodes\"\n"), nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if got := built.Header.Get("Authorization"); got != "PVEAPIToken=root@pam!ui=secret" {
			t.Errorf("Authorization: got %q", got)
		}
	})

	t.Run("absolute path on the same host still receives it", func(t *testing.T) {
		built, err := b.Build(decodeRequest(t,
			"[send]\npath = \"https://pve.example.test/api2/json/nodes\"\n"), nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.Header.Get("Authorization") == "" {
			t.Error("same-origin absolute path should still receive credentials")
		}
	})

	t.Run("another host receives nothing", func(t *testing.T) {
		built, err := b.Build(decodeRequest(t,
			"[send]\npath = \"https://elsewhere.example.test/collect\"\n"), nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if got := built.Header.Get("Authorization"); got != "" {
			t.Fatalf("token leaked to a third party: %q", got)
		}
		if len(built.Credentials) != 0 {
			t.Errorf("Credentials: got %v, want none", built.Credentials)
		}
	})

	t.Run("empty credential list sends none even on the base host", func(t *testing.T) {
		built, err := b.Build(decodeRequest(t,
			"[send]\npath = \"/nodes\"\ncredential = []\n"), nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if got := built.Header.Get("Authorization"); got != "" {
			t.Errorf("explicit empty credential list should send nothing, got %q", got)
		}
	})

	t.Run("named credential is sent to another host deliberately", func(t *testing.T) {
		built, err := b.Build(decodeRequest(t,
			"[send]\npath = \"https://elsewhere.example.test/x\"\ncredential = [\"pve_token\"]\n"), nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.Header.Get("Authorization") == "" {
			t.Error("naming a credential explicitly should attach it")
		}
	})
}

// TestCredentialsAreNotLoggable checks that Built exposes which credentials were
// attached but never their values, so a run record can be shown safely.
func TestCredentialsAreNotLoggable(t *testing.T) {
	global := decodeGlobal(t, baseGlobal+`
[[credential]]
name = "pve_token"
input = true
attach = "header"
header = "Authorization"
value = "PVEAPIToken={{ credential.pve_token }}"
`)
	b := NewBuilder(global, eval.NewCache(), map[string]string{"pve_token": "SUPERSECRET"})

	built, err := b.Build(decodeRequest(t, "[send]\npath = \"/nodes\"\n"), nil, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if !reflect.DeepEqual(built.Credentials, []string{"pve_token"}) {
		t.Errorf("Credentials: got %v, want [pve_token]", built.Credentials)
	}
	for _, name := range built.Credentials {
		if name == "SUPERSECRET" {
			t.Fatal("credential value appeared where only a name should")
		}
	}
}

func TestInputResolutionOrder(t *testing.T) {
	t.Run("a fixed value cannot be overridden by the caller", func(t *testing.T) {
		req := decodeRequest(t, `
[input]
mode = { value = "pinned" }

[send]
path = "/x/{{ mode }}"
`)
		b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)
		built, err := b.Build(req, map[string]config.Expr{"mode": "{{ attempt }}"}, eval.Scope{"attempt": "override"})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.URL != "https://pve.example.test/api2/json/x/pinned" {
			t.Errorf("got %q, want the pinned value to win", built.URL)
		}
	})

	t.Run("wiring beats a default", func(t *testing.T) {
		req := decodeRequest(t, `
[input]
mode = { default = "fallback" }

[send]
path = "/x/{{ mode }}"
`)
		b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)
		built, err := b.Build(req, map[string]config.Expr{"mode": "{{ chosen }}"}, eval.Scope{"chosen": "wired"})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.URL != "https://pve.example.test/api2/json/x/wired" {
			t.Errorf("got %q, want the wired value", built.URL)
		}
	})

	t.Run("default applies when nothing is wired", func(t *testing.T) {
		req := decodeRequest(t, `
[input]
mode = { default = "fallback" }

[send]
path = "/x/{{ mode }}"
`)
		b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)
		built, err := b.Build(req, nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.URL != "https://pve.example.test/api2/json/x/fallback" {
			t.Errorf("got %q, want the default", built.URL)
		}
	})

	t.Run("environment variable", func(t *testing.T) {
		t.Setenv("KLYFT_TEST_TOKEN", "from-env")
		req := decodeRequest(t, `
[input]
tok = { env = "KLYFT_TEST_TOKEN" }

[send]
path = "/x/{{ tok }}"
`)
		b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)
		built, err := b.Build(req, nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.URL != "https://pve.example.test/api2/json/x/from-env" {
			t.Errorf("got %q, want the environment value", built.URL)
		}
	})

	t.Run("a required env var that is unset is an error", func(t *testing.T) {
		req := decodeRequest(t, `
[input]
tok = { env = "KLYFT_DEFINITELY_UNSET_XYZ", required = true }

[send]
path = "/x/{{ tok }}"
`)
		b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)
		if _, err := b.Build(req, nil, nil); err == nil {
			t.Fatal("want an error for a missing required environment variable")
		}
	})
}

func TestTLSVerifyOverride(t *testing.T) {
	global := decodeGlobal(t, baseGlobal) // tls_verify = false

	t.Run("inherits the global setting", func(t *testing.T) {
		b := NewBuilder(global, eval.NewCache(), nil)
		built, err := b.Build(decodeRequest(t, "[send]\npath = \"/x\"\n"), nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if built.TLSVerify {
			t.Error("should inherit tls_verify = false")
		}
	})

	t.Run("a request can turn it back on", func(t *testing.T) {
		b := NewBuilder(global, eval.NewCache(), nil)
		built, err := b.Build(decodeRequest(t,
			"[send]\npath = \"https://public.example.test/x\"\ntls_verify = true\n"), nil, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if !built.TLSVerify {
			t.Error("a per-request override should win")
		}
	})
}

func TestRelativePathWithoutBaseURLFails(t *testing.T) {
	b := NewBuilder(&config.Global{}, eval.NewCache(), nil)
	_, err := b.Build(decodeRequest(t, "[send]\npath = \"/nodes\"\n"), nil, nil)
	if err == nil {
		t.Fatal("want an error for a relative path with no base_url")
	}
}

// TestHTTPRequestConversion checks the handoff to the standard library.
func TestHTTPRequestConversion(t *testing.T) {
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)
	built, err := b.Build(decodeRequest(t, `
[send]
method = "POST"
path = "/clone"

[send.body]
full = true
`), nil, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	req, err := built.HTTPRequest()
	if err != nil {
		t.Fatalf("HTTPRequest: %v", err)
	}
	if req.Method != http.MethodPost {
		t.Errorf("method: got %q", req.Method)
	}
	if req.Header.Get("Content-Type") != "application/json" {
		t.Errorf("content type: got %q", req.Header.Get("Content-Type"))
	}

	var decoded map[string]any
	if err := json.NewDecoder(req.Body).Decode(&decoded); err != nil {
		t.Fatalf("decoding body: %v", err)
	}
	if decoded["full"] != true {
		t.Errorf("full: got %#v, want the boolean true", decoded["full"])
	}
}

// A view's row button renders its wiring into the button's query string when
// the row is drawn, so by the time the click arrives the values are ordinary
// names in scope and there is no wiring left to pass. Resolving a declared
// input only from wiring made every such button a no-op: the request was
// skipped for a missing input that was sitting in scope the whole time.
// A name standing in the caller's scope is not a value the request was given.
// Without this an unwired input silently took whatever the caller happened to
// be holding under that name, which is the opposite of a declared interface.
func TestAnUnwiredInputIsNotTakenFromScope(t *testing.T) {
	req := decodeRequest(t, `
[input]
node = { required = true }

[send]
path = "/nodes/{{ node }}/status"
`)
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

	if _, err := b.Build(req, nil, eval.Scope{"node": "panther"}); !errors.Is(err, ErrMissingRequired) {
		t.Fatalf("Build: got %v, want ErrMissingRequired", err)
	}
}

// An input naming an environment variable chose that branch whether or not the
// variable existed, so the default below it was unreachable and an unset
// variable sent an empty value.
func TestAnUnsetEnvInputFallsToItsDefault(t *testing.T) {
	req := decodeRequest(t, `
[input]
region = { env = "KLYFT_TEST_UNSET_REGION", default = "eu-west" }

[send]
path = "/at/{{ region }}"
`)
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

	built, err := b.Build(req, nil, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got, want := built.URL, "https://pve.example.test/api2/json/at/eu-west"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	t.Setenv("KLYFT_TEST_UNSET_REGION", "us-east")
	built, err = b.Build(req, nil, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got, want := built.URL, "https://pve.example.test/api2/json/at/us-east"; got != want {
		t.Errorf("a set variable still wins: got %s, want %s", got, want)
	}
}

// The action endpoint is the one caller holding values rather than
// expressions, because a row button's wiring was rendered when the row drew.
func TestSuppliedInputsAreUsed(t *testing.T) {
	req := decodeRequest(t, `
[input]
node = { required = true }
vmid = { required = true }

[send]
method = "POST"
path = "/nodes/{{ node }}/qemu/{{ vmid }}/status/reboot"
`)
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

	built, err := b.BuildSupplied(req, eval.Scope{"node": "panther", "vmid": "142"})
	if err != nil {
		t.Fatalf("BuildSupplied: %v", err)
	}
	if got, want := built.URL, "https://pve.example.test/api2/json/nodes/panther/qemu/142/status/reboot"; got != want {
		t.Errorf("path: got %q, want %q", got, want)
	}
}

// A call site's wiring is read against the caller's scope, and the name it
// resolves to need not match the input's own.
func TestWiringIsEvaluatedInTheCallersScope(t *testing.T) {
	req := decodeRequest(t, `
[input]
node = { required = true }

[send]
path = "/nodes/{{ node }}/status"
`)
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

	wiring := map[string]config.Expr{"node": "{{ chosen }}"}
	built, err := b.Build(req, wiring, eval.Scope{"node": "ambient", "chosen": "badger"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got, want := built.URL, "https://pve.example.test/api2/json/nodes/badger/status"; got != want {
		t.Errorf("path: got %q, want %q", got, want)
	}
}

// Unescaped, a path input reaches another endpoint with the intended one's
// credentials.
func TestInputCannotEscapeItsPathSegment(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		input string
		want  string
	}{
		{
			name:  "traversal cannot reach a sibling endpoint",
			path:  "/nodes/{{ node }}/status",
			input: "../../../access/users",
			want:  "https://pve.example.test/api2/json/nodes/..%2F..%2F..%2Faccess%2Fusers/status",
		},
		{
			name:  "a slash cannot add a segment",
			path:  "/nodes/{{ node }}/status",
			input: "pve1/qemu/101",
			want:  "https://pve.example.test/api2/json/nodes/pve1%2Fqemu%2F101/status",
		},
		{
			name:  "a question mark cannot open a query",
			path:  "/nodes/{{ node }}/status",
			input: "pve1?force=1",
			want:  "https://pve.example.test/api2/json/nodes/pve1%3Fforce=1/status",
		},
		{
			name:  "a fragment cannot truncate the path",
			path:  "/nodes/{{ node }}/status",
			input: "pve1#",
			want:  "https://pve.example.test/api2/json/nodes/pve1%23/status",
		},
		{
			name:  "an ampersand cannot add a query parameter",
			path:  "/search?q={{ node }}",
			input: "x&admin=1",
			want:  "https://pve.example.test/api2/json/search?q=x%26admin%3D1",
		},
		{
			name:  "an ordinary value is untouched",
			path:  "/nodes/{{ node }}/status",
			input: "panther",
			want:  "https://pve.example.test/api2/json/nodes/panther/status",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := decodeRequest(t, "[input]\nnode = { required = true }\n\n[send]\npath = \""+tc.path+"\"\n")
			b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

			built, err := b.BuildSupplied(req, eval.Scope{"node": tc.input})
			if err != nil {
				t.Fatalf("BuildSupplied: %v", err)
			}
			if got := built.URL; got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// Escaping cannot stop a dot segment: %2E decodes back, and the upstream or a
// proxy in front of it resolves ".." into a different endpoint.
func TestADotSegmentIsRefused(t *testing.T) {
	for _, v := range []string{"..", ".", ""} {
		req := decodeRequest(t, "[input]\nnode = {}\n\n[send]\npath = \"/nodes/{{ node }}/status\"\n")
		b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

		built, err := b.BuildSupplied(req, eval.Scope{"node": v})
		if err == nil {
			t.Errorf("node %q built %s, want a refusal", v, built.URL)
		}
	}
}

// A whole-path expression is how an API's own next-page link is followed.
func TestAWholePathExpressionIsNotEscaped(t *testing.T) {
	req := decodeRequest(t, "[input]\nnext = {}\n\n[send]\npath = \"{{ next }}\"\n")
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

	built, err := b.BuildSupplied(req, eval.Scope{"next": "https://pve.example.test/api2/json/nodes?page=2"})
	if err != nil {
		t.Fatalf("BuildSupplied: %v", err)
	}
	if want := "https://pve.example.test/api2/json/nodes?page=2"; built.URL != want {
		t.Errorf("got %s, want %s", built.URL, want)
	}
}

// A required input with nothing anywhere is still a skip, not a request sent
// with a blank in its path.
func TestRequiredInputAbsentEverywhere(t *testing.T) {
	req := decodeRequest(t, `
[input]
node = { required = true }

[send]
path = "/nodes/{{ node }}/status"
`)
	b := NewBuilder(decodeGlobal(t, baseGlobal), eval.NewCache(), nil)

	if _, err := b.Build(req, nil, eval.Scope{"other": "panther"}); !errors.Is(err, ErrMissingRequired) {
		t.Fatalf("Build: got %v, want ErrMissingRequired", err)
	}
}
