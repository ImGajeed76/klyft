package eval

import (
	"reflect"
	"slices"
	"testing"
)

func TestEvalProseOnlyInterpretsAuthoredMarks(t *testing.T) {
	tmpl, err := Compile("**{{ project }}/{{ environment }}** *change* `{{ id }}` [{{ label }}]({{ href }})")
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{"project": "*abc*", "environment": "🚀", "id": "`x`", "label": "](wrong)", "href": "https://example.org/(one)"}
	raw, got, err := tmpl.EvalProse(scope)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := tmpl.EvalString(scope)
	if err != nil || plain != raw {
		t.Fatal("lost original text", raw, err)
	}
	want := Prose{{Kind: "bold", Text: "*abc*/🚀"}, {Text: " "}, {Kind: "italic", Text: "change"}, {Text: " "}, {Kind: "code", Text: "`x`"}, {Text: " "}, {Kind: "link", Text: "](wrong)", Href: "https://example.org/(one)"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	for _, src := range []string{"{{ label }}", "left {{ label }} right", "unmatched **bold", "a [label]", "5 * 2 = 10"} {
		tpl, err := Compile(src)
		if err != nil {
			t.Fatal(err)
		}
		_, spans, err := tpl.EvalProse(Scope{"label": "[x](https://example.org)"})
		if err != nil || len(spans) > 0 {
			t.Errorf("%s: parsed data as markup: %v %v", src, spans, err)
		}
	}
}

func TestProseBalancesLiteralLinkParentheses(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want Prose
		deps []string
	}{
		{"[Guide](https://example.org/Guide_(Go)).", Prose{{Kind: "link", Text: "Guide", Href: "https://example.org/Guide_(Go)"}, {Text: "."}}, nil},
		{"[More](/a(b(c))/{{ path }})", Prose{{Kind: "link", Text: "More", Href: "/a(b(c))/d)e"}}, []string{"path"}},
		{"[Incomplete](/a(b)", nil, nil},
	} {
		tpl, err := Compile(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		_, got, err := tpl.EvalProse(Scope{"path": "d)e"})
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %#v, %v", tc.src, got, err)
		}
		if deps := tpl.LinkDeps(); !slices.Equal(deps, tc.deps) {
			t.Errorf("%s: got link dependencies %v, want %v", tc.src, deps, tc.deps)
		}
	}
}
