//go:build !js

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SubagentModel picks what subagents run in the composer's menu, starts one as a session does, and goes back to following the main session.
func SubagentModel(t *testing.T) {
	app, cl, lead := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const wait = 5 * time.Second
	pick := func(item string) {
		t.Helper()
		app.Press("id:composer-config")
		app.WaitFor("id:composer-subagents", wait)
		app.Press("id:composer-subagents")
		app.WaitFor(item, wait)
	}
	child := func() protocol.SessionSnapshot {
		t.Helper()
		a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{CallerSessionID: lead.ID, Config: protocol.SessionConfig{Title: "Check the release notes"}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	saved := func(want protocol.ChildSessionModel) {
		t.Helper()
		app.WaitUntil(wait, func() bool {
			cfg, err := cl.GetDaemonConfig(ctx)
			return err == nil && cfg.ChildSessionModel == want
		})
	}

	app.Settle()
	app.Screenshot("subagent-model/01-follows")
	if app.Exists("id:composer-subagents-chosen") {
		t.Fatal("the composer names a model for subagents that nobody chose")
	}
	pick("id:composer-subagents-demo")
	app.Settle()
	app.Screenshot("subagent-model/02-menu")
	app.Press("id:composer-subagents-demo")
	app.WaitFor("id:composer-subagents-demo-kaji-fast", wait)
	app.Press("id:composer-subagents-demo-kaji-fast")
	app.WaitFor("id:composer-subagents-chosen", wait)
	pick("id:composer-subagents-thinking-high")
	app.Press("id:composer-subagents-thinking-high")
	want := protocol.ChildSessionModel{Provider: "demo", Model: "kaji-fast", ThinkingOption: "high"}
	saved(want)
	app.Settle()
	app.Screenshot("subagent-model/03-chosen")
	if a := child(); a.Provider != want.Provider || a.Model != want.Model || a.ThinkingOption != want.ThinkingOption {
		t.Errorf("a subagent runs %s/%s (%s), want %+v", a.Provider, a.Model, a.ThinkingOption, want)
	}

	pick("id:composer-subagents-follow")
	app.Press("id:composer-subagents-follow")
	app.WaitForGone("id:composer-subagents-chosen", wait)
	saved(protocol.ChildSessionModel{})
	if a := child(); a.Provider != lead.Provider || a.Model != lead.Model || a.ThinkingOption != lead.ThinkingOption {
		t.Errorf("a subagent runs %s/%s (%s), want what its creator runs, %s/%s (%s)", a.Provider, a.Model, a.ThinkingOption, lead.Provider, lead.Model, lead.ThinkingOption)
	}
}
