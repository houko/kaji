package client

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm/kaji/pkg/protocol"
	"github.com/yldm/kaji/pkg/relay"
	"github.com/yldm/kaji/pkg/sshtunnel"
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

// DialTransport opens a WebSocket to a daemon and, when relayPublicKey is set, upgrades it to a Noise NK E2EE transport. relayServerID adds the relay v2 routing query. An ssh:// URL (sshtunnel.ParseURI) reaches the daemon through the system ssh client.
func DialTransport(ctx context.Context, rawURL, relayPublicKey, relayServerID string) (relay.Transport, error) {
	dialURL := rawURL
	if relayPublicKey != "" {
		dialURL = RelayClientURL(rawURL, relayServerID)
	}
	var opts *websocket.DialOptions
	if strings.HasPrefix(strings.TrimSpace(rawURL), "ssh://") {
		t, err := sshtunnel.ParseURI(rawURL)
		if err != nil {
			return nil, err
		}
		hc, base, err := SSHHTTPClient(t)
		if err != nil {
			return nil, err
		}
		dialURL = strings.Replace(base, "http://", "ws://", 1) + "/ws"
		opts = &websocket.DialOptions{HTTPClient: hc}
	}
	conn, _, err := websocket.Dial(ctx, dialURL, opts)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", rawURL, err)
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
