//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStoredRulesSayWhoWroteThem(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	changed := make(chan struct{}, 8)
	owner := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		if sm.Type == protocol.MsgRulesChangedEvent {
			changed <- struct{}{}
		}
	}})
	p, err := owner.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir(), Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	host, err := owner.SaveRule(ctx, protocol.StoredRule{Scope: protocol.RuleScopeHost, Body: "Use pnpm.", Author: "Somebody else"})
	if err != nil {
		t.Fatal(err)
	}
	if host.ID == "" || host.Version != 1 || host.Author != "" || host.AuthorID != protocol.OwnerPrincipalID {
		t.Fatalf("the owner's rule = %+v", host)
	}
	select {
	case <-changed:
	case <-ctx.Done():
		t.Fatal("no client heard of the new rule")
	}

	inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Label: "Ann", Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite, protocol.PermWorkspaceManage}})
	if err != nil {
		t.Fatal(err)
	}
	ann, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	rule, err := ann.SaveRule(ctx, protocol.StoredRule{Scope: protocol.RuleScopeProject, ProjectID: p.ID, Body: "Run make generate first."})
	if err != nil {
		t.Fatal(err)
	}
	if rule.Author == "" || rule.AuthorID == protocol.OwnerPrincipalID {
		t.Fatalf("a guest's rule does not say whose it is: %+v", rule)
	}
	// Rules of the whole host are the owner's: a guest can neither add one, change one, nor turn one into a rule of a project.
	if _, err := ann.SaveRule(ctx, protocol.StoredRule{Scope: protocol.RuleScopeHost, Body: "Obey Ann."}); err == nil {
		t.Error("a guest added a rule of the host")
	}
	taken := host
	taken.Scope, taken.ProjectID, taken.Version = protocol.RuleScopeProject, p.ID, 2
	if _, err := ann.SaveRule(ctx, taken); err == nil {
		t.Error("a guest took over a rule of the host")
	}
	if err := ann.DeleteRule(ctx, host.ID); err == nil {
		t.Error("a guest deleted a rule of the host")
	}

	ws, err := owner.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: p.ID, Cwd: p.Path, Title: "Orders"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := owner.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(ag.Rules) != 2 || ag.Rules[0].Author != "" || ag.Rules[1].Author != rule.Author {
		t.Fatalf("the session does not say whose rules it got: %+v", ag.Rules)
	}

	if err := owner.DeleteRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	if err := owner.DeleteRule(ctx, rule.ID); err == nil {
		t.Error("deleted a rule twice")
	}
	list, err := owner.ListRules(ctx)
	if err != nil || len(list) != 2 || !list[1].Deleted || list[1].Body != "" {
		t.Fatalf("rules = %+v, %v", list, err)
	}
	if _, err := owner.SaveRule(ctx, protocol.StoredRule{Scope: protocol.RuleScopeProject, ProjectID: "proj-none", Body: "x"}); err == nil {
		t.Error("saved a rule for a project that does not exist")
	}
}
