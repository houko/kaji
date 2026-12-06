//go:build !js

package relay

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRendezvousServerNoiseNKE2EE(t *testing.T) {
	srv := httptest.NewServer(NewRendezvousServer())
	defer srv.Close()

	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Daemon connects to rendezvous relay as role=server
	dConn, _, err := websocket.Dial(ctx, wsBase+"/ws?role=server&serverId=srv-test-1", nil)
	if err != nil {
		t.Fatalf("dial daemon: %v", err)
	}
	defer dConn.Close(websocket.StatusNormalClosure, "done")

	daemonReady := make(chan *SecureTransport, 1)
	daemonErr := make(chan error, 1)
	go func() {
		st, herr := HandshakeServer(ctx, dConn, kp)
		if herr != nil {
			daemonErr <- herr
			return
		}
		daemonReady <- st
	}()

	// 2. Client connects to rendezvous relay as role=client
	cConn, _, err := websocket.Dial(ctx, wsBase+"/ws?role=client&serverId=srv-test-1", nil)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer cConn.Close(websocket.StatusNormalClosure, "done")

	cTransport, err := HandshakeClient(ctx, cConn, kp.PublicKey)
	if err != nil {
		t.Fatalf("client Noise NK handshake through relay failed: %v", err)
	}

	var dTransport *SecureTransport
	select {
	case dTransport = <-daemonReady:
	case herr := <-daemonErr:
		t.Fatalf("daemon Noise NK handshake failed: %v", herr)
	case <-ctx.Done():
		t.Fatal("timed out waiting for daemon handshake")
	}

	// 3. Exchange end-to-end encrypted messages across the blind relay server!
	const secretMsg = "super-secret-kaji-e2ee-payload"
	if err := cTransport.Write(ctx, websocket.MessageText, []byte(secretMsg)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	mt, got, err := dTransport.Read(ctx)
	if err != nil {
		t.Fatalf("daemon read: %v", err)
	}
	if mt != websocket.MessageText || string(got) != secretMsg {
		t.Fatalf("unexpected decrypted message: mt=%v got=%q", mt, string(got))
	}

	const replyMsg = "daemon-e2ee-ack"
	if err := dTransport.Write(ctx, websocket.MessageText, []byte(replyMsg)); err != nil {
		t.Fatalf("daemon write: %v", err)
	}
	mt, gotReply, err := cTransport.Read(ctx)
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if mt != websocket.MessageText || string(gotReply) != replyMsg {
		t.Fatalf("unexpected decrypted reply: mt=%v got=%q", mt, string(gotReply))
	}
}
