//go:build !js

package relay

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func readControl(t *testing.T, ctx context.Context, c *websocket.Conn) RelayControlMessage {
	t.Helper()
	for {
		mt, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read control: %v", err)
		}
		if mt != websocket.MessageText {
			continue
		}
		var msg RelayControlMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatalf("decode control: %v", err)
		}
		if msg.Type == "pong" {
			continue
		}
		return msg
	}
}

func TestRendezvousV2RoutesEachConnectionIsolated(t *testing.T) {
	srv := httptest.NewServer(NewRendezvousServer())
	defer srv.Close()
	base := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?serverId=srv-v2&v=2"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	control, _, err := websocket.Dial(ctx, base+"&role=server", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer control.CloseNow()
	if msg := readControl(t, ctx, control); msg.Type != "sync" || len(msg.ConnectionIDs) != 0 {
		t.Fatalf("expected empty sync, got %+v", msg)
	}

	// Client A speaks before the daemon opened its data socket: the relay buffers the frame.
	clientA, _, err := websocket.Dial(ctx, base+"&role=client&connectionId=conn_a", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientA.CloseNow()
	if msg := readControl(t, ctx, control); msg.Type != "connected" || msg.ConnectionID != "conn_a" {
		t.Fatalf("expected connected conn_a, got %+v", msg)
	}
	if err := clientA.Write(ctx, websocket.MessageBinary, []byte("hello-from-a")); err != nil {
		t.Fatal(err)
	}

	clientB, _, err := websocket.Dial(ctx, base+"&role=client&connectionId=conn_b", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientB.CloseNow()
	if msg := readControl(t, ctx, control); msg.Type != "connected" || msg.ConnectionID != "conn_b" {
		t.Fatalf("expected connected conn_b, got %+v", msg)
	}

	dataA, _, err := websocket.Dial(ctx, base+"&role=server&connectionId=conn_a", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dataA.CloseNow()
	dataB, _, err := websocket.Dial(ctx, base+"&role=server&connectionId=conn_b", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dataB.CloseNow()

	if _, got, err := dataA.Read(ctx); err != nil || string(got) != "hello-from-a" {
		t.Fatalf("buffered frame not flushed to data socket: %q %v", got, err)
	}
	if err := dataA.Write(ctx, websocket.MessageText, []byte("reply-a")); err != nil {
		t.Fatal(err)
	}
	if err := dataB.Write(ctx, websocket.MessageText, []byte("reply-b")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := clientA.Read(ctx); err != nil || string(got) != "reply-a" {
		t.Fatalf("client A got %q %v", got, err)
	}
	if _, got, err := clientB.Read(ctx); err != nil || string(got) != "reply-b" {
		t.Fatalf("client B got %q %v (routing leaked between connections)", got, err)
	}

	// A reconnecting control socket learns the live connections.
	control2, _, err := websocket.Dial(ctx, base+"&role=server", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer control2.CloseNow()
	msg := readControl(t, ctx, control2)
	if msg.Type != "sync" || len(msg.ConnectionIDs) != 2 {
		t.Fatalf("expected sync with two ids, got %+v", msg)
	}

	_ = clientB.Close(websocket.StatusNormalClosure, "bye")
	if msg := readControl(t, ctx, control2); msg.Type != "disconnected" || msg.ConnectionID != "conn_b" {
		t.Fatalf("expected disconnected conn_b, got %+v", msg)
	}
	if _, _, err := dataB.Read(ctx); err == nil {
		t.Fatal("data socket of a disconnected client should be closed")
	}

	// Dropping the daemon data socket forces the client to reconnect.
	_ = dataA.Close(websocket.StatusNormalClosure, "restart")
	if _, _, err := clientA.Read(ctx); err == nil {
		t.Fatal("client should be closed when its data socket drops")
	}
}

func TestRendezvousV2NudgesControlWhenDataSocketMissing(t *testing.T) {
	rs := NewRendezvousServer()
	rs.nudgeDelay, rs.resetDelay = 50*time.Millisecond, 50*time.Millisecond
	srv := httptest.NewServer(rs)
	defer srv.Close()
	base := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?serverId=srv-nudge&v=2"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	control, _, err := websocket.Dial(ctx, base+"&role=server", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer control.CloseNow()
	_ = readControl(t, ctx, control)

	cl, _, err := websocket.Dial(ctx, base+"&role=client", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.CloseNow()
	connected := readControl(t, ctx, control)
	if connected.Type != "connected" || !strings.HasPrefix(connected.ConnectionID, "conn_") {
		t.Fatalf("expected relay-assigned connection id, got %+v", connected)
	}
	if msg := readControl(t, ctx, control); msg.Type != "sync" || len(msg.ConnectionIDs) != 1 {
		t.Fatalf("expected sync nudge, got %+v", msg)
	}
	// The daemon still has not attached: the relay resets the control socket.
	if _, _, err := control.Read(ctx); err == nil {
		t.Fatal("expected control reset")
	}
}

func TestRendezvousRejectsBadVersion(t *testing.T) {
	srv := httptest.NewServer(NewRendezvousServer())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?serverId=x&role=client&v=9", nil)
	if err == nil || resp == nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid v, got %v", err)
	}
}
