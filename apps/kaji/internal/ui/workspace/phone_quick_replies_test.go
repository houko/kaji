package workspace

import "testing"

func TestPhoneQuickReplyPhrasesAreUnique(t *testing.T) {
	phrases := phoneQuickReplyPhrases()
	if len(phrases) != 6 {
		t.Fatalf("got %d phrases, want 6", len(phrases))
	}
	seen := make(map[string]bool, len(phrases))
	for _, phrase := range phrases {
		if phrase == "" || seen[phrase] {
			t.Fatalf("invalid or duplicate phrase %q", phrase)
		}
		seen[phrase] = true
	}
}
