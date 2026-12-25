//go:build !js

package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAskAdvisorTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if _, err := srv.deps.Profiles.SaveProfile(protocol.SessionProfile{ID: profiles.AdvisorID, Name: "Advisor", Provider: "gone"}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(srv.ToolNames(""), "ask_advisor") {
		t.Fatal("ask_advisor is offered to a client that is not a session")
	}
	caller, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, caller.ID)
	type result struct {
		Asked    []askedAdvisor           `json:"asked"`
		Skipped  []session.SkippedAdvisor `json:"skipped"`
		Guidance string                   `json:"guidance"`
	}
	var one result
	call(t, cs, "ask_advisor", map[string]any{"question": "Is the approach sound?"}, &one)
	if len(one.Asked) != 1 || one.Asked[0].Profile != "Advisor" || one.Asked[0].Provider != "demo" || one.Guidance == "" || !strings.Contains(one.Asked[0].Warning, "gone") {
		t.Fatalf("ask_advisor = %+v", one)
	}
	id := one.Asked[0].SessionID
	if slices.Contains(srv.ToolNames(id), "ask_advisor") {
		t.Fatal("ask_advisor is offered to an advisor")
	}
	waitSettled(t, am, id)

	for _, name := range []string{"Red", "Blue"} {
		if _, err := srv.deps.Profiles.SaveProfile(protocol.SessionProfile{Name: name, Provider: "demo"}); err != nil {
			t.Fatal(err)
		}
	}
	var several result
	call(t, cs, "ask_advisor", map[string]any{"question": "Is the approach sound?", "advisors": []string{"Red", "Blue"}}, &several)
	if len(several.Asked) != 2 || several.Asked[0].Profile != "Red" || several.Asked[1].Profile != "Blue" || !strings.Contains(several.Guidance, "Compare") {
		t.Fatalf("ask_advisor = %+v", several)
	}
	for _, a := range several.Asked {
		waitSettled(t, am, a.SessionID)
	}
	// The demo agent may stop to ask about the advice it was sent.
	if err := am.Abort(caller.ID); err != nil {
		t.Fatal(err)
	}
}
