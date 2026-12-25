//go:build !js

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIProfileEditAndBrief(t *testing.T) {
	f := newConversationFixture(t)
	find := func(id string) *protocol.SessionProfile {
		t.Helper()
		list, err := f.cl.ListProfiles(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range list {
			if list[i].ID == id {
				return &list[i]
			}
		}
		return nil
	}
	dir := t.TempDir()
	prompt, mcp := filepath.Join(dir, "prompt.txt"), filepath.Join(dir, "mcp.json")
	for path, text := range map[string]string{prompt: "Review it twice.\n", mcp: `{"mcpServers": {"docs": {"url": "http://127.0.0.1:1/mcp"}}}`} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var p protocol.SessionProfile
	f.ok(&p, "profile", "create", "Careful", "--provider", "demo/kaji-fast", "--mode", "plan", "--thinking", "high", "--system-prompt-file", prompt, "--mcp-file", mcp)
	if s := find(p.ID); s == nil || s.Provider != "demo" || s.Model != "kaji-fast" || s.Mode != "plan" || s.ThinkingOption != "high" || s.SystemPrompt != "Review it twice." || s.McpServers["docs"].Type != "http" {
		t.Fatalf("created profile = %+v", s)
	}
	f.fails("exists", "profile", "create", "Careful", "--provider", "demo")
	f.fails("nosuch", "profile", "create", "Other", "--provider", "demo/nosuch")

	id := f.run("--profile", "Careful", "--cwd", t.TempDir(), "hello")
	if a := f.session(id); a.Model != "kaji-fast" || a.Mode != "plan" {
		t.Fatalf("the session of the profile runs %s in %s", a.Model, a.Mode)
	}
	var brief struct {
		SessionID   string `json:"sessionId"`
		ProfileName string `json:"profileName"`
	}
	f.ok(&brief, "session", "brief", id)
	if brief.SessionID != id || brief.ProfileName != "Careful" {
		t.Fatalf("brief = %+v", brief)
	}

	f.ok(nil, "profile", "update", "Careful", "--name", "Quick", "--mode", "default", "--description", "Small jobs")
	if s := find(p.ID); s == nil || s.Name != "Quick" || s.Mode != "default" || s.Description != "Small jobs" || s.Model != "kaji-fast" || s.SystemPrompt == "" {
		t.Fatalf("updated profile = %+v", s)
	}
	f.fails("has no mode", "profile", "update", "Quick", "--mode", "nosuch")
	f.fails("has no thinking option", "profile", "create", "Other", "--provider", "demo", "--thinking", "nosuch")
	f.ok(nil, "profile", "create", "Other", "--provider", "demo")
	f.fails("exists", "profile", "update", "Other", "--name", "quick")
	f.ok(nil, "profile", "update", "Other", "--name", "other")
	var shown protocol.SessionProfile
	f.ok(&shown, "profile", "show", "Quick")
	if shown.ID != p.ID || shown.Mode != "default" {
		t.Fatalf("shown profile = %+v", shown)
	}
	f.ok(nil, "profile", "delete", "Quick")
	if s := find(p.ID); s != nil {
		t.Fatalf("delete left %+v", s)
	}
	f.fails("unknown session profile", "profile", "delete", "Quick")
}
