package protocol

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBoardHelpers(t *testing.T) {
	for in, want := range map[string]WorkspaceBoardStatus{"todo": BoardTodo, "In-Progress": BoardInProgress, "review": BoardInReview, "in_review": BoardInReview, "done": BoardDone} {
		if got, err := ParseBoardCardStatus(in); err != nil || got != want {
			t.Errorf("ParseBoardCardStatus(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseBoardCardStatus("archived"); err == nil {
		t.Error("unknown column accepted")
	}

	if _, err := NormalizeBoardCard(BoardCard{Title: "  "}); err == nil {
		t.Error("card without a title accepted")
	}
	if _, err := NormalizeBoardCard(BoardCard{Title: "x", Prompt: strings.Repeat("a", MaxBoardCardPromptRunes+1)}); err == nil {
		t.Error("oversized prompt accepted")
	}
	if c, err := NormalizeBoardCard(BoardCard{Title: " Fix login ", Prompt: " why "}); err != nil || c.Title != "Fix login" || c.Prompt != "why" {
		t.Errorf("normalized card: %+v %v", c, err)
	}
	if BoardCardRunPrompt(BoardCard{Title: "Fix login"}) != "Fix login" {
		t.Error("a card without a prompt runs its title")
	}

	long := strings.Repeat("x", MaxBoardCardLastMessageRunes) + " the end"
	if got := BoardCardLastMessage(long); utf8.RuneCountInString(got) != MaxBoardCardLastMessageRunes || !strings.HasSuffix(got, "the end") || !strings.HasPrefix(got, "…") {
		t.Errorf("last message keeps the end: %d runes", utf8.RuneCountInString(got))
	}

	one, three := 1.0, 3.0
	if BoardOrderBetween(&one, &three) != 2 || BoardOrderBetween(nil, &one) != 0 || BoardOrderBetween(&three, nil) != 4 || BoardOrderBetween(nil, nil) != 1 {
		t.Error("BoardOrderBetween")
	}

	if got := (BoardAutoRun{}).EffectiveConcurrency(); got != DefaultBoardAutoRunConcurrency {
		t.Errorf("default concurrency %d", got)
	}
	if got := (BoardAutoRun{Concurrency: 99}).EffectiveConcurrency(); got != MaxBoardAutoRunConcurrency {
		t.Errorf("clamped concurrency %d", got)
	}

	b := Board{Provider: "claude", Model: "opus", ModeID: "plan", ThinkingOptionID: "high"}
	if cfg := BoardCardSessionConfig(b, BoardCard{Title: "T"}, "codex"); cfg.Provider != "claude" || cfg.Model != "opus" || cfg.Mode != "plan" || cfg.ThinkingOption != "high" || cfg.Title != "T" {
		t.Errorf("board settings: %+v", cfg)
	}
	if cfg := BoardCardSessionConfig(b, BoardCard{Provider: "codex"}, ""); cfg.Provider != "codex" || cfg.Model != "" || cfg.Mode != "" || cfg.ThinkingOption != "" {
		t.Errorf("a card on another provider inherits the board's model settings: %+v", cfg)
	}
	if cfg := BoardCardSessionConfig(Board{}, BoardCard{}, "codex"); cfg.Provider != "codex" {
		t.Errorf("default provider: %+v", cfg)
	}
}

func TestBoardCardIssueSame(t *testing.T) {
	shop := BoardCardIssue{Provider: "github", Number: 12, URL: "https://github.com/acme/shop/issues/12"}
	for _, c := range []struct {
		name string
		a, b BoardCardIssue
		want bool
	}{
		{"address", shop, BoardCardIssue{Provider: "github", Identifier: "#12", Number: 12, URL: "https://github.com/Acme/shop/issues/12/"}, true},
		{"number of another repository", shop, BoardCardIssue{Provider: "github", Number: 12, URL: "https://github.com/acme/docs/issues/12"}, false},
		{"key without an address", BoardCardIssue{Provider: "linear", Identifier: "ENG-42"}, BoardCardIssue{Provider: "linear", Identifier: "eng-42"}, true},
		{"key of another tracker", BoardCardIssue{Provider: "linear", Identifier: "ENG-42"}, BoardCardIssue{Provider: "jira", Identifier: "ENG-42"}, false},
	} {
		if got := c.a.Same(c.b); got != c.want {
			t.Errorf("%s: Same = %v, want %v", c.name, got, c.want)
		}
	}
	if got := shop.Ref(); got != "#12" {
		t.Errorf("Ref = %q", got)
	}
}
