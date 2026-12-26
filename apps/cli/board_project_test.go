//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// projectGH is a gh with one project of two items, which writes every request it gets to the file calls.
const projectGH = `#!/bin/sh
in=$(cat)
printf '%s\n' "$in" >> "$DIR/calls"
[ -e "$DIR/noscope" ] && { echo "Your token has not been granted the required scopes to execute this query." >&2; exit 1; }
case "$in" in
*projectsV2*) echo '{"data":{"repositoryOwner":{"projectsV2":{"nodes":[{"number":7,"title":"Roadmap","url":"https://github.com/orgs/acme/projects/7"}]}}}}' ;;
*addProjectV2DraftIssue*)
	touch "$DIR/added"
	echo '{"data":{"addProjectV2DraftIssue":{"projectItem":{"id":"IT_3"}}}}' ;;
*updateProjectV2ItemFieldValue*) echo '{"data":{"updateProjectV2ItemFieldValue":{"projectV2Item":{"id":"IT"}}}}' ;;
*projectV2\(number*)
	more=
	[ -e "$DIR/added" ] && more=',{"id":"IT_3","fieldValueByName":{"name":"Next up","updatedAt":"2026-12-01T10:00:00Z"},"content":{"__typename":"DraftIssue","title":"Refuel","body":""}}'
	echo '{"data":{"repositoryOwner":{"projectV2":{"id":"PVT_1","title":"Roadmap","url":"https://github.com/orgs/acme/projects/7","field":{"id":"F_1","options":[{"id":"o1","name":"Next up"},{"id":"o2","name":"In Progress"},{"id":"o4","name":"Done"}]},"items":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"IT_1","fieldValueByName":{"name":"Next up","updatedAt":"2026-12-01T10:00:00Z"},"content":{"__typename":"Issue","number":3,"title":"Leak","body":"Fuel","url":"https://github.com/acme/rocket/issues/3","state":"OPEN","authorAssociation":"NONE","author":{"login":"ann"}}},{"id":"IT_2","fieldValueByName":{"name":"In Progress","updatedAt":"2026-12-01T10:00:00Z"},"content":{"__typename":"DraftIssue","title":"Paint","body":"Red"}}'"$more"']}}}}}' ;;
*) echo "unexpected request: $in" >&2; exit 1 ;;
esac
`

// kaji board project keeps a board in step with a GitHub project: its items become cards, a card that moves moves its item, and ending it leaves both.
func TestBoardProjectCLI(t *testing.T) {
	installReviewGH(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(projectGH), 0o755); err != nil {
		t.Fatal(err)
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

	noScope := filepath.Join(dir, "noscope")
	if err := os.WriteFile(noScope, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.refused("gh auth refresh -s project", on("project", "ls")...)
	c.refused("gh auth refresh -s project", on("project", "set", "acme/7")...)
	if err := os.Remove(noScope); err != nil {
		t.Fatal(err)
	}

	var list []protocol.BoardProject
	c.run(&list, on("project", "ls", "--owner", "acme")...)
	if len(list) != 1 || list[0].Ref() != "acme/7" || list[0].Title != "Roadmap" {
		t.Fatalf("projects: %+v", list)
	}
	c.refused("the board is in step with no project", on("project", "sync")...)
	c.refused(`no status "Later"`, on("project", "set", "acme/7", "--todo", "Later")...)
	var b protocol.Board
	c.run(&b, on("project", "set", "https://github.com/orgs/acme/projects/7", "--todo", "Next up")...)
	if b.Project == nil || b.Project.Ref() != "acme/7" || b.Project.Statuses[protocol.BoardTodo] != "Next up" || b.Project.Error != "" {
		t.Fatalf("board: %+v", b.Project)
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
	have := cards()
	leak, paint := have["Leak"], have["Paint"]
	if len(have) != 2 || leak.Status != protocol.BoardTodo || leak.Issue == nil || leak.Issue.Number != 3 || !leak.ByHand || paint.Status != protocol.BoardInProgress || paint.Prompt != "Red" {
		t.Fatalf("cards of the items: %+v", have)
	}
	if text := c.table(on("show", leak.ID)...); !strings.Contains(text, "https://github.com/acme/rocket/issues/3") || !strings.Contains(text, "leaves this card to you") {
		t.Errorf("board show:\n%s", text)
	}

	var moved []protocol.BoardCard
	c.run(&moved, on("move", paint.ID, "done")...)
	c.run(&b, on("project", "sync")...)
	if !strings.Contains(calls(), `"item":"IT_2","option":"o4"`) {
		t.Errorf("the moved card did not move its item:\n%s", calls())
	}

	var added []protocol.BoardCard
	c.run(&added, on("add", "Refuel")...)
	var in protocol.BoardCard
	c.run(&in, "board", "project", "add", added[0].ID)
	if in.Item == nil || in.Item.ID != "IT_3" || in.Item.Status != "Next up" {
		t.Errorf("card in the project: %+v", in.Item)
	}
	c.refused("the card is in the project already", "board", "project", "add", added[0].ID)

	b = protocol.Board{}
	c.run(&b, on("project", "off")...)
	if b.Project != nil || len(cards()) != 3 {
		t.Errorf("after the end: %+v, %d cards", b.Project, len(cards()))
	}
}
