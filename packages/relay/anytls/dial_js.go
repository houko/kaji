package anytls

import (
	"context"
	"errors"
	"net"
)

// Supported reports whether this build can open the TLS connection AnyTLS needs.
const Supported = false

// ErrRefused reports a server that hung up right after the sign-in, which is its only answer to a wrong password.
var ErrRefused = errors.New("the AnyTLS server closed the connection; check the AnyTLS password")

// CertificateError reports a server whose certificate is not trusted, or is not the pinned one.
type CertificateError struct {
	Fingerprint string
	Err         error
}

func (e *CertificateError) Error() string { return e.Err.Error() }

// Dial has no TCP connections to use in a browser.
func Dial(context.Context, Target) (net.Conn, error) {
	return nil, errors.New("AnyTLS needs the desktop or phone app, or the CLI")
}
