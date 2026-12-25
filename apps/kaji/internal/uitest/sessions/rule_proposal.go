//go:build !js

package sessions

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const proposedRule = "Run make generate before the tests: the API client is generated and not checked in."

// seedRuleHome writes a daemon home with a session at rest that proposed two rules.
func seedRuleHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "shop-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = st.SaveProject(protocol.Project{ID: "proj-shop", Name: "Shop", Path: dir})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-orders", ProjectID: "proj-shop", Title: "Orders", Cwd: dir})
	must(err)
	now := time.Now().UTC()
	snap := protocol.SessionSnapshot{ID: "se-orders", Title: "Order export", WorkspaceID: "ws-orders", ProjectID: "proj-shop", Cwd: dir, Provider: "demo", Status: protocol.SessionStatusIdle, RuleProposals: []protocol.RuleProposal{
		{ID: "rule-1", Text: proposedRule, Reason: "The tests failed with a missing package until I generated it.", CreatedAt: now},
		{ID: "rule-2", Text: "Orders are exported in UTC.", Reason: "You corrected the time zone twice.", CreatedAt: now},
	}}
	_, err = st.SaveSession(snap)
	must(err)
	for _, it := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, ID: "msg-1", TurnID: "turn-1", Text: "Export the orders of a month as CSV."},
		{Type: protocol.TimelineAssistantMessage, ID: "reply-1", TurnID: "turn-1", Text: "The export is in place and its tests pass."},
	} {
		row, err := st.AppendTimelineRow(snap.ID, 0, it)
		must(err)
		snap.LastSequence = row.Sequence
	}
	_, err = st.SaveSession(snap)
	must(err)
	return home
}

// RuleProposal covers the rules a session offers for its project: one is reviewed and adopted, the other declined, and only the adopted one is among the rules.
func RuleProposal(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: seedRuleHome(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	left := func() int {
		a, err := cl.GetSession(ctx, "se-orders")
		if err != nil {
			t.Fatal(err)
		}
		return len(a.RuleProposals)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-ws-orders", 5*time.Second)
	app.Press("id:ws-row-ws-orders")
	app.WaitFor("id:rule-proposal-text", 5*time.Second)
	if got := app.Find("id:rule-proposal-text"); got.Text != proposedRule || got.Frame.Size.Height < 13 {
		t.Fatalf("card shows %q, %g high", got.Text, got.Frame.Size.Height)
	}
	app.Settle()
	app.Screenshot("rule-proposal/card")

	app.Press("id:rule-proposal-review")
	app.WaitFor("id:rule-body", 5*time.Second)
	if got := app.Find("id:rule-body").Text; got != proposedRule {
		t.Fatalf("the review starts from %q", got)
	}
	app.Settle()
	app.Screenshot("rule-proposal/review")
	app.Press("id:rule-adopt")
	app.WaitForGone("id:rule-body", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return left() == 1 })

	app.WaitFor("text:Orders are exported in UTC.", 5*time.Second)
	app.Press("id:rule-proposal-decline")
	app.WaitForGone("id:rule-proposal", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return left() == 0 })
	app.Settle()
	app.Screenshot("rule-proposal/none")

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "profiles")
	app.WaitFor("text:"+proposedRule, 3*time.Second)
	app.ScrollIntoView("text:" + proposedRule)
	if app.Exists("text:Orders are exported in UTC.") {
		t.Fatal("a declined rule is among the rules")
	}
	app.Settle()
	app.Screenshot("rule-proposal/settings")
}
