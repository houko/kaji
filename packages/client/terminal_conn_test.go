//go:build !js

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A terminal whose reader stands still while the daemon sends more than may wait shows the daemon's screen afterwards, and the connection stays.
func TestTerminalSlowToReadGetsItsScreenAgain(t *testing.T) {
	const slot = 3
	flooded := make(chan struct{})
	attached := 0
	cl, lost := connectShort(t, EventHandlers{OnEvent: func(protocol.SessionMessage) { close(flooded) }}, plain, func(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) {
		pong(ctx, conn, env)
		var sm protocol.SessionMessage
		if env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil || sm.Type != protocol.MsgTerminalAttachReq {
			return
		}
		output := func(s string) {
			_ = conn.Write(ctx, websocket.MessageBinary, protocol.EncodeTerminalFrame(protocol.TerminalOpOutput, slot, []byte(s)))
		}
		session := func(sm protocol.SessionMessage) {
			msg, _ := json.Marshal(sm)
			b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: msg})
			_ = conn.Write(ctx, websocket.MessageText, b)
		}
		attached++
		// Output of the attachment before.
		output("stale")
		info, _ := json.Marshal(protocol.TerminalInfo{ID: "term-1", Slot: slot})
		session(protocol.SessionMessage{Type: protocol.MsgTerminalAttachResp, RequestID: sm.RequestID, Data: info})
		output(fmt.Sprintf("screen %d.", attached))
		if attached == 1 {
			for range 2 * terminalReadBacklog / (64 << 10) {
				output(strings.Repeat("x", 64<<10))
			}
			session(protocol.SessionMessage{Type: "test.flooded"})
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := cl.OpenTerminalConn(ctx, "term-1")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case <-flooded:
	case err := <-lost:
		t.Fatalf("disconnected: %v", err)
	case <-ctx.Done():
		t.Fatal("the output did not arrive")
	}
	time.AfterFunc(20*time.Second, func() { _ = conn.Close() })
	var got strings.Builder
	buf := make([]byte, 64<<10)
	for !strings.HasSuffix(got.String(), "screen 2.") {
		n, err := conn.Read(buf)
		got.Write(buf[:n])
		if err != nil {
			t.Fatalf("read %d bytes and then %v, without the screen as it is now", got.Len(), err)
		}
	}
	if out := got.String(); !strings.HasPrefix(out, "screen 1.") || !strings.HasSuffix(out, terminalReset+"screen 2.") {
		t.Fatalf("the output starts with %.20q and ends with %q", out, out[len(out)-20:])
	}
	select {
	case err := <-lost:
		t.Fatalf("disconnected: %v", err)
	default:
	}
}
