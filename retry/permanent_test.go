package retry

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsPermanentTransport(t *testing.T) {
	wrapped := fmt.Errorf("dial: %w", x509.UnknownAuthorityError{})
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"unknown authority", x509.UnknownAuthorityError{}, true},
		{"certificate invalid", x509.CertificateInvalidError{Reason: x509.Expired}, true},
		{"hostname", x509.HostnameError{Host: "example.com"}, true},
		{"system roots", x509.SystemRootsError{}, true},
		{"constraint violation", x509.ConstraintViolationError{}, true},
		{"not a tls server", tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}, true},
		{"dns not found", &net.DNSError{Err: "no such host", Name: "nope.invalid", IsNotFound: true}, true},
		{"dns timeout", &net.DNSError{Err: "timeout", IsTimeout: true}, false},
		{"wrapped permanent", wrapped, true},
		{"generic", errors.New("connection reset"), false},
		{"eof", io.EOF, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPermanentTransport(tc.err); got != tc.want {
				t.Errorf("IsPermanentTransport(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// countingFunc adapts a RoundTrip function and counts attempts.
func countingFunc(attempts *int, f func(*http.Request) (*http.Response, error)) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		*attempts++
		return f(r)
	})
}

func doRequest(t *testing.T, client *http.Client, url string, opts ...HTTPOption) error {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := Do(t.Context(), client, req, opts...)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func fastRetry() []HTTPOption {
	return []HTTPOption{
		WithBaseDelay(time.Millisecond),
		WithJitter(func(d time.Duration) time.Duration { return d }),
	}
}

// A certificate the client does not trust must fail on the first attempt.
func TestWithoutPermanentTransportRetriesTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	var attempts int
	// The default transport does not trust the test server's certificate.
	client := &http.Client{Transport: countingFunc(&attempts, http.DefaultTransport.RoundTrip)}
	opts := append(fastRetry(), WithoutPermanentTransportRetries())
	err := doRequest(t, client, srv.URL, opts...)
	if err == nil {
		t.Fatal("expected a certificate error")
	}
	if !IsPermanentTransport(err) {
		t.Fatalf("err = %v, want a permanent error", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
}

// Without the option, the same permanent failure is retried: that is the
// default behaviour the option opts out of.
func TestDefaultRetriesPermanentTransportErrors(t *testing.T) {
	var attempts int
	client := &http.Client{Transport: countingFunc(&attempts, func(*http.Request) (*http.Response, error) {
		return nil, x509.UnknownAuthorityError{}
	})}
	opts := append(fastRetry(), WithMaxAttempts(3))
	if err := doRequest(t, client, "https://example.invalid", opts...); err == nil {
		t.Fatal("expected an error")
	}
	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}
}

// WithoutPermanentTransportRetries must leave transient errors retryable.
func TestWithoutPermanentTransportRetriesKeepsTransient(t *testing.T) {
	var attempts int
	client := &http.Client{Transport: countingFunc(&attempts, func(*http.Request) (*http.Response, error) {
		if attempts < 3 {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("{}")),
			Header:     http.Header{},
		}, nil
	})}
	opts := append(fastRetry(), WithMaxAttempts(3), WithoutPermanentTransportRetries())
	if err := doRequest(t, client, "https://example.invalid", opts...); err != nil {
		t.Fatalf("err = %v, want success on the third attempt", err)
	}
	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
