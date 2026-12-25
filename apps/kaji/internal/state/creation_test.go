package state

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// slowCreationDaemon creates each keyed workspace once, takes time for it, and answers every request for the key when it is done.
type slowCreationDaemon struct {
	takes time.Duration

	mu      sync.Mutex
	doneAt  map[string]time.Time
	created int
}

func (d *slowCreationDaemon) wait(key string) {
	d.mu.Lock()
	at, running := d.doneAt[key]
	if !running {
		at = time.Now().Add(d.takes)
		d.doneAt[key] = at
		d.created++
	}
	d.mu.Unlock()
	time.Sleep(time.Until(at))
}

// slowCreationConn is one connection to it.
type slowCreationConn struct {
	daemon   *slowCreationDaemon
	toClient chan []byte
	done     chan struct{}
	once     sync.Once
}

func (c *slowCreationConn) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case b := <-c.toClient:
		return websocket.MessageText, b, nil
	case <-c.done:
		return 0, nil, errors.New("closed")
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (c *slowCreationConn) Close(websocket.StatusCode, string) error {
	c.once.Do(func() { close(c.done) })
	return nil
}

func (c *slowCreationConn) send(kind protocol.EnvelopeType, payload any) {
	raw, _ := json.Marshal(payload)
	b, _ := json.Marshal(protocol.Envelope{Type: kind, Payload: raw})
	select {
	case c.toClient <- b:
	case <-c.done:
	}
}

func (c *slowCreationConn) Write(_ context.Context, _ websocket.MessageType, data []byte) error {
	var env protocol.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return err
	}
	if env.Type == protocol.EnvelopeHello {
		c.send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake"})
		return nil
	}
	// The daemon answers pings while it creates, which is how the client knows that it is still there.
	if env.Type == protocol.EnvelopePing {
		pong, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
		select {
		case c.toClient <- pong:
		case <-c.done:
		}
		return nil
	}
	var sm protocol.SessionMessage
	if env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil || sm.Type != protocol.MsgCreateWorkspaceReq {
		return nil
	}
	var req protocol.CreateWorkspaceRequest
	if err := json.Unmarshal(sm.Data, &req); err != nil {
		return err
	}
	go func() {
		c.daemon.wait(req.IdempotencyKey)
		raw, _ := json.Marshal(protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-" + req.IdempotencyKey}})
		c.send(protocol.EnvelopeSession, protocol.SessionMessage{Type: protocol.MsgCreateWorkspaceResp, RequestID: sm.RequestID, Data: raw})
	}()
	return nil
}

func (d *slowCreationDaemon) connect(t *testing.T) (*client.Client, *slowCreationConn) {
	t.Helper()
	conn := &slowCreationConn{daemon: d, toClient: make(chan []byte, 16), done: make(chan struct{})}
	cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return conn, nil }}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	return cl, conn
}

// A large repository takes git minutes to check out, and the connection may drop meanwhile: the app keeps waiting and gets the one workspace.
func TestWorkspaceCreationIsWaitedForAcrossReconnects(t *testing.T) {
	for _, tc := range []struct {
		name  string
		takes time.Duration
		drop  bool
	}{
		{"three minutes", 3 * time.Minute, false},
		{"as long as git may take", 31 * time.Minute, false},
		{"the connection drops", 10 * time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &slowCreationDaemon{takes: tc.takes, doneAt: map[string]time.Time{}}
				cl, conn := d.connect(t)
				s := &AppState{client: cl, clientHostID: "host"}
				var next *client.Client
				if tc.drop {
					go func() {
						time.Sleep(5 * time.Minute)
						_ = conn.Close(websocket.StatusGoingAway, "")
						time.Sleep(time.Minute)
						next, _ = d.connect(t)
						s.mu.Lock()
						s.client = next
						s.mu.Unlock()
					}()
				}
				resp, err := s.requestWorkspace(protocol.CreateWorkspaceRequest{IdempotencyKey: "key"})
				if err != nil {
					t.Fatal(err)
				}
				if resp.Workspace.ID != "ws-key" || d.created != 1 {
					t.Fatalf("workspace %q, %d created", resp.Workspace.ID, d.created)
				}
				_ = cl.Close()
				if next != nil {
					_ = next.Close()
				}
				synctest.Wait()
			})
		})
	}
}

func TestWorkspaceCreationGivesUpWhenTheHostStaysAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &slowCreationDaemon{takes: 10 * time.Minute, doneAt: map[string]time.Time{}}
		cl, conn := d.connect(t)
		s := &AppState{client: cl, clientHostID: "host"}
		time.AfterFunc(time.Minute, func() { _ = conn.Close(websocket.StatusGoingAway, "") })
		start := time.Now()
		_, err := s.requestWorkspace(protocol.CreateWorkspaceRequest{IdempotencyKey: "key"})
		if !errors.Is(err, client.ErrConnectionLost) {
			t.Fatalf("error = %v", err)
		}
		if took := time.Since(start); took > 4*time.Minute {
			t.Fatalf("it waited %s for a host that was gone", took)
		}
		_ = cl.Close()
		// The daemon's reply comes to nobody.
		time.Sleep(d.takes)
	})
}

// A workspace that takes long to create must not hand its terminal to another one the user opens meanwhile.
func TestTerminalLaunchWaitsForItsOwnWorkspace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &AppState{pendingTermLaunch: &pendingTerminalLaunch{profileID: "zsh", key: "slow"}}
		time.Sleep(10 * time.Minute)
		if s.readyTerminalLaunch("other") {
			t.Fatal("another creation took the launch")
		}
		s.dropPendingTerminalLaunch("other")
		if _, ok := s.TakeTerminalLaunchProfile(); ok {
			t.Fatal("the launch started before its workspace was there")
		}
		if !s.readyTerminalLaunch("slow") {
			t.Fatal("the launch expired while its workspace was being created")
		}
		if id, ok := s.TakeTerminalLaunchProfile(); !ok || id != "zsh" {
			t.Fatalf("profile = %q, %v", id, ok)
		}
		if _, ok := s.TakeTerminalLaunchProfile(); ok {
			t.Fatal("the launch started twice")
		}
	})
}
