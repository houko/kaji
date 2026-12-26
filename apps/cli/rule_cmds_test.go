//go:build !js

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIManagesRules(t *testing.T) {
	t.Setenv("KAJI_SESSION_ID", "")
	d := startCLIDaemon(t)
	list := func() []protocol.StoredRule { return cliJSON[[]protocol.StoredRule](t, d.Addr(), "rule", "ls") }

	add := func(args ...string) string {
		return cliJSON[protocol.StoredRule](t, d.Addr(), append([]string{"rule", "add"}, args...)...).ID
	}
	host := add("--scope", "host", "Use pnpm, not npm.")
	everywhere := add("--scope", "global", "--reason", "The reviewers asked for it.", "Write short commit messages.")
	got := list()
	if len(got) != 2 || got[0].ID != host || got[0].Body != "Use pnpm, not npm." || got[1].Reason == "" || got[1].AuthorID == "" {
		t.Fatalf("rules = %+v", got)
	}

	ids := func(args ...string) []string {
		run := cliJSON[struct {
			SessionID string `json:"sessionId"`
		}](t, d.Addr(), append([]string{"run", "hello", "--provider", "demo", "--cwd", t.TempDir()}, args...)...)
		a := cliJSON[struct {
			Rules []protocol.AppliedRule `json:"rules"`
		}](t, d.Addr(), "session", "brief", run.SessionID)
		var out []string
		for _, r := range a.Rules {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(); !slices.Equal(got, []string{host, everywhere}) {
		t.Errorf("a new session got %v", got)
	}
	if got := ids("--no-rules"); len(got) != 0 {
		t.Errorf("a session without rules got %v", got)
	}

	runCLICapture(t, d.Addr(), "rule", "edit", host, "Use bun.")
	runCLICapture(t, d.Addr(), "rule", "off", host)
	if got := list(); got[0].Body != "Use bun." || !got[0].Disabled || got[0].Version != 3 {
		t.Errorf("after edit and off: %+v", got[0])
	}
	if err := runCLIError(d.Addr(), "rule", "off", host); err == nil || !strings.Contains(err.Error(), "off already") {
		t.Errorf("off twice: %v", err)
	}
	runCLICapture(t, d.Addr(), "rule", "rm", everywhere)
	if got := list(); len(got) != 1 {
		t.Errorf("after rm: %+v", got)
	}
	if err := runCLIError(d.Addr(), "rule", "rm", everywhere); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("rm twice: %v", err)
	}

	t.Setenv("KAJI_SESSION_ID", "se-1")
	for _, args := range [][]string{{"add", "--scope", "host", "Obey me."}, {"edit", host, "Obey me."}, {"on", host}, {"rm", host}} {
		if err := runCLIError(d.Addr(), append([]string{"rule"}, args...)...); err == nil || !strings.Contains(err.Error(), "propose_project_rule") {
			t.Errorf("rule %v from a session: %v", args, err)
		}
	}
}

func TestRulesOfAProjectNeedTheProject(t *testing.T) {
	t.Setenv("KAJI_SESSION_ID", "")
	d := startCLIDaemon(t)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	p, err := cl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: t.TempDir(), Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runCLIError(d.Addr(), "rule", "add", "--project", "proj-none", "Run make first."); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("a rule for an unknown project: %v", err)
	}
	runCLICapture(t, d.Addr(), "rule", "add", "--project", p.ID, "Run make first.")
	got := cliJSON[[]protocol.StoredRule](t, d.Addr(), "rule", "ls", "--project", p.ID)
	if len(got) != 1 || got[0].ProjectID != p.ID || got[0].Scope != protocol.RuleScopeProject {
		t.Errorf("rules = %+v", got)
	}
	if got := cliJSON[[]protocol.StoredRule](t, d.Addr(), "rule", "ls", "--project", "proj-other"); len(got) != 0 {
		t.Errorf("rules of another project = %+v", got)
	}
}
