//go:build !js

package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestNoiseNKOverWebSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	daemonReady := make(chan *SecureTransport, 1)
	daemonErr := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			daemonErr <- err
			return
		}
		st, err := HandshakeServer(ctx, conn, kp)
		if err != nil {
			daemonErr <- err
			return
		}
		daemonReady <- st
		<-ctx.Done()
	}))
	defer srv.Close()
	defer cancel()

	cConn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer cConn.CloseNow()

	cTransport, err := HandshakeClient(ctx, cConn, kp.PublicKey)
	if err != nil {
		t.Fatalf("client Noise NK handshake failed: %v", err)
	}

	var dTransport *SecureTransport
	select {
	case dTransport = <-daemonReady:
	case herr := <-daemonErr:
		t.Fatalf("daemon Noise NK handshake failed: %v", herr)
	case <-ctx.Done():
		t.Fatal("timed out waiting for daemon handshake")
	}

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
