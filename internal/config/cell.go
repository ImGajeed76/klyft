package config

import (
	"errors"
	"fmt"
	"strings"
)

// Cell is a position on a view's grid, written the way a spreadsheet writes it:
// letters for the column, digits for the row, both 1-indexed.
//
// Coordinates rather than sequential cell numbers, because a coordinate stays
// put when the grid width changes. Numbering cells 1..N and referring to a
// start and end would rescramble every widget the moment grid_scale moved.
type Cell struct {
	// Col is 1-indexed: A is 1.
	Col int
	// Row is 1-indexed, as written.
	Row int
}

// ParseCell reads a spreadsheet reference such as "A1" or "AC12".
//
// Written by hand rather than with a pattern because a regex here would accept
// things it should not and produce an error message nobody can act on. Walking
// the string means every rejection can say exactly what was wrong with it.
func ParseCell(s string) (Cell, error) {
	ref := strings.TrimSpace(s)
	if ref == "" {
		return Cell{}, errors.New("empty cell reference")
	}

	var col, row int
	var sawLetter, sawDigit bool

	for i, r := range ref {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
			if sawDigit {
				return Cell{}, fmt.Errorf(
					"cell %q puts a letter after a digit; write the column letters first, as in A1", ref)
			}
			// Base-26 with no zero digit: A is 1, Z is 26, AA is 27.
			upper := r
			if r >= 'a' && r <= 'z' {
				upper = r - 'a' + 'A'
			}
			col = col*26 + int(upper-'A') + 1
			sawLetter = true

		case r >= '0' && r <= '9':
			if !sawLetter {
				return Cell{}, fmt.Errorf(
					"cell %q starts with a digit; a cell is column letters then a row number, as in A1", ref)
			}
			row = row*10 + int(r-'0')
			sawDigit = true

		default:
			return Cell{}, fmt.Errorf("cell %q contains %q, which is not a letter or digit (at position %d)", ref, r, i+1)
		}
	}

	if !sawDigit {
		return Cell{}, fmt.Errorf("cell %q has no row number; write it as %s1", ref, strings.ToUpper(ref))
	}
	if row == 0 {
		return Cell{}, fmt.Errorf("cell %q has row 0; rows start at 1", ref)
	}

	return Cell{Col: col, Row: row}, nil
}

// UnmarshalTOML lets a cell be written as a bare string in config.
func (c *Cell) UnmarshalTOML(data any) error {
	s, ok := data.(string)
	if !ok {
		return fmt.Errorf("cell must be a string such as \"A1\", got %T", data)
	}
	parsed, err := ParseCell(s)
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// String renders the cell back to spreadsheet notation.
func (c Cell) String() string {
	if c.Col <= 0 || c.Row <= 0 {
		return "<invalid>"
	}
	var letters []byte
	for n := c.Col; n > 0; n = (n - 1) / 26 {
		letters = append([]byte{byte('A' + (n-1)%26)}, letters...)
	}
	return fmt.Sprintf("%s%d", letters, c.Row)
}

// IsZero reports whether the cell was omitted.
func (c Cell) IsZero() bool { return c.Col == 0 && c.Row == 0 }

// Rect is an inclusive rectangle of grid cells, as From and To corners.
type Rect struct {
	From Cell
	To   Cell
}

// Normalized returns the rectangle with its corners ordered, so From is always
// the top left. Writing from = "C3" and to = "A1" describes the same area, and
// a reader should not have to care.
func (r Rect) Normalized() Rect {
	out := r
	if out.From.Col > out.To.Col {
		out.From.Col, out.To.Col = out.To.Col, out.From.Col
	}
	if out.From.Row > out.To.Row {
		out.From.Row, out.To.Row = out.To.Row, out.From.Row
	}
	return out
}

// Overlaps reports whether two rectangles share any cell.
func (r Rect) Overlaps(other Rect) bool {
	a, b := r.Normalized(), other.Normalized()
	return a.From.Col <= b.To.Col && b.From.Col <= a.To.Col &&
		a.From.Row <= b.To.Row && b.From.Row <= a.To.Row
}

// String renders the rectangle as a spreadsheet range.
func (r Rect) String() string {
	n := r.Normalized()
	return n.From.String() + ":" + n.To.String()
}
