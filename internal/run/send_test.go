package run

import (
	"math"
	"reflect"
	"testing"
)

func TestResponseNumbers(t *testing.T) {
	for _, tc := range []struct {
		body string
		want any
	}{
		{"[0,42,1.5,1e9,9007199254740991]\r\n", []any{0.0, 42.0, 1.5, 1e9, 9007199254740991.0}},
		{"-9007199254740993", int64(-9007199254740993)},
		{"9223372036854775807", int64(math.MaxInt64)},
		{"18446744073709551615", uint64(math.MaxUint64)},
		{"[1e999]", "[1e999]"},
		{"123 false", "123 false"},
		{"123junk", "123junk"},
	} {
		got := responseValue([]byte(tc.body))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q decoded as %#v (%T), want %#v (%T)", tc.body, got, got, tc.want, tc.want)
		}
	}
}
