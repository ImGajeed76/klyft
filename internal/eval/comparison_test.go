package eval

import (
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLargeIntegerConditions(t *testing.T) {
	scope := Scope{
		"high":    uint64(math.MaxUint64),
		"next":    uint64(math.MaxUint64 - 1),
		"mid":     int64(math.MaxInt64),
		"rounded": float64(math.MaxUint64),
	}
	for _, test := range []string{
		"high > 0", "high >= mid", "0 < high", "mid <= high",
		"high != -1", "!(high == -1)", "high > next", "high < rounded",
		"high != rounded", "high not in [-1, 1]", "-1 not in [high]",
		"high in [next, high]", "high not in -2..1", "high != nil", "'alpha' < 'beta'",
	} {
		v, err := NewCache().Eval("{{ "+test+" }}", scope)
		if err != nil || v != true {
			t.Errorf("%s = %v (%v), want true", test, v, err)
		}
	}
}

func TestOrdinaryExprComparisons(t *testing.T) {
	scope := Scope{
		"unit": time.Second, "n": int64(time.Second), "name": "deploy",
		"row": map[string]any{"id": 3.0}, "rows": []any{2, 1, 3},
	}
	for _, test := range []string{
		"unit == duration('1s')", "unit != n", "unit in [unit]", "n not in [unit]",
		"name < 'test'", "name in ['deploy','destroy']", "'id' in row", "row.id == 3",
		"row?.missing == nil", "filter(rows, # >= 2) == [2, 3]",
		"sort(rows) == [1, 2, 3]", "sortBy(rows, -#) == [3, 2, 1]",
	} {
		v, err := NewCache().Eval("{{ "+test+" }}", scope)
		if err != nil || v != true {
			t.Errorf("%s = %v (%v), want true", test, v, err)
		}
	}
	if _, err := Compile("{{ 'text' < 3 }}"); err == nil {
		t.Error("invalid static comparison should fail at compile time")
	}
}

func TestLiteralStringMembership(t *testing.T) {
	p, err := compileProgram("filter(rows, .service in ['api', 'worker', ''])")
	if err != nil {
		t.Fatal(err)
	}
	rows := []any{
		map[string]any{"service": "api"},
		map[string]any{"service": uint64(math.MaxUint64)},
		map[string]any{"service": nil},
		map[string]any{"service": ""},
	}
	got, err := run(p, Scope{"rows": rows})
	if err != nil || !reflect.DeepEqual(got, []any{rows[0], rows[3]}) {
		t.Errorf("unexpected matches %v, error %v", got, err)
	}
	// A per-row scan of the literal list gives the same answers but gets
	// progressively more expensive with each service added to a view.
	for _, constant := range p.compiled.Constants {
		if names, ok := constant.(map[string]struct{}); ok && len(names) == 3 {
			return
		}
	}
	t.Error("expected a compiled lookup for the literal names")
}

func BenchmarkStringAllowlist(b *testing.B) {
	rows := make([]any, 1000)
	for i := range rows {
		rows[i] = map[string]any{"service": "unlisted"}
	}
	scope := Scope{"rows": rows}
	for _, size := range []int{4, 256} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			names := make([]string, size)
			for i := range names {
				names[i] = "'service" + strconv.Itoa(i) + "'"
			}
			p, err := compileProgram("filter(rows, .service in [" + strings.Join(names, ",") + "])")
			if err != nil {
				b.Fatal(err)
			}
			for b.Loop() {
				if _, err := run(p, scope); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
