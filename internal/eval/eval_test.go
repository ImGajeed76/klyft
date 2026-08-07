package eval

import (
	"reflect"
	"strings"
	"testing"
)

// TestTypePreservation is the reason a single-expression template is a special
// case. A body value written as "{{ x }}" must reach the upstream as the type x
// actually is, or an API that wants a JSON number receives the string "8".
func TestTypePreservation(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		scope Scope
		want  any
	}{
		{
			name:  "bare expression keeps a bool",
			src:   "{{ full }}",
			scope: Scope{"full": true},
			want:  true,
		},
		{
			name:  "bare expression keeps an int",
			src:   "{{ vmid }}",
			scope: Scope{"vmid": 146},
			want:  146,
		},
		{
			name:  "bare expression keeps a list",
			src:   "{{ nodes }}",
			scope: Scope{"nodes": []any{"panther", "badger"}},
			want:  []any{"panther", "badger"},
		},
		{
			name:  "comparison yields a real bool",
			src:   "{{ cores > 2 }}",
			scope: Scope{"cores": 4},
			want:  true,
		},
		{
			// The moment any literal text joins in, the only sensible result is
			// a string.
			name:  "mixed content stringifies",
			src:   "web-{{ n }}",
			scope: Scope{"n": 2},
			want:  "web-2",
		},
		{
			name:  "two expressions with text between them",
			src:   "{{ node }}/{{ vmid }}",
			scope: Scope{"node": "panther", "vmid": 146},
			want:  "panther/146",
		},
		{
			name:  "no expression at all",
			src:   "Guest name",
			scope: Scope{},
			want:  "Guest name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl, err := Compile(tt.src)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			got, err := tmpl.Eval(tt.scope)
			if err != nil {
				t.Fatalf("Eval: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %#v (%T), want %#v (%T)", got, got, tt.want, tt.want)
			}
		})
	}
}

// TestDeps pins dependency extraction, which is what drives minimal
// recomputation. Reporting too few would leave stale values on screen;
// reporting too many would re-run requests for nothing.
func TestDeps(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{name: "single name", src: "{{ node }}", want: []string{"node"}},
		{name: "two names", src: "{{ node }}/{{ vmid }}", want: []string{"node", "vmid"}},
		{
			// Only the root matters: klyft's state changes at whole-variable
			// granularity, so depending on "guest" is the honest answer.
			name: "member access reports the root",
			src:  "{{ guest.status }}",
			want: []string{"guest"},
		},
		{
			name: "builtins are not dependencies",
			src:  "{{ len(guests) }}",
			want: []string{"guests"},
		},
		{
			// The .status inside a predicate is a placeholder for each element,
			// not a name in scope.
			name: "predicate placeholders are not dependencies",
			src:  "{{ filter(guests, .status == 'running') }}",
			want: []string{"guests"},
		},
		{
			name: "nested calls",
			src:  "{{ len(filter(guests, .node == node)) }}",
			want: []string{"guests", "node"},
		},
		{name: "no dependencies", src: "{{ 1 + 2 }}", want: nil},
		{name: "literal text only", src: "hello", want: nil},
		{
			name: "repeated name appears once",
			src:  "{{ n }}-{{ n }}",
			want: []string{"n"},
		},
		{
			name: "a let-bound name is not a dependency",
			src:  "{{ let running = filter(guests, .up); len(running) }}",
			want: []string{"guests"},
		},
		{
			name: "a let chain binds each name in turn",
			src:  "{{ let a = guests; let b = a; len(b) }}",
			want: []string{"guests"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl, err := Compile(tt.src)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			got := tmpl.Deps()
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompileErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "never closes", src: "{{ node", want: "never closes"},
		{name: "empty expression", src: "{{}}", want: "empty expression"},
		{name: "whitespace-only expression", src: "{{   }}", want: "empty expression"},
		{name: "syntax error", src: "{{ node + }}", want: "in expression"},
		{name: "unbalanced parens", src: "{{ len(guests }}", want: "in expression"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Compile(tt.src)
			if err == nil {
				t.Fatal("want an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q should mention %q", err, tt.want)
			}
		})
	}
}

