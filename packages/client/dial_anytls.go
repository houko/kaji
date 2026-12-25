//go:build !js

package client

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// AnyTLSHTTPClient returns an HTTP client whose every connection goes through the target's AnyTLS server to its daemon, with the base URL to address the daemon by.
func AnyTLSHTTPClient(t anytls.Target) (*http.Client, string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, "", err
	}
	if err := t.Check(); err != nil {
		return nil, "", err
	}
	tr := &http.Transport{
		// The TLS session is kept for the next connection already.
		DisableKeepAlives: true,
		// Whatever the URL or a redirect names, the only destination is the daemon.
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return anytls.Dial(ctx, t) },
	}
	hc := &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return hc, "http://" + t.Daemon, nil
}

// anyTLSDialOptions resolves an anytls:// daemon URL to the WebSocket URL and the dial options that reach it.
func anyTLSDialOptions(rawURL string) (string, *websocket.DialOptions, error) {
	t, err := anytls.ParseURI(rawURL)
	if err != nil {
		return "", nil, err
	}
	hc, base, err := AnyTLSHTTPClient(t)
	if err != nil {
		return "", nil, err
	}
	return strings.Replace(base, "http://", "ws://", 1) + "/ws", &websocket.DialOptions{HTTPClient: hc}, nil
}
