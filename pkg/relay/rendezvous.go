//go:build !js

package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// RendezvousServer is a standalone blind E2EE WebSocket relay server matching Paseo's relay contract.
// Daemons register at `/ws?role=server&serverId=<id>` and remote clients connect at
// `/ws?role=client&serverId=<id>`. All application frames are forwarded opaquely so the relay
// never sees plaintext Noise NK session payloads.
type RendezvousServer struct {
	mu      sync.Mutex
	daemons map[string]*websocket.Conn
	clients map[string]map[*websocket.Conn]struct{}
	mux     *http.ServeMux
}

func NewRendezvousServer() *RendezvousServer {
	s := &RendezvousServer{
		daemons: make(map[string]*websocket.Conn),
		clients: make(map[string]map[*websocket.Conn]struct{}),
		mux:     http.NewServeMux(),
	}
	s.mux.HandleFunc("/health", s.handleHealth)
	s.mux.HandleFunc("/ws", s.handleWS)
	s.mux.HandleFunc("/relay/ws", s.handleWS)
	return s
}

func (s *RendezvousServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *RendezvousServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	dCount := len(s.daemons)
	cCount := 0
	for _, set := range s.clients {
		cCount += len(set)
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
	role := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("role")))
	serverID := strings.TrimSpace(r.URL.Query().Get("serverId"))
	if serverID == "" {
		serverID = strings.TrimSpace(r.URL.Query().Get("room"))
	}
	if serverID == "" || (role != "server" && role != "daemon" && role != "client") {
		http.Error(w, "query params role=(server|client) and serverId are required", http.StatusBadRequest)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "relay closed")

	ctx := r.Context()
	if role == "server" || role == "daemon" {
		s.mu.Lock()
		if prev := s.daemons[serverID]; prev != nil {
			_ = prev.Close(websocket.StatusNormalClosure, "replaced by new daemon")
		}
		s.daemons[serverID] = conn
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			if s.daemons[serverID] == conn {
				delete(s.daemons, serverID)
			}
			s.mu.Unlock()
		}()

		for {
			mt, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			s.mu.Lock()
			peers := make([]*websocket.Conn, 0, len(s.clients[serverID]))
			for c := range s.clients[serverID] {
				peers = append(peers, c)
			}
			s.mu.Unlock()
			for _, peer := range peers {
				wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				_ = peer.Write(wctx, mt, data)
				cancel()
			}
		}
	}

	// Client role
	s.mu.Lock()
	if s.clients[serverID] == nil {
		s.clients[serverID] = make(map[*websocket.Conn]struct{})
	}
	s.clients[serverID][conn] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients[serverID], conn)
		if len(s.clients[serverID]) == 0 {
			delete(s.clients, serverID)
		}
		s.mu.Unlock()
	}()

	for {
		mt, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		// Wait briefly for daemon if it is still connecting
		var daemonConn *websocket.Conn
		for i := 0; i < 20; i++ {
			s.mu.Lock()
			daemonConn = s.daemons[serverID]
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
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = daemonConn.Write(wctx, mt, data)
		cancel()
		if err != nil {
			return
		}
	}
}
