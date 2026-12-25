package anytls

import (
	"errors"
	"fmt"
)

// ErrRefused reports a server that hung up right after the sign-in, which is its only answer to a wrong password.
var ErrRefused = errors.New("the AnyTLS server closed the connection; check the AnyTLS password")

// CertificateError reports a server whose certificate is not trusted, or is not the pinned one.
type CertificateError struct {
	Fingerprint string // hex SHA-256 of the certificate the server showed
	Err         error
}

func (e *CertificateError) Error() string {
	return fmt.Sprintf("the certificate of the AnyTLS server is not trusted: %v. If your server's certificate has the SHA-256 fingerprint %s, add it to the connection", e.Err, e.Fingerprint)
}

func (e *CertificateError) Unwrap() error { return e.Err }

// UnreachableError reports a server that took the connection but could not reach the daemon.
type UnreachableError struct {
	Reason string // what the server said
}

func (e *UnreachableError) Error() string {
	return "the AnyTLS server could not reach the computer: " + e.Reason
}
