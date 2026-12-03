//go:build js || ios || android

package sshtunnel

import (
	"context"
	"net"
)

// DialContext needs the system ssh client, which only desktop builds run.
func DialContext(context.Context, Target) (net.Conn, error) {
	return nil, &BootstrapError{Code: ErrBootstrapUnsupported}
}
