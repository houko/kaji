//go:build !js

package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// An app that is too old for its daemon tries again every few seconds, so a connection that a refusal leaves open adds up to thousands.
func TestRefusedHelloClosesTheConnection(t *testing.T) {
	closed := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		payload, _ := json.Marshal(protocol.HelloRejectedPayload{Status: "hello.rejected", Error: "wrong token"})
		refusal, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: payload})
		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		if err := conn.Write(r.Context(), websocket.MessageText, refusal); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_, _, err = conn.Read(ctx)
		closed <- err
	}))
	defer srv.Close()

	c := New(Options{URL: "ws" + strings.TrimPrefix(srv.URL, "http")}, EventHandlers{})
	if err := c.Connect(t.Context()); err == nil || err.Error() != "wrong token" {
		t.Fatalf("connect: %v", err)
	}
	if err := <-closed; websocket.CloseStatus(err) == -1 {
		t.Fatalf("the client left the connection open: %v", err)
	}
}