// TestMissingNameIsNotAnError matters because the evaluation chain always runs
// end to end. A condition that reads a value no request has produced yet is
// ordinary, not exceptional, so it must not blow up the whole render.
func TestMissingNameIsNotAnError(t *testing.T) {
	tmpl, err := Compile("{{ templates }}")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	got, err := tmpl.Eval(Scope{})
	if err != nil {
		t.Fatalf("reading an absent name should not error, got %v", err)
	}
	if got != nil {
		t.Errorf("got %#v, want nil", got)
	}
}

func TestEvalBool(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		scope Scope
		want  bool
	}{
		{name: "true", src: "{{ x }}", scope: Scope{"x": true}, want: true},
		{name: "false", src: "{{ x }}", scope: Scope{"x": false}, want: false},
		{name: "absent name is false", src: "{{ missing }}", scope: Scope{}, want: false},
		{name: "empty list is false", src: "{{ xs }}", scope: Scope{"xs": []any{}}, want: false},
		{name: "non-empty list is true", src: "{{ xs }}", scope: Scope{"xs": []any{1}}, want: true},
		{name: "empty string is false", src: "{{ s }}", scope: Scope{"s": ""}, want: false},
		{name: "zero is false", src: "{{ n }}", scope: Scope{"n": 0}, want: false},
		{
			// The realistic disabled expression.
			name:  "len comparison",
			src:   "{{ len(templates) == 0 }}",
			scope: Scope{"templates": []any{}},
			want:  true,
		},
		{
			// Deliberately NOT coerced: "false" is a non-empty string and
			// therefore true. A coercion rule here would surprise somebody.
			name:  "the string false is truthy",
			src:   "{{ s }}",
			scope: Scope{"s": "false"},
			want:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl, err := Compile(tt.src)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			got, err := tmpl.EvalBool(tt.scope)
			if err != nil {
				t.Fatalf("EvalBool: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// TestStringifyWholeFloats guards a bug that only shows up against a real API:
// JSON decoding makes every number a float64, so a path built from one would
// read /qemu/9001.000000 without this.
func TestStringifyWholeFloats(t *testing.T) {
	tests := []struct {
		in   any
		want string
	}{
		{in: float64(9001), want: "9001"},
		{in: float64(0), want: "0"},
		{in: 1.5, want: "1.5"},
		{in: -3.25, want: "-3.25"},
		{in: 146, want: "146"},
		{in: int64(146), want: "146"},
		{in: true, want: "true"},
		{in: nil, want: ""},
		{in: "already text", want: "already text"},
	}

	for _, tt := range tests {
		if got := Stringify(tt.in); got != tt.want {
			t.Errorf("Stringify(%#v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestPathInterpolationFromJSON is the same concern end to end: a template
// building an upstream path from a decoded JSON number.
func TestPathInterpolationFromJSON(t *testing.T) {
	tmpl, err := Compile("/nodes/{{ node }}/qemu/{{ template }}/clone")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	got, err := tmpl.EvalString(Scope{
		"node":     "panther",
		"template": float64(9001), // as json.Unmarshal would produce
	})
	if err != nil {
		t.Fatalf("EvalString: %v", err)
	}

	const want = "/nodes/panther/qemu/9001/clone"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestConstantTemplates(t *testing.T) {
	tmpl, err := Compile("Guest name")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !tmpl.IsConstant() {
		t.Error("a template with no expressions is constant")
	}
	if got := tmpl.ConstantText(); got != "Guest name" {
		t.Errorf("ConstantText: got %q", got)
	}

	withExpr, err := Compile("Hello {{ name }}")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if withExpr.IsConstant() {
		t.Error("a template containing an expression is not constant")
	}
}

func TestSourceIsPreserved(t *testing.T) {
	const src = "{{ len(guests) }} guests"
	tmpl, err := Compile(src)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if tmpl.Source() != src {
		t.Errorf("Source: got %q, want %q", tmpl.Source(), src)
	}
}

// The literal text is the config author's and the expression results are often
// a visitor's, so only the latter are escaped, and by where they land.
func TestEvalURLEscapesByPosition(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		scope Scope
		want  string
	}{
		{
			name:  "a path segment keeps its slashes escaped",
			src:   "/nodes/{{ node }}/status",
			scope: Scope{"node": "a/b"},
			want:  "/nodes/a%2Fb/status",
		},
		{
			name:  "an expression cannot open a query",
			src:   "/nodes/{{ node }}/status",
			scope: Scope{"node": "a?force=1"},
			want:  "/nodes/a%3Fforce=1/status",
		},
		{
			name:  "after the author's question mark it is a query value",
			src:   "/search?q={{ term }}",
			scope: Scope{"term": "a&admin=1"},
			want:  "/search?q=a%26admin%3D1",
		},
		{
			name:  "an ordinary value is untouched",
			src:   "/nodes/{{ node }}",
			scope: Scope{"node": "panther"},
			want:  "/nodes/panther",
		},
		{
			name:  "a whole-URL expression is left alone",
			src:   "{{ next }}",
			scope: Scope{"next": "https://api.example/x?page=2"},
			want:  "https://api.example/x?page=2",
		},
		{
			name:  "a number renders without a decimal point",
			src:   "/qemu/{{ id }}",
			scope: Scope{"id": float64(9001)},
			want:  "/qemu/9001",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl, err := Compile(tt.src)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			got, err := tmpl.EvalURL(tt.scope)
			if err != nil {
				t.Fatalf("EvalURL: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// Escaping cannot help with a dot segment: %2E decodes back, and the server
// resolves it into a different endpoint.
func TestEvalURLRefusesADotSegment(t *testing.T) {
	tmpl, err := Compile("/nodes/{{ node }}/status")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	for _, v := range []string{"..", ".", ""} {
		if got, err := tmpl.EvalURL(Scope{"node": v}); err == nil {
			t.Errorf("node %q rendered %q, want a refusal", v, got)
		}
	}
}

// A binding covers its own body: a read beside it, or in the initializer it is
// built from, is still a dependency.
func TestDepsJudgeALetBindingWhereItApplies(t *testing.T) {
	for src, want := range map[string]string{
		"{{ credential.api }}":                                  "credential",
		"{{ let credential = credential; credential.x }}":       "credential",
		"{{ credential.api + (let credential = 1; '') }}":       "credential",
		"{{ let running = filter(guests, .up); len(running) }}": "guests",
		"{{ let a = guests; let b = a; len(b) }}":               "guests",
		"{{ let n = 1; n }}":                                    "",
	} {
		tmpl, err := Compile(src)
		if err != nil {
			t.Fatalf("compiling %s: %v", src, err)
		}
		got := strings.Join(tmpl.Deps(), ",")
		if got != want {
			t.Errorf("%s\n  deps = %q, want %q", src, got, want)
		}
	}
}

// $env is expr's own name for the whole scope map, and it compiles to an
// opcode rather than a variable read, so every check that decides from Deps
// sees an expression reading nothing while it reads every credential.
func TestCompileRefusesEnv(t *testing.T) {
	for _, src := range []string{
		"{{ $env.credential.token }}",
		"{{ toJSON($env) }}",
		"{{ let e = $env; e.credential }}",
	} {
		if _, err := Compile(src); err == nil {
			t.Errorf("%s compiled, want a refusal", src)
		} else if !strings.Contains(err.Error(), "$env") {
			t.Errorf("%s: error %q should name $env", src, err)
		}
	}
}
