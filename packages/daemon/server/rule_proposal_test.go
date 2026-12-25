//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRuleProposalReachesClientsAndIsResolved(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := d.sessions.ProposeRule(ag.ID, "Use the staging database for tests.", "The production one is read only.")
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.sessions.ProposeRule(ag.ID, "Name branches after the ticket.", "The user said so.")
	if err != nil {
		t.Fatal(err)
	}
	// Unlike a proposed move, a rule still makes sense after the next message.
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "go on"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, ag.ID, 20000); err != nil {
		t.Fatal(err)
	}
	got, err := cl.ResolveRuleProposal(ctx, ag.ID, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.RuleProposals) != 1 || got.RuleProposals[0] != second {
		t.Fatalf("proposals = %+v, want %+v", got.RuleProposals, second)
	}
	if _, err := cl.ResolveRuleProposal(ctx, "se-gone", first.ID); err == nil {
		t.Fatal("a session that does not exist has no proposals")
	}
}
