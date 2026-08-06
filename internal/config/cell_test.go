package config

import "testing"

func TestParseCell(t *testing.T) {
	tests := []struct {
		in      string
		wantCol int
		wantRow int
		wantErr bool
	}{
		{in: "A1", wantCol: 1, wantRow: 1},
		{in: "B2", wantCol: 2, wantRow: 2},
		{in: "L12", wantCol: 12, wantRow: 12},
		{in: "Z1", wantCol: 26, wantRow: 1},
		// Base-26 with no zero digit, the case people get wrong.
		{in: "AA1", wantCol: 27, wantRow: 1},
		{in: "AB3", wantCol: 28, wantRow: 3},
		{in: "BA1", wantCol: 53, wantRow: 1},
		{in: "a1", wantCol: 1, wantRow: 1},
		{in: " C3 ", wantCol: 3, wantRow: 3},
		{in: "A100", wantCol: 1, wantRow: 100},

		{in: "", wantErr: true},
		{in: "A", wantErr: true},     // no row
		{in: "1", wantErr: true},     // no column
		{in: "1A", wantErr: true},    // digit before letter
		{in: "A1B", wantErr: true},   // letter after digit
		{in: "A0", wantErr: true},    // rows start at 1
		{in: "A-1", wantErr: true},   // not a letter or digit
		{in: "A 1", wantErr: true},   // interior space
		{in: "A1:B2", wantErr: true}, /* a range is not a cell */
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseCell(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want an error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Col != tt.wantCol || got.Row != tt.wantRow {
				t.Errorf("got col=%d row=%d, want col=%d row=%d", got.Col, got.Row, tt.wantCol, tt.wantRow)
			}
		})
	}
}

// TestCellStringRoundTrips guards the renderer used in diagnostics: an error
// naming the wrong cell is worse than one naming none.
func TestCellStringRoundTrips(t *testing.T) {
	for _, ref := range []string{"A1", "B2", "Z9", "AA1", "AB27", "BA100", "ZZ1"} {
		c, err := ParseCell(ref)
		if err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		if got := c.String(); got != ref {
			t.Errorf("%s round-tripped to %s", ref, got)
		}
	}
}

func TestRectOverlaps(t *testing.T) {
	mustRect := func(t *testing.T, from, to string) Rect {
		t.Helper()
		f, err := ParseCell(from)
		if err != nil {
			t.Fatal(err)
		}
		x, err := ParseCell(to)
		if err != nil {
			t.Fatal(err)
		}
		return Rect{From: f, To: x}
	}

	tests := []struct {
		name             string
		aFrom, aTo       string
		bFrom, bTo       string
		want             bool
		alsoTestReversed bool
	}{
		{name: "identical", aFrom: "A1", aTo: "C3", bFrom: "A1", bTo: "C3", want: true},
		{name: "side by side", aFrom: "A1", aTo: "C3", bFrom: "D1", bTo: "F3", want: false},
		{name: "stacked", aFrom: "A1", aTo: "C2", bFrom: "A3", bTo: "C4", want: false},
		{name: "sharing one corner cell", aFrom: "A1", aTo: "C3", bFrom: "C3", bTo: "E5", want: true},
		{name: "one inside the other", aFrom: "A1", aTo: "F6", bFrom: "B2", bTo: "C3", want: true},
		{name: "crossing", aFrom: "A2", aTo: "F2", bFrom: "C1", bTo: "C5", want: true},
		{name: "diagonal miss", aFrom: "A1", aTo: "B2", bFrom: "C3", bTo: "D4", want: false},
		// Corners written the other way round describe the same area.
		{name: "reversed corners still overlap", aFrom: "C3", aTo: "A1", bFrom: "B2", bTo: "B2", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := mustRect(t, tt.aFrom, tt.aTo)
			b := mustRect(t, tt.bFrom, tt.bTo)

			if got := a.Overlaps(b); got != tt.want {
				t.Errorf("%s overlaps %s: got %v, want %v", a, b, got, tt.want)
			}
			// Overlap is symmetric; an asymmetric implementation would let one
			// ordering of the widget list prove disjoint and the other not.
			if got := b.Overlaps(a); got != tt.want {
				t.Errorf("%s overlaps %s (reversed): got %v, want %v", b, a, got, tt.want)
			}
		})
	}
}

func TestRectNormalized(t *testing.T) {
	r := Rect{From: Cell{Col: 3, Row: 3}, To: Cell{Col: 1, Row: 1}}
	n := r.Normalized()
	if n.From.Col != 1 || n.From.Row != 1 || n.To.Col != 3 || n.To.Row != 3 {
		t.Fatalf("got %s, want A1:C3", n)
	}
	if got := r.String(); got != "A1:C3" {
		t.Errorf("String: got %s, want A1:C3", got)
	}
}
