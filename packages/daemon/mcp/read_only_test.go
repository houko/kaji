//go:build !js

package mcp

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReadOnlySideChatMayOnlyRead keeps a side chat from doing through Kaji's own tools what it may not do itself.
func TestReadOnlySideChatMayOnlyRead(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	side, err := am.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, side.ID)
	call(t, cs, "get_session_activity", map[string]any{"sessionId": lead.ID}, nil)
	if msg := callErr(t, cs, "create_session", map[string]any{"title": "Helper"}); !strings.Contains(msg, "only reads") {
		t.Fatalf("a side chat that only reads started a session: %s", msg)
	}
	allowed := false
	if _, err := am.Update(protocol.UpdateSessionRequest{SessionID: side.ID, ReadOnly: &allowed}); err != nil {
		t.Fatal(err)
	}
	var created sessionSummary
	call(t, cs, "create_session", map[string]any{"title": "Helper", "notifyOnFinish": false}, &created)
	if created.ParentSessionID != side.ID {
		t.Fatalf("the open connection does not follow the switch: %+v", created)
	}
}
