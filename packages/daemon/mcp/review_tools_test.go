//go:build !js

package mcp

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/review"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReviewToolsListedToReviewers lists run_review to every session, and add_review_note and finish_review only to reviewer sessions and clients outside any session.
func TestReviewToolsListedToReviewers(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(providers.NewMockProvider())
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	cfg := func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "demo"} }
	gitSvc := git.NewService()
	lib := prompts.NewLibrary(st, gitSvc, am, cfg)
	srv := NewServer(st, am, gitSvc, ExtendedDeps{Prompts: lib, Reviews: review.NewRunner(st, am, gitSvc, lib, cfg, nil), Config: cfg})
	writer, err := am.Create(protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	reviewer, err := am.Create(protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: writer.ID, Labels: map[string]string{protocol.ReviewSessionLabel: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		caller   string
		reviewer bool
	}{{writer.ID, false}, {reviewer.ID, true}, {"", true}} {
		names := srv.ToolNames(c.caller)
		if !slices.Contains(names, "run_review") {
			t.Fatalf("%q: run_review missing", c.caller)
		}
		if slices.Contains(names, "add_review_note") != c.reviewer || slices.Contains(names, "finish_review") != c.reviewer {
			t.Fatalf("%q lists the reviewer tools: %v, want %v", c.caller, slices.Contains(names, "add_review_note"), c.reviewer)
		}
	}
	for _, name := range []string{"run_review", "add_review_note", "finish_review"} {
		if toolPermissions[name] != protocol.PermWorkspaceWrite {
			t.Fatalf("%s needs %q", name, toolPermissions[name])
		}
	}
}
