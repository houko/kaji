package protocol

import (
	"slices"
	"strings"
	"testing"
)

func TestQuickReplies(t *testing.T) {
	if got := CleanQuickReplies([]string{" Go on ", "", "Run\nthe  tests", "Go on", "\t"}); !slices.Equal(got, []string{"Go on", "Run the tests"}) {
		t.Errorf("got %q", got)
	}
	if err := ValidateQuickReplies([]string{strings.Repeat("続", MaxQuickReplyRunes)}); err != nil {
		t.Error(err)
	}
	if ValidateQuickReplies([]string{strings.Repeat("a", MaxQuickReplyRunes+1)}) == nil {
		t.Error("a reply that is too long was accepted")
	}
	if ValidateQuickReplies(make([]string, MaxQuickReplies+1)) == nil {
		t.Error("too many replies were accepted")
	}
}
