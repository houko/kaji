//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// idleTransport is a connection on which nothing arrives until it is closed.
type idleTransport struct {
	once   sync.Once
	closed chan struct{}
}

func newIdleTransport() *idleTransport { return &idleTransport{closed: make(chan struct{})} }

func (t *idleTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case <-t.closed:
		return 0, nil, errors.New("closed")
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (t *idleTransport) Write(context.Context, websocket.MessageType, []byte) error { return nil }

func (t *idleTransport) Close(websocket.StatusCode, string) error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

func newIdleClient(id string) *wsClient {
	return &wsClient{id: id, transport: newIdleTransport(), sendCh: make(chan outboundFrame, 1<<16), termDetach: map[string]func(){}, fileUploads: map[uint32]*pendingFileUpload{}}
}

func sessionRequest(t *testing.T, typ string, data any) protocol.SessionMessage {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.SessionMessage{Type: typ, RequestID: "r1", Data: raw}
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal(what)
	}
}

// A request still being served when its client's connection drops must not bring the daemon down.
func TestTerminalAttachOfAClientThatLeft(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	term, err := d.terminals.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := newIdleClient("gone")
	c.close()
	d.handleSessionRPC(t.Context(), c, sessionRequest(t, protocol.MsgTerminalAttachReq, map[string]string{"terminalId": term.ID}))
}

func TestDictationOfAClientThatLeftIsDropped(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.Speech.Enabled = true
		c.Speech.Dictation = &protocol.SpeechFeatureConfig{STT: protocol.SpeechEngineConfig{Provider: "openai", BaseURL: "http://127.0.0.1:1"}}
	}); err != nil {
		t.Fatal(err)
	}
	start := sessionRequest(t, protocol.MsgDictationStartReq, protocol.DictationStartRequest{DictationID: "dict-1"})
	chunk := protocol.DictationChunkMessage{DictationID: "dict-1", Format: protocol.DictationPCMFormat}
	c := newIdleClient("here")
	d.handleSessionRPC(t.Context(), c, start)
	if !d.speech.Dictation().Chunk(chunk) {
		t.Fatal("dictation did not start")
	}
	c.close()
	if d.speech.Dictation().Chunk(chunk) {
		t.Fatal("the stream outlived its connection")
	}
	c = newIdleClient("gone")
	c.close()
	d.handleSessionRPC(t.Context(), c, start)
	if d.speech.Dictation().Chunk(chunk) {
		t.Fatal("a stream was started for a connection that is gone, and nothing ends it")
	}
}

func TestTerminalAttachSendsTheScreenBeforeNewOutput(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	term, err := d.terminals.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir()}, &protocol.TerminalProfile{Shell: "/bin/sh", Args: []string{"-c", "i=0; while :; do i=$((i+1)); echo n$i; done"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.terminals.Kill(term.ID) })
	number := regexp.MustCompile(`n(\d+)\D`)
	for attempt := range 200 {
		c := newIdleClient("viewer-" + strconv.Itoa(attempt))
		d.handleSessionRPC(t.Context(), c, sessionRequest(t, protocol.MsgTerminalAttachReq, map[string]string{"terminalId": term.ID}))
		last, frames := 0, 0
		for frames < 3 {
			var f outboundFrame
			select {
			case f = <-c.sendCh:
			case <-time.After(10 * time.Second):
				t.Fatal("the terminal sent nothing")
			}
			if f.msgType != websocket.MessageBinary {
				continue
			}
			frames++
			top := 0
			for _, m := range number.FindAllSubmatch(f.data, -1) {
				n, _ := strconv.Atoi(string(m[1]))
				top = max(top, n)
			}
			if top != 0 && top < last {
				t.Fatalf("attempt %d: a frame ending at line %d came after one ending at line %d", attempt, top, last)
			}
			last = max(last, top)
		}
		c.close()
	}
}

func TestBrowserHostOfAClientThatLeftIsNotListed(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	c := newIdleClient("gone")
	d.browserTools.UnregisterConnection(c.id)
	c.close()
	d.handleSessionRPC(t.Context(), c, sessionRequest(t, protocol.MsgBrowserHostRegisterReq, protocol.BrowserHostRegistration{HostKind: "Kaji Desktop", InstanceID: "window", SupportedCommands: protocol.BrowserAutomationCommandNames}))
	if hosts := d.browserTools.ListHosts(); len(hosts) != 0 {
		t.Fatalf("a window that is gone is still offered to sessions: %+v", hosts)
	}
}

// When the destination ends a route, whoever waits to write to it must be released, above all the read loop of its owner.
func TestRouteEndedByTheHostReleasesItsWriters(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	remote, owner := newIdleTransport(), newIdleClient("owner")
	rt := &hostRoute{id: "route-1", owner: owner, transport: remote, ctx: ctx, cancel: cancel, out: make(chan protocol.HostRouteFrame)}
	d.conn.routesMu.Lock()
	d.conn.routes[rt.id] = rt
	d.conn.routesMu.Unlock()
	released := make(chan struct{})
	go func() {
		defer close(released)
		d.writeRoute(rt)
	}()
	_ = remote.Close(websocket.StatusNormalClosure, "")
	d.pumpRoute(ctx, rt)
	waitClosed(t, released, "the writer of a route that ended still waits")
}

func TestRouteOfAClientThatLeftIsClosed(t *testing.T) {
	a, b := startTestDaemon(t, t.TempDir()), startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: a.WSURL()}, client.EventHandlers{})
	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "B", URL: b.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "link online", func() bool {
		_, _, err := a.conn.links.Client(host.ID)
		return err == nil
	})
	owner := newIdleClient("gone")
	owner.close()
	a.closeClientRoutes(owner)
	if _, err := a.openRoute(ctx, owner, protocol.HostRouteOpenRequest{HostID: host.ID}); err == nil {
		t.Error("a route was opened for a client that is gone")
	}
	a.conn.routesMu.Lock()
	defer a.conn.routesMu.Unlock()
	if len(a.conn.routes) != 0 {
		t.Errorf("%d routes stay open for a client that is gone", len(a.conn.routes))
	}
}

// A client that reconnects while the daemon closes must be sent away, so that it reaches the next daemon instead of one without sessions or store.
func TestClosingDaemonTurnsClientsAway(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	d.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn := newIdleTransport()
	go d.serveTransport(ctx, conn, connMeta{transport: protocol.SessionTransportLocal})
	waitClosed(t, conn.closed, "a closed daemon serves a new client")
}
