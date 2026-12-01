package retry

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
)

// IsPermanentTransport reports whether a transport error cannot succeed on retry:
// certificate trust and validation failures, a server that is not speaking
// TLS, and DNS names that do not resolve. Everything else, including unknown
// errors, is treated as transient.
func IsPermanentTransport(err error) bool {
	var (
		unknownAuthority x509.UnknownAuthorityError
		certInvalid      x509.CertificateInvalidError
		hostname         x509.HostnameError
		systemRoots      x509.SystemRootsError
		constraint       x509.ConstraintViolationError
		recordHeader     tls.RecordHeaderError
	)
	switch {
	case errors.As(err, &unknownAuthority),
		errors.As(err, &certInvalid),
		errors.As(err, &hostname),
		errors.As(err, &systemRoots),
		errors.As(err, &constraint),
		errors.As(err, &recordHeader):
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return true
	}
	return false
}

// WithoutPermanentTransportRetries stops Do from retrying transport errors
// that cannot succeed on a later attempt, as reported by
// IsPermanentTransport. Without it, Do retries every transport error except
// context cancellation.
func WithoutPermanentTransportRetries() HTTPOption {
	return func(c *HTTPConfig) {
		c.RetryTransport = func(err error) bool { return !IsPermanentTransport(err) }
	}
}
