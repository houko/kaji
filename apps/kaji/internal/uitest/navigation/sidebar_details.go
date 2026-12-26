//go:build !js

package navigation

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SidebarDetails rests the pointer on rows of the workspace list: a card beside the row shows the whole title, what goes on, the model, the branch and the last words. The menu, a press and the keyboard do not leave one behind, and the workspace on screen has none.
func SidebarDetails(t *testing.T) {
	f := startAttentionRankApp(t)
	app := f.app
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, args := range [][]string{{"init", "-q", "-b", "fix/totals-with-discount"}, {"-c", "user.name=Mira Chen", "-c", "user.email=mira@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "start"}, {"branch", "main"}, {"-c", "user.name=Mira Chen", "-c", "user.email=mira@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "fix"}} {
		if out, err := exec.CommandContext(ctx, "git", append([]string{"-C", f.dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	const title = "Checkout shows the wrong total when a discount and a gift card are used together"
	res, err := f.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: f.dir, Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast"}, InitialPrompt: "Find out why the total is wrong"})
	if err != nil || res.Session == nil {
		t.Fatal(err)
	}
	if _, err := f.cl.WaitForFinish(ctx, res.Session.ID, 15000); err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	row := "id:ws-row-" + id
	app.WaitFor(row, 8*time.Second)
	fixture.WaitState(t, app, 8*time.Second, func() bool {
		a := f.st.Session(res.Session.ID)
		return a != nil && a.LastAssistantText != ""
	})
	// Its commit is not merged yet, which the row marks.
	app.WaitFor("id:ws-unmerged-"+id, 8*time.Second)
	app.Settle()
	app.Screenshot("sidebar-details/01-row")

	card := "id:ws-card"
	app.Hover(row)
	app.Advance(time.Second)
	app.WaitFor(card, 5*time.Second)
	app.Advance(time.Second)
	app.WaitFor(card+" >> text:"+title, 3*time.Second)
	for id, want := range map[string]string{"ws-card-model": "kaji", "ws-card-branch": "fix/totals-with-discount", "ws-card-unmerged": "1 commit not in main yet", "ws-card-said": "", "ws-card-status": ""} {
		if got := app.Find("id:" + id).Text; got == "" || !strings.Contains(strings.ToLower(got), want) {
			t.Fatalf("%s says %q, want %q in it", id, got, want)
		}
	}
	app.Settle()
	app.Screenshot("sidebar-details/02-card")

	app.HoverOut()
	app.Advance(time.Second)
	app.WaitForGone(card, 5*time.Second)

	// The menu of the row takes the card's place.
	app.Hover(row)
	app.Advance(time.Second)
	app.WaitFor(card, 5*time.Second)
	app.RightClick(row)
	app.WaitFor("id:ws-menu-pin-"+id, 3*time.Second)
	app.Advance(time.Second)
	app.WaitForGone(card, 5*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-pin-"+id, 3*time.Second)
	app.HoverOut()
	app.Advance(time.Second)

	// A press shows the workspace, which needs no card.
	app.Hover(row)
	app.Advance(time.Second)
	app.WaitFor(card, 5*time.Second)
	app.Press(row)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitForGone(card, 5*time.Second)
	app.HoverOut()
	app.Hover(row)
	app.Advance(2 * time.Second)
	app.Settle()
	if app.Exists(card) {
		t.Fatal("the workspace on screen has a card")
	}

	// The card stands beside the row and covers none.
	other := "id:ws-row-" + f.ready
	app.HoverOut()
	app.Hover(other)
	app.Advance(time.Second)
	app.WaitFor(card, 5*time.Second)
	app.Advance(time.Second)
	r, c := app.Find(other).WindowFrame(), app.Find(card).WindowFrame()
	if c.Origin.X < r.Origin.X+r.Size.Width-core.Points(1) {
		t.Fatalf("the card at %v covers the row at %v", c, r)
	}

	// The mark goes once the base branch has the commit.
	if out, err := exec.CommandContext(ctx, "git", "-C", f.dir, "branch", "-f", "main", "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("git branch: %v %s", err, out)
	}
	// The folder was open before it became a repository, so the daemon watches its files and not its branches.
	if err := os.WriteFile(filepath.Join(f.dir, "notes.md"), []byte("Totals\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:ws-unmerged-"+id, 15*time.Second)
}
