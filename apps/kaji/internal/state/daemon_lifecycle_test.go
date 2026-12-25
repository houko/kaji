package state

import "testing"

func TestSessionDeepLinks(t *testing.T) {
	link := BuildSessionDeepLink("kaji-1234", "session/with space")
	got := ParseSessionDeepLink(link)
	if got == nil || got.ServerID != "kaji-1234" || got.SessionID != "session/with space" {
		t.Fatalf("round trip of %q = %+v", link, got)
	}
	if got := ParseSessionDeepLink("paseo://h/srv/session/se-1"); got == nil || got.ServerID != "srv" || got.SessionID != "se-1" {
		t.Fatalf("paseo link = %+v", got)
	}
	for _, bad := range []string{
		"kaji://pair?offer=x",
		"kaji://h/srv/session",
		"kaji://h/srv/workspace/ws-1",
		"kaji://h/srv/session/se-1?x=1",
		"kaji://h/srv/session/se-1#frag",
		"kaji://user@h/srv/session/se-1",
		"https://h/srv/session/se-1",
		"kaji://x/srv/session/se-1",
		"kaji://h/%20/session/se-1",
	} {
		if got := ParseSessionDeepLink(bad); got != nil {
			t.Errorf("%q parsed as %+v", bad, got)
		}
	}
}
