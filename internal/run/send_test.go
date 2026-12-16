package run

import (
	"context"
	"crypto/tls"
	"errors"
	"math"
	"net"
	"net/http"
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

type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, f.err
}

func TestSendFailureCause(t *testing.T) {
	for _, tc := range []struct {
		err   error
		cause string
	}{
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "cancelled"},
		{&net.OpError{Op: "dial", Err: &net.DNSError{Name: "private.invalid"}}, "dns"},
		{&tls.CertificateVerificationError{Err: errors.New("private certificate")}, "tls"},
		{errors.New("private transport error"), "transport"},
	} {
		t.Run(tc.cause, func(t *testing.T) {
			e := newExecutor(t, "https://private.invalid", nil)
			e.verifying.Transport = failingTransport{tc.err}
			res := e.Do(t.Context(), decodeRequest(t, "[send]\npath = \"/private\"\n"), nil, nil)
			if res.Outcome != OutcomeError || res.Status != 0 || res.Cause != tc.cause {
				t.Errorf("got %s, status %d, cause %q", res.Outcome, res.Status, res.Cause)
			}
		})
	}
}
