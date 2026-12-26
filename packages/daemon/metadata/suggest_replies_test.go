//go:build !js

package metadata

import (
	"slices"
	"strings"
	"testing"
)

func TestCleanSuggestedReplies(t *testing.T) {
	got := cleanSuggestedReplies([]string{"1. Run the\n tests.", "“run the tests”", "- 改成用环境变量配置。", "", strings.Repeat("a", maxSuggestedReplyChars+1), "Wait...", "Commit it"})
	if want := []string{"Run the tests", "改成用环境变量配置", "Wait..."}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := cleanSuggestedReplies([]string{"3 retries are enough"}); got[0] != "3 retries are enough" {
		t.Errorf("a number at the beginning became %q", got[0])
	}
}
