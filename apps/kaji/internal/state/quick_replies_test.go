package state

import "testing"

func TestQuickRepliesAreUsefulAndIndependent(t *testing.T) {
	first := QuickReplies()
	if len(first) != 6 {
		t.Fatalf("got %d quick replies, want 6", len(first))
	}
	for i, reply := range first {
		if reply == "" {
			t.Fatalf("reply %d is empty", i)
		}
	}
	first[0] = "changed"
	if QuickReplies()[0] != "Continue" {
		t.Fatal("quick replies share mutable storage")
	}
}
