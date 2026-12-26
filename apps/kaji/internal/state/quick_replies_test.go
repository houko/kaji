package state

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func TestQuickRepliesAreUsefulAndIndependent(t *testing.T) {
	for lang, want := range map[string]string{"en": "Continue", "ja": "続けて", "zh-Hans": "继续"} {
		m := locales.In(lang)
		first := QuickReplies(m)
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
		if got := QuickReplies(m)[0]; got != want {
			t.Fatalf("%s: the first quick reply is %q, want %q", lang, got, want)
		}
	}
}
