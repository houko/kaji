package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSearchMatchesSplitsAndFoldsTerms(t *testing.T) {
	if !SearchMatches("  CAFE   REVIEW ", "Café review", "feature branch") {
		t.Fatal("expected folded terms to match across fields")
	}
	if SearchMatches("review missing", "Café review", "feature branch") {
		t.Fatal("unexpected match for a missing term")
	}
}

func TestWorkspaceSearchMatchesIncludesAgentIdentity(t *testing.T) {
	workspace := protocol.Workspace{ID: "ws", Title: "API cleanup", Branch: "feature/api"}
	sessions := []protocol.SessionSnapshot{{WorkspaceID: "ws", Title: "Codex reviewer", Provider: "codex", Model: "gpt-5"}}
	if !WorkspaceSearchMatches("reviewer gpt-5", workspace, "Backend", sessions) {
		t.Fatal("expected agent fields to be searchable")
	}
	if WorkspaceSearchMatches("other", workspace, "Backend", sessions) {
		t.Fatal("unexpected match from unrelated text")
	}
}

func TestSearchMatchesKeepsCJKTermsIntact(t *testing.T) {
	if !SearchMatches("修复 搜索", "修复搜索") {
		t.Fatal("expected CJK text to remain searchable without ASCII tokenization")
	}
}
