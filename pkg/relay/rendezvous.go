//go:build !js

package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Relay protocol versions, matching Paseo's relay (packages/relay/src/cloudflare-adapter.ts).
const (
	RelayVersionLegacy = "1"
	RelayVersionV2     = "2"

	relayPendingFrameLimit = 200
)

// Nudge timing: a client that has no daemon data socket after relayNudgeDelay gets a control "sync"; after relayResetDelay more the control socket is reset so the daemon reconnects.
const (
	relayNudgeDelay = 10 * time.Second
	relayResetDelay = 5 * time.Second
)

// RelayControlMessage is a JSON text frame on the daemon's v2 control socket.
type RelayControlMessage struct {
	Type          string   `json:"type"` // "sync" | "connected" | "disconnected" | "ping" | "pong"
	ConnectionID  string   `json:"connectionId,omitempty"`
	ConnectionIDs []string `json:"connectionIds,omitempty"`
	TS            int64    `json:"ts,omitempty"`
}

type relayFrame struct {
	typ  websocket.MessageType
	data []byte
}

// relayRoute is one v2 client connection: many client sockets and at most one daemon data socket.
type relayRoute struct {
	mu      sync.Mutex
	data    *websocket.Conn
	clients map[*websocket.Conn]struct{}
	pending []relayFrame
}

// relayRoom holds every socket of one serverId.
type relayRoom struct {
	// v1
	daemon  *websocket.Conn
	clients map[*websocket.Conn]struct{}
	// v2
	control *websocket.Conn
	routes  map[string]*relayRoute
}

// RendezvousServer is a standalone blind relay matching Paseo's relay contract. v1 (no `v` query): daemons register at `/ws?role=server&serverId=<id>` and every client frame fans out to that one socket. v2 (`v=2`): the daemon keeps one control socket (`role=server` without connectionId) and opens one data socket per client connection (`role=server&connectionId=<id>`), so every client gets an isolated session. Frames are forwarded opaquely; the relay never sees Noise plaintext.
type RendezvousServer struct {
	mu         sync.Mutex
	rooms      map[string]*relayRoom
	mux        *http.ServeMux
	nudgeDelay time.Duration
	resetDelay time.Duration
}

func NewRendezvousServer() *RendezvousServer {
	s := &RendezvousServer{
		rooms:      make(map[string]*relayRoom),
		mux:        http.NewServeMux(),
		nudgeDelay: relayNudgeDelay,
		resetDelay: relayResetDelay,
	}
	s.mux.HandleFunc("/health", s.handleHealth)
	s.mux.HandleFunc("/ws", s.handleWS)
	s.mux.HandleFunc("/relay/ws", s.handleWS)
	return s
}

func (s *RendezvousServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *RendezvousServer) roomLocked(serverID string) *relayRoom {
	room := s.rooms[serverID]
	if room == nil {
		room = &relayRoom{clients: make(map[*websocket.Conn]struct{}), routes: make(map[string]*relayRoute)}
		s.rooms[serverID] = room
	}
	return room
}

func (s *RendezvousServer) gcRoomLocked(serverID string) {
	room := s.rooms[serverID]
	if room != nil && room.daemon == nil && room.control == nil && len(room.clients) == 0 && len(room.routes) == 0 {
		delete(s.rooms, serverID)
	}
}

func (s *RendezvousServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	dCount, cCount := 0, 0
	for _, room := range s.rooms {
		if room.daemon != nil || room.control != nil {
			dCount++
		}
		cCount += len(room.clients)
		for _, rt := range room.routes {
			rt.mu.Lock()
			cCount += len(rt.clients)
			rt.mu.Unlock()
		}
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":  "ok",
		"daemons": dCount,
		"clients": cCount,
	})
}

func (s *RendezvousServer) handleWS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	role := strings.ToLower(strings.TrimSpace(q.Get("role")))
	if role == "daemon" {
		role = "server"
	}
	serverID := strings.TrimSpace(q.Get("serverId"))
	if serverID == "" {
		serverID = strings.TrimSpace(q.Get("room"))
	}
	if serverID == "" || (role != "server" && role != "client") {
		http.Error(w, "query params role=(server|client) and serverId are required", http.StatusBadRequest)
		return
	}
	version := strings.TrimSpace(q.Get("v"))
	if version == "" {
		version = RelayVersionLegacy
	}
	if version != RelayVersionLegacy && version != RelayVersionV2 {
		http.Error(w, "invalid v parameter (expected 1 or 2)", http.StatusBadRequest)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "relay closed")

	ctx := r.Context()
	if version == RelayVersionLegacy {
		s.serveV1(ctx, conn, role, serverID)
		return
	}
	connectionID := strings.TrimSpace(q.Get("connectionId"))
	switch {
	case role == "client":
		if connectionID == "" {
			connectionID = newRelayConnectionID()
		}
		s.serveV2Client(ctx, conn, serverID, connectionID)
	case connectionID == "":
		s.serveV2Control(ctx, conn, serverID)
	default:
		s.serveV2Data(ctx, conn, serverID, connectionID)
	}
}

func newRelayConnectionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "conn_" + hex.EncodeToString(b[:])
}

func writeWithTimeout(ctx context.Context, conn *websocket.Conn, typ websocket.MessageType, data []byte) error {
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, typ, data)
}

// --- v1: one daemon socket per serverId, fan-out to every client ---

func (s *RendezvousServer) serveV1(ctx context.Context, conn *websocket.Conn, role, serverID string) {
	if role == "server" {
		s.mu.Lock()
		room := s.roomLocked(serverID)
		if prev := room.daemon; prev != nil {
			go prev.Close(websocket.StatusPolicyViolation, "replaced by new connection")
		}
		room.daemon = conn
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			if room.daemon == conn {
				room.daemon = nil
			}
			s.gcRoomLocked(serverID)
			s.mu.Unlock()
		}()
		for {
			mt, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			s.mu.Lock()
			peers := make([]*websocket.Conn, 0, len(room.clients))
			for c := range room.clients {
				peers = append(peers, c)
			}
			s.mu.Unlock()
			for _, peer := range peers {
				_ = writeWithTimeout(ctx, peer, mt, data)
			}
		}
	}

	s.mu.Lock()
	room := s.roomLocked(serverID)
	room.clients[conn] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(room.clients, conn)
		s.gcRoomLocked(serverID)
		s.mu.Unlock()
	}()
	for {
		mt, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		// Wait briefly for the daemon if it is still connecting.
		var daemonConn *websocket.Conn
		for i := 0; i < 20; i++ {
			s.mu.Lock()
			daemonConn = room.daemon
			s.mu.Unlock()
			if daemonConn != nil {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		if daemonConn == nil {
			_ = conn.Close(websocket.StatusTryAgainLater, "target daemon offline")
			return
		}
		if err := writeWithTimeout(ctx, daemonConn, mt, data); err != nil {
			return
		}
	}
}

// --- v2: control socket + per-connection data sockets ---

func (s *RendezvousServer) connectedIDsLocked(room *relayRoom) []string {
	out := make([]string, 0, len(room.routes))
	for id, rt := range room.routes {
		rt.mu.Lock()
		n := len(rt.clients)
		rt.mu.Unlock()
		if n > 0 {
			out = append(out, id)
		}
	}
	return out
}

func (s *RendezvousServer) notifyControl(ctx context.Context, serverID string, msg RelayControlMessage) {
	s.mu.Lock()
	room := s.rooms[serverID]
	var control *websocket.Conn
	if room != nil {
		control = room.control
	}
	s.mu.Unlock()
	if control == nil {
		return
	}
	b, _ := json.Marshal(msg)
	if err := writeWithTimeout(context.WithoutCancel(ctx), control, websocket.MessageText, b); err != nil {
		go control.Close(websocket.StatusInternalError, "control send failed")
	}
}

func (s *RendezvousServer) serveV2Control(ctx context.Context, conn *websocket.Conn, serverID string) {
	s.mu.Lock()
	room := s.roomLocked(serverID)
	if prev := room.control; prev != nil {
		go prev.Close(websocket.StatusPolicyViolation, "replaced by new connection")
	}
	room.control = conn
	ids := s.connectedIDsLocked(room)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if room.control == conn {
			room.control = nil
		}
		s.gcRoomLocked(serverID)
		s.mu.Unlock()
	}()

	syncMsg, _ := json.Marshal(RelayControlMessage{Type: "sync", ConnectionIDs: ids})
	if err := writeWithTimeout(ctx, conn, websocket.MessageText, syncMsg); err != nil {
		return
	}
	for {
		mt, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if mt != websocket.MessageText {
			continue
		}
		var msg RelayControlMessage
		if json.Unmarshal(data, &msg) == nil && msg.Type == "ping" {
			pong, _ := json.Marshal(RelayControlMessage{Type: "pong", TS: time.Now().UnixMilli()})
			_ = writeWithTimeout(ctx, conn, websocket.MessageText, pong)
		}
	}
}

