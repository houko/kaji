package client

import (
	"context"
	"fmt"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// DialTransport opens a WebSocket to a daemon. An ssh:// URL (sshtunnel.ParseURI) reaches the daemon through the system ssh client, an anytls:// URL (anytls.ParseURI) through an AnyTLS server.
func DialTransport(ctx context.Context, rawURL string) (relay.Transport, error) {
	dialURL := rawURL
	var opts *websocket.DialOptions
	var err error
	switch {
	case strings.HasPrefix(strings.TrimSpace(rawURL), "ssh://"):
		dialURL, opts, err = sshDialOptions(rawURL)
	case anytls.IsURI(rawURL):
		dialURL, opts, err = anyTLSDialOptions(rawURL)
	default:
		opts = directDialOptions()
	}
	if err != nil {
		return nil, err
	}
	return dialWebSocket(ctx, dialURL, "", opts)
}

// dialWebSocket upgrades the connection to a Noise NK E2EE transport when daemonKey (the daemon's base64 X25519 public key) is set.
func dialWebSocket(ctx context.Context, dialURL, daemonKey string, opts *websocket.DialOptions) (relay.Transport, error) {
	conn, _, err := websocket.Dial(ctx, dialURL, opts)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", protocol.URLWithoutPassword(dialURL), err)
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	if daemonKey == "" {
		return relay.RawTransport{Conn: conn}, nil
	}
	pubKey, err := relay.DecodeKeyBase64(daemonKey)
	if err != nil {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("decode daemon public key: %w", err)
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
