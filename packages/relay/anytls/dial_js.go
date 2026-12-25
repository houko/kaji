package anytls

import (
	"context"
	"errors"
	"net"
)

// Supported reports whether this build can open the TLS connection AnyTLS needs.
const Supported = false

// Dial has no TCP connections to use in a browser.
func Dial(context.Context, Target) (net.Conn, error) {
	return nil, errors.New("AnyTLS needs the desktop or phone app, or the CLI")
}
