package config

import (
	"reflect"
	"slices"
	"testing"
)

// A suggestion is only useful if the key it names is one a config can write.
//
// Value and Duration decode themselves from a scalar, so their Go fields are
// never TOML keys. Walking into them offers `expr` and `literal` as corrections
// for a mistyped key, and no config can contain either.
func TestSuggestionsNameOnlyKeysAConfigCanWrite(t *testing.T) {
	never := []string{"expr", "literal"}

	for _, tt := range []struct {
		kind string
		keys []string
	}{
		{"global", globalKeys()},
		{"request", requestKeys()},
		{"form", formKeys()},
		{"klyft", klyftKeys()},
		{"view", viewKeys()},
	} {
		for _, key := range never {
			if slices.Contains(tt.keys, key) {
				t.Errorf("%s suggests %q, which no config file can contain", tt.kind, key)
			}
		}
	}
}

// The keys that carry a Value or a Duration must survive the rule above, or it
// would pass by dropping the field along with its insides.
func TestSuggestionsKeepTheKeysThoseTypesSitUnder(t *testing.T) {
	for _, tt := range []struct {
		kind string
		keys []string
		want []string
	}{
		{"request", requestKeys(), []string{"timeout", "interval", "header", "query", "body"}},
		{"view", viewKeys(), []string{"confirm", "label", "refresh"}},
	} {
		for _, key := range tt.want {
			if !slices.Contains(tt.keys, key) {
				t.Errorf("%s no longer suggests %q", tt.kind, key)
			}
		}
	}
}

// Nothing in the config surface may unmarshal itself and also carry keys, since
// the walk stops at the first of those. A type that did both would lose its
// keys silently.
func TestNoSelfDecodingTypeAlsoHasKeys(t *testing.T) {
	for _, v := range []any{Value{}, Duration(0)} {
		if got := knownKeys(reflect.TypeOf(v)); len(got) != 0 {
			t.Errorf("%T contributes keys %v", v, got)
		}
	}
}

// The options are every key the type tree holds at any depth, so a name valid
// deeper down matches itself exactly. Answering an unknown `label` on a view
// with "Did you mean label?" tells the reader the key is both wrong and right.
func TestAHintNeverOffersBackTheNameItRejected(t *testing.T) {
	if got := hintNearest("label", viewKeys()); got != "" {
		t.Errorf("hint for a name that is valid elsewhere: %q", got)
	}
	// A genuine typo still gets its correction.
	if got := hintNearest("labl", viewKeys()); got != `Did you mean "label"?` {
		t.Errorf("hint for a typo: %q", got)
	}
}
