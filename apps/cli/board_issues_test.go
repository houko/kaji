//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// issuesGH is a gh with a repository of issues, one file of JSON for each, which writes every request that changes something to the file calls.
const issuesGH = `#!/bin/sh
cd "$DIR" || exit 1
case "$*" in
"api --method PATCH repos/acme/rocket/issues/3 --input -")
	in=$(cat); echo "PATCH 3 $in" >> calls
	sed 's/"state":"open"/"state":"closed"/' 3.json > new && mv new 3.json && cat 3.json ;;
"api --method POST repos/acme/rocket/issues --input -")
	in=$(cat); echo "POST $in" >> calls
	echo '{"number":9,"title":"Refuel","body":"","html_url":"https://github.com/acme/rocket/issues/9","state":"open","updated_at":"2026-12-03T10:00:00Z","author_association":"OWNER"}' > 9.json; cat 9.json ;;
"api repos/acme/rocket/issues/3") cat 3.json ;;
"api repos/acme/rocket/issues?"*)
	[ -e nologin ] && { echo "To get started with GitHub CLI, please run:  gh auth login" >&2; exit 4; }
	out=
	for f in *.json; do
		case "$*" in *state=open*) grep -q '"state":"open"' "$f" || continue ;; esac
		out="$out${out:+,}$(cat "$f")"
	done
	echo "[$out]" ;;
*) echo "unexpected request: $*" >&2; exit 1 ;;
esac
`

// kaji board issues makes a board follow the issues of its repository, and writes there only when it may.
func TestBoardIssuesCLI(t *testing.T) {
	installReviewGH(t)
	dir := t.TempDir()
	for name, text := range map[string]string{
		"gh":     issuesGH,
		"3.json": `{"number":3,"title":"Leak","body":"Fuel","html_url":"https://github.com/acme/rocket/issues/3","state":"open","updated_at":"2026-12-01T10:00:00Z","author_association":"MEMBER","user":{"login":"ann"}}`,
		"4.json": `{"number":4,"title":"Mine","body":"Please","html_url":"https://github.com/acme/rocket/issues/4","state":"open","updated_at":"2026-12-02T10:00:00Z","author_association":"NONE","user":{"login":"bob"}}`,
		"5.json": `{"number":5,"title":"A pull request","html_url":"https://github.com/acme/rocket/pull/5","state":"open","updated_at":"2026-12-02T10:00:00Z","author_association":"MEMBER","pull_request":{}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DIR", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	repo, _ := newShipRepo(t)
	t.Setenv("KAJI_HOME", "")
	c := startGitCLI(t)
	var ws []protocol.Workspace
	c.run(&ws, "workspace", "create", "--path", repo)
	on := func(args ...string) []string {
		return append(append([]string{"board"}, args...), "--project", ws[0].ProjectID)
	}
	calls := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "calls"))
		return string(b)
	}
	cards := func() map[string]protocol.BoardCard {
		t.Helper()
		var list []protocol.BoardCard
		c.run(&list, on("cards")...)
		out := map[string]protocol.BoardCard{}
		for _, card := range list {
			out[card.Title] = card
		}
		return out
	}

	noLogin := filepath.Join(dir, "nologin")
	if err := os.WriteFile(noLogin, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.refused("gh auth login", on("issues", "on")...)
	if err := os.Remove(noLogin); err != nil {
		t.Fatal(err)
	}
	c.refused("follows no issues", on("issues", "sync")...)
	var b protocol.Board
	c.run(&b, on("issues", "on")...)
	if b.Issues == nil || b.Issues.Write || b.Issues.Label != "" || b.Issues.Error != "" {
		t.Fatalf("board: %+v", b.Issues)
	}
	have := cards()
	leak := have["Leak"]
	if len(have) != 2 || leak.Issue == nil || leak.Issue.Number != 3 || leak.ByHand || !have["Mine"].ByHand {
		t.Fatalf("cards of the issues: %+v", have)
	}
	if text := c.table(on("show", leak.ID)...); strings.Contains(text, "is closed") {
		t.Errorf("a board that only follows says it closes an issue:\n%s", text)
	}
	var added []protocol.BoardCard
	c.run(&added, on("add", "Refuel")...)
	c.refused("may not open issues", "board", "issues", "open", added[0].ID)

	c.run(&b, on("issues", "on", "--write")...)
	if text := c.table(on("show", leak.ID)...); !strings.Contains(text, "https://github.com/acme/rocket/issues/3, which is closed when the card is done") {
		t.Errorf("board show:\n%s", text)
	}
	if calls() != "" {
		t.Fatalf("written without being asked:\n%s", calls())
	}
	var opened protocol.BoardCard
	c.run(&opened, "board", "issues", "open", added[0].ID)
	if opened.Issue == nil || opened.Issue.Number != 9 || strings.Count(calls(), "POST") != 1 {
		t.Fatalf("card: %+v, calls:\n%s", opened.Issue, calls())
	}
	var done []protocol.BoardCard
	c.run(&done, "board", "accept", leak.ID)
	c.run(&b, on("issues", "sync")...)
	if !strings.Contains(calls(), `PATCH 3 {"state":"closed"}`) {
		t.Errorf("the issue of a card that is done stays open:\n%s", calls())
	}
	if got := cards(); len(got) != 3 || got["Leak"].Issue.State != "closed" {
		t.Errorf("cards after the sync: %+v", got)
	}
	c.run(&b, on("issues", "off")...)
	if b.Issues != nil {
		t.Errorf("board: %+v", b.Issues)
	}
}
