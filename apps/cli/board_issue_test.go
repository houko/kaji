//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// `kaji board add --issue` makes one card of an issue, however often it runs, and only reads from the forge.
func TestBoardCardFromIssueCLI(t *testing.T) {
	gh := installReviewGH(t)
	repo, _ := newShipRepo(t)
	t.Setenv("KAJI_HOME", "")
	c := startGitCLI(t)
	var ws []protocol.Workspace
	c.run(&ws, "workspace", "create", "--path", repo)
	project := ws[0].ProjectID

	add := func(args ...string) protocol.BoardCard {
		t.Helper()
		var cards []protocol.BoardCard
		c.run(&cards, append([]string{"board", "add", "--project", project}, args...)...)
		if len(cards) != 1 {
			t.Fatalf("board add %v printed %+v", args, cards)
		}
		return cards[0]
	}
	card := add("--issue", "#3")
	if card.Title != "Leak" || !strings.Contains(card.Prompt, "Fuel") || card.Issue == nil || card.Issue.Number != 3 || card.Issue.URL != "https://github.com/acme/rocket/issues/3" {
		t.Fatalf("card of the issue: %+v, %+v", card, card.Issue)
	}
	if again := add("Another title", "--issue", "3"); again.ID != card.ID || again.Title != "Leak" {
		t.Fatalf("the issue was added twice: %+v", again)
	}
	if plain := add("Refuel"); plain.Issue != nil || plain.ID == card.ID {
		t.Fatalf("plain card: %+v", plain)
	}
	calls, err := os.ReadFile(filepath.Join(gh, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	for call := range strings.Lines(string(calls)) {
		if strings.HasPrefix(call, "issue ") && !strings.HasPrefix(call, "issue view 3") {
			t.Errorf("gh was asked to %s", call)
		}
	}
	for want, args := range map[string][]string{
		"a card needs a title": {},
		"--issue must be":      {"--issue", "leak"},
		"--tracker goes with":  {"--tracker", "linear"},
		"--tracker must be":    {"--issue", "ENG-1", "--tracker", "trello"},
	} {
		c.refused(want, append([]string{"board", "add", "--project", project}, args...)...)
	}
}
