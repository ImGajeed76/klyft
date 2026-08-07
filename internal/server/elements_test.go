package server

import (
	"log/slog"
	"testing"

	"github.com/ImGajeed76/klyft/internal/web"
)

// A pattern with a quantifier and a group in it, so the test covers one that a
// naive escaper would mangle on the way to the HTML attribute.
const dnsLabel = "[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?"

func TestConstraintsHold(t *testing.T) {
	cases := []struct {
		name string
		view web.ElementView
		want bool
	}{
		{"no constraints", web.ElementView{Value: "anything"}, true},

		{"hostname ok", web.ElementView{Value: "web-01", Pattern: dnsLabel}, true},
		{"hostname with spaces", web.ElementView{Value: "my test run", Pattern: dnsLabel}, false},
		{"hostname leading hyphen", web.ElementView{Value: "-web", Pattern: dnsLabel}, false},
		{"hostname trailing hyphen", web.ElementView{Value: "web-", Pattern: dnsLabel}, false},
		{"single character", web.ElementView{Value: "a", Pattern: dnsLabel}, true},

		// A browser anchors at both ends: "web 01" must not pass by matching
		// "web".
		{"partial match rejected", web.ElementView{Value: "web 01", Pattern: "web"}, false},

		{"unparseable pattern passes", web.ElementView{Value: "x", Pattern: "([a-z"}, true},

		{"under minlength", web.ElementView{Value: "ab", MinLength: "3"}, false},
		{"at minlength", web.ElementView{Value: "abc", MinLength: "3"}, true},
		{"over maxlength", web.ElementView{Value: "abcd", MaxLength: "3"}, false},

		// Counted in runes, as HTML counts them. Four bytes, one character.
		{"multi-byte counts as one", web.ElementView{Value: "\U0001F600", MaxLength: "1"}, true},

		{"under min", web.ElementView{Value: "0", Min: "1"}, false},
		{"over max", web.ElementView{Value: "9", Max: "8"}, false},
		{"within bounds", web.ElementView{Value: "4", Min: "1", Max: "8"}, true},

		// Bounds only mean something for a number. A non-numeric value is left
		// to the pattern and length rules rather than being rejected outright.
		{"bounds ignore non-numeric", web.ElementView{Value: "auto", Min: "1", Max: "8"}, true},

		// An unparseable bound is a config mistake; same reasoning as a bad
		// pattern.
		{"unparseable bound ignored", web.ElementView{Value: "4", Max: "eight"}, true},

		// step counts from min, as HTML does, so min 1 step 2 admits the odd
		// numbers rather than the even ones.
		{"on the step grid", web.ElementView{Value: "3", Min: "1", Step: "2"}, true},
		{"off the step grid", web.ElementView{Value: "4", Min: "1", Step: "2"}, false},
		{"fractional cores rejected", web.ElementView{Value: "2.5", Min: "1", Step: "1"}, false},
		{"no min counts from zero", web.ElementView{Value: "4", Step: "2"}, true},

		// Binary floating point does not represent 0.1, so an exact remainder
		// test would reject a value the browser's own spinner produced.
		{"decimal step tolerated", web.ElementView{Value: "0.3", Step: "0.1"}, true},
	}

	s := &Server{log: slog.New(slog.DiscardHandler)}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.constraintsHold(&tc.view); got != tc.want {
				t.Errorf("constraintsHold(%+v) = %v, want %v", tc.view, got, tc.want)
			}
		})
	}
}