func (s *RendezvousServer) serveV2Data(ctx context.Context, conn *websocket.Conn, serverID, connectionID string) {
	s.mu.Lock()
	room := s.roomLocked(serverID)
	rt := room.routes[connectionID]
	if rt == nil {
		rt = &relayRoute{clients: make(map[*websocket.Conn]struct{})}
		room.routes[connectionID] = rt
	}
	s.mu.Unlock()

	rt.mu.Lock()
	if prev := rt.data; prev != nil {
		go prev.Close(websocket.StatusPolicyViolation, "replaced by new connection")
	}
	rt.data = conn
	pending := rt.pending
	rt.pending = nil
	for i, f := range pending {
		if err := writeWithTimeout(ctx, conn, f.typ, f.data); err != nil {
			rt.pending = append(rt.pending, pending[i:]...)
			break
		}
	}
	rt.mu.Unlock()

	defer func() {
		rt.mu.Lock()
		owned := rt.data == conn
		if owned {
			rt.data = nil
		}
		clients := make([]*websocket.Conn, 0, len(rt.clients))
		for c := range rt.clients {
			clients = append(clients, c)
		}
		rt.mu.Unlock()
		if owned {
			// Force clients to reconnect and redo the handshake when the daemon side drops.
			for _, c := range clients {
				go c.Close(websocket.StatusServiceRestart, "server disconnected")
			}
		}
		s.mu.Lock()
		rt.mu.Lock()
		empty := rt.data == nil && len(rt.clients) == 0
		rt.mu.Unlock()
		if empty && room.routes[connectionID] == rt {
			delete(room.routes, connectionID)
		}
		s.gcRoomLocked(serverID)
		s.mu.Unlock()
	}()

	for {
		mt, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		rt.mu.Lock()
		clients := make([]*websocket.Conn, 0, len(rt.clients))
		for c := range rt.clients {
			clients = append(clients, c)
		}
		rt.mu.Unlock()
		for _, c := range clients {
			_ = writeWithTimeout(ctx, c, mt, data)
		}
	}
}

func (s *RendezvousServer) serveV2Client(ctx context.Context, conn *websocket.Conn, serverID, connectionID string) {
	s.mu.Lock()
	room := s.roomLocked(serverID)
	rt := room.routes[connectionID]
	if rt == nil {
		rt = &relayRoute{clients: make(map[*websocket.Conn]struct{})}
		room.routes[connectionID] = rt
	}
	s.mu.Unlock()
	rt.mu.Lock()
	rt.clients[conn] = struct{}{}
	rt.mu.Unlock()

	s.notifyControl(ctx, serverID, RelayControlMessage{Type: "connected", ConnectionID: connectionID})
	nudgeDone := make(chan struct{})
	go s.nudgeOrResetControl(serverID, rt, nudgeDone)

	defer func() {
		close(nudgeDone)
		rt.mu.Lock()
		delete(rt.clients, conn)
		last := len(rt.clients) == 0
		data := rt.data
		if last {
			rt.pending = nil
		}
		rt.mu.Unlock()
		if last {
			s.notifyControl(ctx, serverID, RelayControlMessage{Type: "disconnected", ConnectionID: connectionID})
			if data != nil {
				// Close handshakes wait for the peer; never block this handler on them.
				go data.Close(websocket.StatusGoingAway, "client disconnected")
			}
			s.mu.Lock()
			rt.mu.Lock()
			empty := len(rt.clients) == 0
			rt.mu.Unlock()
			if empty && room.routes[connectionID] == rt {
				delete(room.routes, connectionID)
			}
			s.gcRoomLocked(serverID)
			s.mu.Unlock()
		}
	}()

	for {
		mt, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		rt.mu.Lock()
		if rt.data == nil {
			rt.pending = append(rt.pending, relayFrame{typ: mt, data: data})
			if len(rt.pending) > relayPendingFrameLimit {
				rt.pending = rt.pending[len(rt.pending)-relayPendingFrameLimit:]
			}
			rt.mu.Unlock()
			continue
		}
		err = writeWithTimeout(ctx, rt.data, mt, data)
		rt.mu.Unlock()
		if err != nil {
			continue
		}
	}
}

func (s *RendezvousServer) nudgeOrResetControl(serverID string, rt *relayRoute, done <-chan struct{}) {
	waiting := func() bool {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return rt.data == nil && len(rt.clients) > 0
	}
	select {
	case <-done:
		return
	case <-time.After(s.nudgeDelay):
	}
	if !waiting() {
		return
	}
	s.mu.Lock()
	room := s.rooms[serverID]
	var ids []string
	if room != nil {
		ids = s.connectedIDsLocked(room)
	}
	s.mu.Unlock()
	s.notifyControl(context.Background(), serverID, RelayControlMessage{Type: "sync", ConnectionIDs: ids})
	select {
	case <-done:
		return
	case <-time.After(s.resetDelay):
	}
	if !waiting() {
		return
	}
	s.mu.Lock()
	var control *websocket.Conn
	if room := s.rooms[serverID]; room != nil {
		control = room.control
	}
	s.mu.Unlock()
	if control != nil {
		_ = control.Close(websocket.StatusInternalError, "control unresponsive")
	}
}
