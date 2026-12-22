//go:build !js

package client

import (
	"context"
	"fmt"
	"net/http"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// TailnetDialer is reused by session, file and tunnel sockets. Never follow a redirect or fall back to a system route.
func TailnetDialer(node *tailnet.Node, endpoint, key string) func(context.Context) (relay.Transport, error) {
	return func(ctx context.Context) (relay.Transport, error) {
		if node == nil || !tailnet.ValidEndpoint(endpoint) {
			return nil, fmt.Errorf("invalid Tailscale endpoint")
		}
		if _, err := relay.DecodeKeyBase64(key); err != nil {
			return nil, err
		}
		hc := &http.Client{
			Transport:     &http.Transport{DialContext: node.Dial},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		return dialWebSocket(ctx, endpoint, key, &websocket.DialOptions{HTTPClient: hc})
	}
}
