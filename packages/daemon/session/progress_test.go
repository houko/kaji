//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProgressAfterAMessage(t *testing.T) {
	blocked := func() *liveSession {
		p, err := (*protocol.SessionProgress)(nil).Apply(protocol.SessionProgressReport{Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedInput, Text: "x"}}}, wallNow())
		if err != nil {
			t.Fatal(err)
		}
		return &liveSession{snap: protocol.SessionSnapshot{Progress: p}}
	}
	from := func(kind string) *protocol.SessionMessageSource { return &protocol.SessionMessageSource{Kind: kind} }
	for _, c := range []struct {
		name     string
		src      *protocol.SessionMessageSource
		text     string
		answered bool
	}{
		{"the user", nil, "here it is", true},
		{"another session", from(protocol.SessionMessageKindMessage), "here it is", true},
		{"the parent's answer", from(protocol.SessionMessageKindReply), "here it is", true},
		{"a pull request digest", nil, "Kaji change request update for https://github.com/acme/app/pull/1", false},
		{"a child that finished", from(protocol.SessionMessageKindNotification), "done", false},
		{"the next goal turn", from(protocol.SessionMessageKindGoal), "go on", false},
	} {
		la := blocked()
		la.resumeProgressLocked(c.src, c.text)
		if answered := la.snap.Progress.NeedsSince() == nil; answered != c.answered {
			t.Errorf("%s: answered = %v, want %v", c.name, answered, c.answered)
		}
	}
}
