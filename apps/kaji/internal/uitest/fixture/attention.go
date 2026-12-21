//go:build !js

package fixture

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
)

// ReadWorkspaceFinish lets the workspace's agents finish, marks their finish read and waits until its sidebar row no longer offers Mark as read, so a row press that follows restores the workspace's layout instead of opening the agent (AppState.OpenAttention).
func ReadWorkspaceFinish(t *testing.T, app *nsgotest.App, cl *client.Client, wsID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	agents, err := cl.ListAgents(ctx, wsID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if _, err := cl.WaitForFinish(ctx, a.ID, 10000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cl.ClearWorkspaceAttention(ctx, wsID); err != nil {
		t.Fatal(err)
	}
	RevealRow(app, wsID)
	app.RightClick("id:ws-row-" + wsID)
	app.WaitFor("id:ws-menu-rename-"+wsID, 3*time.Second)
	app.Press("id:ws-menu-more-" + wsID)
	app.WaitFor("id:ws-menu-regenerate-title-"+wsID, 3*time.Second)
	app.WaitForGone("id:ws-mark-read-"+wsID, 3*time.Second)
	// Escape closes More, then the menu.
	app.Key("escape")
	app.WaitForGone("id:ws-menu-regenerate-title-"+wsID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-menu-rename-"+wsID, 3*time.Second)
}
