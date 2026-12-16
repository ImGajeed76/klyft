package eval

import (
	"math"
	"reflect"
	"slices"
	"testing"
)

func TestScopeNamesAndBuiltinCalls(t *testing.T) {
	scope := Scope{
		"sort": 7, "len": 4, "rows": []any{3, 1, 2},
		"count": uint64(math.MaxUint64 - 1),
		"ids":   []any{uint64(math.MaxUint64), uint64(math.MaxUint64 - 1), -1},
	}
	for _, tc := range []struct {
		src  string
		deps []string
		want any
	}{
		{
			"{{ [sort, sort(rows)] }}",
			[]string{"rows", "sort"},
			[]any{7, []any{1, 2, 3}},
		},
		{
			"{{ let len = len + 1; [len, len(rows)] }}",
			[]string{"len", "rows"},
			[]any{5, 3},
		},
		{
			"{{ count(ids, # > count) }}",
			[]string{"count", "ids"},
			1,
		},
		{
			"{{ let n = len(rows); n + len }}",
			[]string{"len", "rows"},
			7,
		},
	} {
		t.Run(tc.src, func(t *testing.T) {
			tmpl, err := Compile(tc.src)
			if err != nil {
				t.Fatal(err)
			}
			if deps := tmpl.Deps(); !slices.Equal(deps, tc.deps) {
				t.Errorf("dependencies = %v, want %v", deps, tc.deps)
			}
			got, err := tmpl.Eval(scope)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v (%v), want %#v", got, err, tc.want)
			}
		})
	}
	if _, err := Compile("{{ [len, len()] }}"); err == nil {
		t.Error("a variable named len must not bypass builtin argument checks")
	}
}
