package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAlwaysScopeIsTheNarrowestOffered(t *testing.T) {
	ruled := protocol.SessionPermissionRequest{ToolName: "Bash", AlwaysRules: []protocol.PermissionRule{{Command: "go test"}}}
	for _, c := range []struct {
		dec  protocol.PermissionDecision
		req  protocol.SessionPermissionRequest
		want string
	}{
		{protocol.PermissionAllowAlways, ruled, protocol.PermissionScopeCommand},
		{protocol.PermissionAllowAlways, protocol.SessionPermissionRequest{ToolName: "Edit"}, ""},
		{protocol.PermissionAllowOnce, ruled, ""},
		{protocol.PermissionDeny, ruled, ""},
	} {
		if got := alwaysScope(c.dec, c.req); got != c.want {
			t.Errorf("%s with %d rules has scope %q, want %q", c.dec, len(c.req.AlwaysRules), got, c.want)
		}
	}
}
