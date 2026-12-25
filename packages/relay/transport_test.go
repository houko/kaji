//go:build !js

package relay

import (
	"bytes"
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

// A large frame reports its pieces while it arrives, over either transport.
func TestReadReportsAFrameWhileItArrives(t *testing.T) {
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte("kaji"), 50*1024)
	for name, c := range map[string]struct {
		server, client func(context.Context, *websocket.Conn) (Transport, error)
	}{
		"plain": {
			func(_ context.Context, conn *websocket.Conn) (Transport, error) { return RawTransport{conn}, nil },
			func(_ context.Context, conn *websocket.Conn) (Transport, error) { return RawTransport{conn}, nil },
		},
		"encrypted": {
			func(ctx context.Context, conn *websocket.Conn) (Transport, error) {
				return HandshakeServer(ctx, conn, kp)
			},
			func(ctx context.Context, conn *websocket.Conn) (Transport, error) {
				return HandshakeClient(ctx, conn, kp.PublicKey)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				if transport, err := c.server(ctx, conn); err == nil {
					_ = transport.Write(ctx, websocket.MessageBinary, want)
				}
				<-r.Context().Done()
			}))
			defer srv.Close()
			conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			conn.SetReadLimit(-1)
			transport, err := c.client(ctx, conn)
			if err != nil {
				t.Fatal(err)
			}
			pieces := 0
			_, got, err := transport.Read(WithReadProgress(ctx, func() { pieces++ }))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("read %d bytes, want %d", len(got), len(want))
			}
			if least := len(want) / (16 * 1024); pieces < least {
				t.Fatalf("a frame of %d bytes reported %d pieces, want at least %d", len(want), pieces, least)
			}
		})
	}
}
