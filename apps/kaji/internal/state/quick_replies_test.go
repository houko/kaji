package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestQuickRepliesAreUsefulAndIndependent(t *testing.T) {
	for lang, want := range map[string]string{"en": "Continue", "ja": "続けて", "zh-Hans": "继续"} {
		m := locales.In(lang)
		first := BuiltinQuickReplies(m)
		if len(first) != 6 {
			t.Fatalf("%s: got %d quick replies, want 6", lang, len(first))
		}
		seen := map[string]bool{}
		for i, reply := range first {
			if reply == "" || seen[reply] {
				t.Fatalf("%s: reply %d is empty or a duplicate: %q", lang, i, reply)
			}
			seen[reply] = true
		}
		first[0] = "changed"
		if got := BuiltinQuickReplies(m)[0]; got != want {
			t.Fatalf("%s: the first quick reply is %q, want %q", lang, got, want)
		}
	}
}

func TestQuickRepliesOfTheHost(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s, en := &AppState{Scope: cx, DaemonConfig: core.NewSignalFunc(cx, protocol.DaemonConfig{}, nil)}, locales.In("en")
	if got := s.QuickReplies(en); !slices.Equal(got, BuiltinQuickReplies(en)) {
		t.Errorf("a host without a list offers %q", got)
	}
	s.DaemonConfig.Set(protocol.DaemonConfig{QuickReplies: []string{" Run the tests", "", "Run the tests"}})
	if got := s.QuickReplies(en); !slices.Equal(got, []string{"Run the tests"}) {
		t.Errorf("the host's list is offered as %q", got)
	}
	if got := QuickReplyLines("a\r\n\n b \na"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("got %q", got)
	}
}
