package eval

import (
	"math"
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
			name: "whitespace around one expression",
			src:  " \n {{ count + 1 }}\n  ", scope: Scope{"count": 2}, want: 3,
		},
		{
			name: "multiple expressions retain surrounding whitespace",
			src:  " {{ 1 }}{{ 2 }} ", want: " 12 ",
		},
		{
			name:  "bare expression keeps a bool",
			src:   "{{ full }}",
			scope: Scope{"full": true},
			want:  true,
		},
		{
			name:  "bare expression keeps an int",
			src:   "{{ version }}",
			scope: Scope{"version": 146},
			want:  146,
		},
		{
			name:  "bare expression keeps a list",
			src:   "{{ projects }}",
			scope: Scope{"projects": []any{"atlas", "beacon"}},
			want:  []any{"atlas", "beacon"},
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
			src:   "{{ project }}/{{ version }}",
			scope: Scope{"project": "atlas", "version": 146},
			want:  "atlas/146",
		},
		{
			name:  "no expression at all",
			src:   "Service name",
			scope: Scope{},
			want:  "Service name",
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
		{name: "single name", src: "{{ project }}", want: []string{"project"}},
		{name: "two names", src: "{{ project }}/{{ version }}", want: []string{"project", "version"}},
		{
			// Only the root matters: klyft's state changes at whole-variable
			// granularity, so depending on "deployment" is the honest answer.
			name: "member access reports the root",
			src:  "{{ deployment.status }}",
			want: []string{"deployment"},
		},
		{
			name: "builtins are not dependencies",
			src:  "{{ len(deployments) }}",
			want: []string{"deployments"},
		},
		{
			// The .status inside a predicate is a placeholder for each element,
			// not a name in scope.
			name: "predicate placeholders are not dependencies",
			src:  "{{ filter(deployments, .status == 'running') }}",
			want: []string{"deployments"},
		},
		{
			name: "nested calls",
			src:  "{{ len(filter(deployments, .project == project)) }}",
			want: []string{"deployments", "project"},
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
			src:  "{{ let running = filter(deployments, .up); len(running) }}",
			want: []string{"deployments"},
		},
		{
			name: "a let chain binds each name in turn",
			src:  "{{ let a = deployments; let b = a; len(b) }}",
			want: []string{"deployments"},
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
		{name: "never closes", src: "{{ project", want: "never closes"},
		{name: "empty expression", src: "{{}}", want: "empty expression"},
		{name: "whitespace-only expression", src: "{{   }}", want: "empty expression"},
		{name: "syntax error", src: "{{ project + }}", want: "in expression"},
		{name: "unbalanced parens", src: "{{ len(deployments }}", want: "in expression"},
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
// read /deployments/9001.000000 without this.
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
	tmpl, err := Compile("/projects/{{ project }}/deployments/{{ template }}/clone")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	got, err := tmpl.EvalString(Scope{
		"project":  "atlas",
		"template": float64(9001), // as json.Unmarshal would produce
	})
	if err != nil {
		t.Fatalf("EvalString: %v", err)
	}

	const want = "/projects/atlas/deployments/9001/clone"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestConstantTemplates(t *testing.T) {
	tmpl, err := Compile("Service name")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !tmpl.isConstant() {
		t.Error("a template with no expressions is constant")
	}
	if got := tmpl.constantText(); got != "Service name" {
		t.Errorf("constantText: got %q", got)
	}

	withExpr, err := Compile("Hello {{ name }}")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if withExpr.isConstant() {
		t.Error("a template containing an expression is not constant")
	}
}

func TestSourceIsPreserved(t *testing.T) {
	const src = "{{ len(deployments) }} deployments"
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
			src:   "/projects/{{ project }}/status",
			scope: Scope{"project": "a/b"},
			want:  "/projects/a%2Fb/status",
		},
		{
			name:  "an expression cannot open a query",
			src:   "/projects/{{ project }}/status",
			scope: Scope{"project": "a?force=1"},
			want:  "/projects/a%3Fforce=1/status",
		},
		{
			name:  "after the author's question mark it is a query value",
			src:   "/search?q={{ term }}",
			scope: Scope{"term": "a&admin=1"},
			want:  "/search?q=a%26admin%3D1",
		},
		{
			name:  "an ordinary value is untouched",
			src:   "/projects/{{ project }}",
			scope: Scope{"project": "atlas"},
			want:  "/projects/atlas",
		},
		{
			name:  "a whole-URL expression is left alone",
			src:   "{{ next }}",
			scope: Scope{"next": "https://api.example/x?page=2"},
			want:  "https://api.example/x?page=2",
		},
		{
			name:  "a number renders without a decimal point",
			src:   "/deployments/{{ id }}",
			scope: Scope{"id": float64(9001)},
			want:  "/deployments/9001",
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
	tmpl, err := Compile("/projects/{{ project }}/status")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	for _, v := range []string{"..", ".", ""} {
		if got, err := tmpl.EvalURL(Scope{"project": v}); err == nil {
			t.Errorf("project %q rendered %q, want a refusal", v, got)
		}
	}
}

// Where a binding does and does not cover a read of its own name.
func TestDepsJudgeALetBindingWhereItApplies(t *testing.T) {
	for src, want := range map[string]string{
		"{{ credential.api }}":                                       "credential",
		"{{ let credential = credential; credential.x }}":            "credential",
		"{{ credential.api + (let credential = 1; '') }}":            "credential",
		"{{ let running = filter(deployments, .up); len(running) }}": "deployments",
		"{{ let a = deployments; let b = a; len(b) }}":               "deployments",
		"{{ let n = 1; n }}":                                         "",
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

func TestNumberTakesEveryNumericShapeAndNoOthers(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want float64
		ok   bool
	}{
		{float64(7.5), 7.5, true},
		{7, 7, true},
		{int64(7), 7, true},
		{uint8(7), 7, true},
		{float32(0.5), 0.5, true},
		{0, 0, true},
		{-3, -3, true},
		// Refused: a config that knows its API sends text says float() itself.
		{"7", 0, false},
		{"", 0, false},
		{true, 0, false},
		{nil, 0, false},
		{[]any{1}, 0, false},
		{map[string]any{}, 0, false},
		// Arithmetic that went wrong must not become a length.
		{math.NaN(), 0, false},
		{math.Inf(1), 0, false},
		{math.Inf(-1), 0, false},
	} {
		got, ok := Number(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("Number(%#v) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestReadsMember(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{"{{ poll.public }}", false},
		{"{{ poll['private'] }}", true},
		{"{{ poll.public }} {{ poll }}", true},
		{"{{ [poll.public, poll[key]] }}", true},
		{"{{ let poll = other; poll.private }}", false},
		{"{{ let copy = poll; copy.private }}", true},
		{"{{ poll.public }} {{ let poll = other; poll.private }}", false},
	} {
		tmpl, err := Compile(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		if got := tmpl.ReadsMember("poll", "private"); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.src, got, tc.want)
		}
	}
}
