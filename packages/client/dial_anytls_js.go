package client

import (
	"errors"

	"github.com/coder/websocket"
)

// anyTLSDialOptions has no TCP connections to use in a browser.
func anyTLSDialOptions(string) (string, *websocket.DialOptions, error) {
	return "", nil, errors.New("anytls:// hosts need the desktop or phone app, or the CLI")
}
