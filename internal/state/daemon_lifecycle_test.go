package state

import "testing"

func TestAgentDeepLinks(t *testing.T) {
	link := BuildAgentDeepLink("kaji-1234", "agent/with space")
	got := ParseAgentDeepLink(link)
	if got == nil || got.ServerID != "kaji-1234" || got.AgentID != "agent/with space" {
		t.Fatalf("round trip of %q = %+v", link, got)
	}
	if got := ParseAgentDeepLink("paseo://h/srv/agent/ag-1"); got == nil || got.ServerID != "srv" || got.AgentID != "ag-1" {
		t.Fatalf("paseo link = %+v", got)
	}
	for _, bad := range []string{
		"kaji://pair?offer=x",
		"kaji://h/srv/agent",
		"kaji://h/srv/workspace/ws-1",
		"kaji://h/srv/agent/ag-1?x=1",
		"kaji://h/srv/agent/ag-1#frag",
		"kaji://user@h/srv/agent/ag-1",
		"https://h/srv/agent/ag-1",
		"kaji://x/srv/agent/ag-1",
		"kaji://h/%20/agent/ag-1",
	} {
		if got := ParseAgentDeepLink(bad); got != nil {
			t.Errorf("%q parsed as %+v", bad, got)
		}
	}
}
