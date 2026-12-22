//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Timing of the relay control socket, matching Paseo's relay-transport.ts.
var (
	relayControlPingInterval = 10 * time.Second
	relayControlReadyTimeout = 8 * time.Second
	relayDataOpenTimeout     = 15 * time.Second
	relayMaxBackoff          = 30 * time.Second
)

// relayConnector keeps the daemon's outbound v2 relay presence (Paseo relay-transport.ts): one control socket at `<relay>/ws?role=server&serverId=<id>&v=2`, and one data socket per client connectionId announced by the relay ("sync" / "connected"). Each data socket runs the Noise NK responder handshake and is then served like any other session.
type relayConnector struct {
	d        *Daemon
	endpoint string
	useTLS   bool
	serverID string
	ctx      context.Context
	cancel   context.CancelFunc

	mu   sync.Mutex
	data map[string]*relayDataConn
}

// relayDataConn is one running data socket; entries are compared by pointer so an exiting socket never removes its replacement.
type relayDataConn struct{ cancel context.CancelFunc }

// relayWebSocketURL builds a relay URL from a configured endpoint (a ws(s):// or http(s):// URL, or host[:port] completed with useTLS).
func relayWebSocketURL(endpoint string, useTLS bool, serverID, connectionID string) (string, error) {
	raw := strings.TrimSpace(endpoint)
	if !strings.Contains(raw, "://") {
		if useTLS {
			raw = "wss://" + raw
		} else {
			raw = "ws://" + raw
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/ws"
	}
	q := u.Query()
	q.Set("serverId", serverID)
	q.Set("role", "server")
	q.Set("v", relay.RelayVersionV2)
	if connectionID != "" {
		q.Set("connectionId", connectionID)
	} else {
		q.Del("connectionId")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// restartRelayConnector stops the running connector and starts a new one when the config enables an external relay. A relay URL that points at this daemon's own /relay/ws ingress needs no outbound presence.
func (d *Daemon) restartRelayConnector() {
	if d.conn == nil {
		return
	}
	cfg := d.cfgMgr.Config()
	d.conn.relayM.Lock()
	defer d.conn.relayM.Unlock()
	endpoint := strings.TrimSpace(cfg.RelayURL)
	enabled := cfg.RelayEnabled && !d.opts.StudioPractice && endpoint != "" && !strings.HasSuffix(strings.TrimRight(endpoint, "/"), "/relay/ws")
	if endpoint == config.DefaultRelayURL && os.Getenv("KAJI_DISABLE_DEFAULT_RELAY") == "1" {
		enabled = false
	}
	if current := d.conn.relay; current != nil && enabled && current.endpoint == endpoint && current.useTLS == cfg.RelayUseTLS {
		return
	}
	if d.conn.relay != nil {
		d.conn.relay.stop()
		d.conn.relay = nil
	}
	if !enabled {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	rc := &relayConnector{
		d:        d,
		endpoint: endpoint,
		useTLS:   cfg.RelayUseTLS,
		serverID: d.cfgMgr.ServerID(),
		ctx:      ctx,
		cancel:   cancel,
		data:     make(map[string]*relayDataConn),
	}
	d.conn.relay = rc
	go rc.run()
}

func (rc *relayConnector) stop() {
	rc.cancel()
	rc.mu.Lock()
	for id, dc := range rc.data {
		dc.cancel()
		delete(rc.data, id)
	}
	rc.mu.Unlock()
}

func (rc *relayConnector) run() {
	attempt := 0
	for rc.ctx.Err() == nil {
		ready := rc.serveControl()
		if ready {
			attempt = 0
		}
		attempt++
		delay := time.Duration(attempt) * time.Second
		if delay > relayMaxBackoff {
			delay = relayMaxBackoff
		}
		t := time.NewTimer(delay)
		select {
		case <-rc.ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// serveControl runs one control socket until it fails; it reports whether the relay ever answered with a control message.
func (rc *relayConnector) serveControl() bool {
	wsURL, err := relayWebSocketURL(rc.endpoint, rc.useTLS, rc.serverID, "")
	if err != nil {
		return false
	}
	dctx, dcancel := context.WithTimeout(rc.ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dctx, wsURL, nil)
	dcancel()
	if err != nil {
		return false
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1024 * 1024)

	ctx, cancel := context.WithCancel(rc.ctx)
	defer cancel()
	readyCh := make(chan struct{})
	var readyOnce sync.Once
	markReady := func() { readyOnce.Do(func() { close(readyCh) }) }

	// The relay must speak within relayControlReadyTimeout; afterwards a failed ping (no pong in time) marks the control socket stale.
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-readyCh:
		case <-time.After(relayControlReadyTimeout):
			_ = conn.Close(websocket.StatusPolicyViolation, "relay control not ready")
			return
		}
		tick := time.NewTicker(relayControlPingInterval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				pctx, pcancel := context.WithTimeout(ctx, 3*relayControlPingInterval)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					_ = conn.Close(websocket.StatusGoingAway, "relay control stale")
					return
				}
			}
		}
	}()

	ready := false
	for {
		mt, data, err := conn.Read(ctx)
		if err != nil {
			return ready
		}
		if mt != websocket.MessageText {
			continue
		}
		var msg relay.RelayControlMessage
		if json.Unmarshal(data, &msg) != nil || msg.Type == "" {
			continue
		}
		ready = true
		markReady()
		switch msg.Type {
		case "ping":
			pong, _ := json.Marshal(relay.RelayControlMessage{Type: "pong", TS: time.Now().UnixMilli()})
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			_ = conn.Write(wctx, websocket.MessageText, pong)
			wcancel()
		case "sync":
			for _, id := range msg.ConnectionIDs {
				rc.ensureData(strings.TrimSpace(id))
			}
		case "connected":
			rc.ensureData(strings.TrimSpace(msg.ConnectionID))
		case "disconnected":
			rc.mu.Lock()
			if dc, ok := rc.data[msg.ConnectionID]; ok {
				dc.cancel()
				delete(rc.data, msg.ConnectionID)
			}
			rc.mu.Unlock()
		}
	}
}

// ensureData opens the per-connection data socket for connectionID unless one is already running.
func (rc *relayConnector) ensureData(connectionID string) {
	if connectionID == "" || rc.ctx.Err() != nil {
		return
	}
	rc.mu.Lock()
	if _, ok := rc.data[connectionID]; ok {
		rc.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(rc.ctx)
	dc := &relayDataConn{cancel: cancel}
	rc.data[connectionID] = dc
	rc.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			rc.mu.Lock()
			if rc.data[connectionID] == dc {
				delete(rc.data, connectionID)
			}
			rc.mu.Unlock()
		}()
		wsURL, err := relayWebSocketURL(rc.endpoint, rc.useTLS, rc.serverID, connectionID)
		if err != nil {
			return
		}
		dctx, dcancel := context.WithTimeout(ctx, relayDataOpenTimeout)
		conn, _, err := websocket.Dial(dctx, wsURL, nil)
		dcancel()
		if err != nil {
			return
		}
		conn.SetReadLimit(16 * 1024 * 1024)
		hctx, hcancel := context.WithTimeout(ctx, 15*time.Second)
		st, err := relay.HandshakeServer(hctx, conn, rc.d.cfgMgr.KeyPair())
		hcancel()
		if err != nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "e2ee handshake failed")
			return
		}
		rc.d.serveTransport(ctx, st, connMeta{transport: protocol.SessionTransportRelay, remoteAddr: "relay:" + connectionID})
	}()
}
