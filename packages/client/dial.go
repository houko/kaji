package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// RelayClientURL adds the relay v2 routing query (role=client, serverId, v=2) to a relay URL. URLs that already carry a role are returned unchanged, so a daemon's own /relay/ws ingress and pre-built links keep working.
func RelayClientURL(raw, serverID string) string {
	serverID = strings.TrimSpace(serverID)
	if serverID == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	if q.Get("role") != "" {
		return raw
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/ws"
	}
	q.Set("role", "client")
	q.Set("serverId", serverID)
	q.Set("v", "2")
	u.RawQuery = q.Encode()
	return u.String()
}

// DialTransport opens a WebSocket to a daemon and, when relayPublicKey is set, upgrades it to a Noise NK E2EE transport. relayServerID adds the relay v2 routing query. An ssh:// URL (sshtunnel.ParseURI) reaches the daemon through the system ssh client.
func DialTransport(ctx context.Context, rawURL, relayPublicKey, relayServerID string) (relay.Transport, error) {
	dialURL := rawURL
	if relayPublicKey != "" {
		dialURL = RelayClientURL(rawURL, relayServerID)
	}
	var opts *websocket.DialOptions
	if strings.HasPrefix(strings.TrimSpace(rawURL), "ssh://") {
		var err error
		if dialURL, opts, err = sshDialOptions(rawURL); err != nil {
			return nil, err
		}
	}
	return dialWebSocket(ctx, dialURL, relayPublicKey, opts)
}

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

func dialWebSocket(ctx context.Context, dialURL, relayPublicKey string, opts *websocket.DialOptions) (relay.Transport, error) {
	conn, _, err := websocket.Dial(ctx, dialURL, opts)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", dialURL, err)
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	if relayPublicKey == "" {
		return relay.RawTransport{Conn: conn}, nil
	}
	pubKey, err := relay.DecodeKeyBase64(relayPublicKey)
	if err != nil {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("decode relay public key: %w", err)
	}
	st, err := relay.HandshakeClient(ctx, conn, pubKey)
	if err != nil {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("noise nk handshake: %w", err)
	}
	return st, nil
}

func (c *Client) helloClientInfo() *protocol.HelloClientInfo {
	if c.opts.ClientName == "" && c.opts.Platform == "" {
		return nil
	}
	return &protocol.HelloClientInfo{Name: c.opts.ClientName, Platform: c.opts.Platform}
}
