package phone

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSpaceWork(t *testing.T) {
	for _, c := range []struct {
		name    string
		space   protocol.Workspace
		session string
		want    string
	}{
		{"named after its branch", protocol.Workspace{Title: "main", Branch: "main", TitleSource: protocol.TitleSourceAuto}, "Fix the login", "Fix the login"},
		{"named after its folder", protocol.Workspace{Title: "notes", Cwd: "/src/notes"}, "Fix the login", "Fix the login"},
		{"named by the user", protocol.Workspace{Title: "main", Branch: "main", TitleSource: protocol.TitleSourceUser}, "Fix the login", "main"},
		{"named by a model", protocol.Workspace{Title: "Login", Branch: "main", TitleSource: protocol.TitleSourceAuto}, "Fix the login", "Login"},
		{"nothing asked yet", protocol.Workspace{Title: "main", Branch: "main"}, protocol.DefaultSessionTitle, "main"},
		{"no session", protocol.Workspace{Title: "main", Branch: "main"}, "", "main"},
		{"no title", protocol.Workspace{Branch: "main"}, "Fix the login", "Fix the login"},
	} {
		if got := SpaceWork(c.space, protocol.SessionSnapshot{Title: c.session}); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
