//go:build !js

package client

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// SSHHTTPClient returns an HTTP client whose every connection runs `ssh -W` to the target's daemon port, with the loopback base URL to address it by.
func SSHHTTPClient(t sshtunnel.Target) (*http.Client, string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, "", err
	}
	// No keep-alive: an idle pooled connection would keep its ssh process running.
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return sshtunnel.DialContext(ctx, t)
		},
	}
	return &http.Client{Transport: tr}, fmt.Sprintf("http://127.0.0.1:%d", t.DaemonPort), nil
}

// sshDialOptions resolves an ssh:// daemon URL to the WebSocket URL and dial options that reach it through the system ssh client.
func sshDialOptions(rawURL string) (string, *websocket.DialOptions, error) {
	t, err := sshtunnel.ParseURI(rawURL)
	if err != nil {
		return "", nil, err
	}
	hc, base, err := SSHHTTPClient(t)
	if err != nil {
		return "", nil, err
	}
	return strings.Replace(base, "http://", "ws://", 1) + "/ws", &websocket.DialOptions{HTTPClient: hc}, nil
}
