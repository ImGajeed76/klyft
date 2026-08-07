package config

import (
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

func TestValueDecoding(t *testing.T) {
	tests := []struct {
		name        string
		src         string
		wantExpr    Expr
		wantLiteral any
	}{
		{
			name:        "plain string stays a literal",
			src:         `v = "Service name"`,
			wantLiteral: "Service name",
		},
		{
			name:     "string with delimiters is an expression",
			src:      `v = "{{ form.name }}"`,
			wantExpr: "{{ form.name }}",
		},
		{
			name:     "expression embedded in surrounding text",
			src:      `v = "Only {{ remaining }} left"`,
			wantExpr: "Only {{ remaining }} left",
		},
		{
			// The reason Value exists: a bool must survive as a bool so the
			// upstream receives JSON true rather than the string "true".
			name:        "boolean keeps its type",
			src:         `v = true`,
			wantLiteral: true,
		},
		{
			name:        "integer keeps its type",
			src:         `v = 8`,
			wantLiteral: int64(8),
		},
		{
			name:        "a string that merely mentions braces is not an expression",
			src:         `v = "use { and } freely"`,
			wantLiteral: "use { and } freely",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var doc struct {
				V Value `toml:"v"`
			}
			if _, err := toml.Decode(tt.src, &doc); err != nil {
				t.Fatalf("decode: %v", err)
			}

			if doc.V.Expr != tt.wantExpr {
				t.Errorf("expr: got %q, want %q", doc.V.Expr, tt.wantExpr)
			}
			if doc.V.Literal != tt.wantLiteral {
				t.Errorf("literal: got %#v, want %#v", doc.V.Literal, tt.wantLiteral)
			}
			if got, want := doc.V.IsExpr(), tt.wantExpr != ""; got != want {
				t.Errorf("IsExpr: got %v, want %v", got, want)
			}
		})
	}
}

func TestValueRejectsUnclosedExpression(t *testing.T) {
	var doc struct {
		V Value `toml:"v"`
	}
	_, err := toml.Decode(`v = "{{ form.name"`, &doc)
	if err == nil {
		t.Fatal("want an error for an expression that never closes, got nil")
	}
}

func TestDurationDecoding(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		want    time.Duration
		wantErr bool
	}{
		{name: "seconds", src: `d = "10s"`, want: 10 * time.Second},
		{name: "minutes and seconds", src: `d = "1m30s"`, want: 90 * time.Second},
		{name: "milliseconds", src: `d = "300ms"`, want: 300 * time.Millisecond},
		{name: "not a string", src: `d = 10`, wantErr: true},
		{name: "unparseable", src: `d = "soon"`, wantErr: true},
		{name: "negative is rejected", src: `d = "-5s"`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var doc struct {
				D Duration `toml:"d"`
			}
			_, err := toml.Decode(tt.src, &doc)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("want an error, got %v", doc.D)
				}
				return
			}
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if doc.D.Duration() != tt.want {
				t.Errorf("got %v, want %v", doc.D.Duration(), tt.want)
			}
		})
	}
}

func TestDurationOr(t *testing.T) {
	var zero Duration
	if got := zero.Or(2 * time.Second); got != 2*time.Second {
		t.Errorf("omitted duration: got %v, want the fallback 2s", got)
	}

	set := Duration(5 * time.Second)
	if got := set.Or(2 * time.Second); got != 5*time.Second {
		t.Errorf("set duration: got %v, want 5s", got)
	}
}

// Zero and absent decode to the same thing, so "0s" would silently take the
// default rather than the nothing it asks for. There is no duration on a klyft
// where zero means anything.
func TestZeroDurationIsRefused(t *testing.T) {
	var d Duration
	if err := d.UnmarshalTOML("0s"); err == nil {
		t.Error(`"0s" was accepted`)
	}
	if err := d.UnmarshalTOML("0"); err == nil {
		t.Error(`"0" was accepted`)
	}
	if err := d.UnmarshalTOML("1ms"); err != nil {
		t.Errorf("a real duration was refused: %v", err)
	}
}
