//go:build !js

package server_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProviderCatalogRPCs(t *testing.T) {
	// Presets launch through npx; keep discovery to explicit refreshes so the test never downloads sessions.
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer cl.Close()

	for _, id := range []string{"unknown", "demo"} {
		result, err := cl.VerifyProvider(ctx, id, "")
		if err != nil || result.Connected || result.Reason != protocol.VerifyUnavailable {
			t.Fatalf("verify %s: %+v, %v", id, result, err)
		}
	}

	catalog, err := cl.ListACPCatalog(ctx)
	if err != nil || len(catalog) < 30 {
		t.Fatalf("acp catalog: %d entries, err=%v", len(catalog), err)
	}
	cfg, err := cl.AddACPCatalogEntry(ctx, "qwen-code")
	if err != nil {
		t.Fatalf("add qwen-code: %v", err)
	}
	conf := cfg.Providers["qwen-code"]
	if conf.Extends != "acp" || conf.Label != "Qwen Code" || len(conf.Command) == 0 {
		t.Fatalf("qwen-code config = %+v", conf)
	}
	provs, err := cl.ListProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var qwen *protocol.ProviderSnapshotEntry
	for i := range provs {
		if provs[i].Provider == "qwen-code" {
			qwen = &provs[i]
		}
	}
	if qwen == nil || qwen.Extends != "acp" || qwen.Source != "custom" {
		t.Fatalf("qwen-code provider not registered: %+v", qwen)
	}
	catalog, _ = cl.ListACPCatalog(ctx)
	for _, e := range catalog {
		if e.ID == "qwen-code" && !e.Added {
			t.Fatal("qwen-code preset should be marked added")
		}
	}
	if _, err := cl.AddACPCatalogEntry(ctx, "does-not-exist"); err == nil {
		t.Fatal("unknown preset should fail")
	}

	diag, err := cl.ProviderDiagnostic(ctx, "demo")
	if err != nil || diag.Provider != "demo" || diag.Text == "" {
		t.Fatalf("diagnostic = %+v err=%v", diag, err)
	}
	snap, err := cl.RefreshProvider(ctx, "demo")
	if err != nil || snap.Provider != "demo" || len(snap.Models) == 0 {
		t.Fatalf("refresh = %+v err=%v", snap, err)
	}
	check, err := cl.CheckProviderUpdate(ctx, "demo", false)
	if err != nil || check.Status != "unknown" || check.CanUpdate {
		t.Fatalf("update check = %+v err=%v", check, err)
	}
	if _, err := cl.UpdateProvider(ctx, "demo"); err == nil {
		t.Fatal("demo provider cannot update itself")
	}

	cmds, err := cl.ListCommandsFor(ctx, "qwen-code", t.TempDir())
	if err != nil || len(cmds) < 6 {
		t.Fatalf("commands = %+v err=%v", cmds, err)
	}

	configDir, project := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".claude", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".claude", "agents", "scout.md"), []byte("---\nname: scout\ndescription: Looks ahead\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	subagents, err := cl.ListSubagentDefinitions(ctx, "claude", project)
	if want := (protocol.SubagentDefinition{Name: "scout", Description: "Looks ahead", Source: protocol.SubagentSourceProject, Mention: "@agent-scout"}); err != nil || len(subagents) == 0 || subagents[0] != want {
		t.Fatalf("subagents = %+v err=%v, want %+v first", subagents, err, want)
	}
	if subagents, err := cl.ListSubagentDefinitions(ctx, "demo", project); err != nil || len(subagents) != 0 {
		t.Fatalf("the demo has subagents: %+v err=%v", subagents, err)
	}

	// Provider options travel with the session and merge as patches.
	wsResp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "opts"})
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	ws := wsResp.Workspace
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo", ProviderOptions: map[string]any{"fast_mode": true, "service_tier": "flex"}}})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if ag.ProviderOptions["fast_mode"] != true {
		t.Fatalf("provider options not stored: %+v", ag.ProviderOptions)
	}
	updated, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: ag.ID, ProviderOptions: map[string]any{"fast_mode": nil, "plan_mode": true}})
	if err != nil {
		t.Fatalf("update session: %v", err)
	}
	if _, ok := updated.ProviderOptions["fast_mode"]; ok || updated.ProviderOptions["plan_mode"] != true || updated.ProviderOptions["service_tier"] != "flex" {
		t.Fatalf("patched options = %+v", updated.ProviderOptions)
	}
}

// A second account of an agent is a provider of its own with a folder of its own.
func TestAddProviderAccount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	for _, tc := range []struct{ agent, name string }{{"gemini", "Work"}, {"claude", " "}, {"claude", strings.Repeat("x", 41)}} {
		if res, err := cl.AddProviderAccount(ctx, tc.agent, tc.name); err == nil {
			t.Errorf("account %q of %s was added: %+v", tc.name, tc.agent, res)
		}
	}
	for _, want := range []string{"claude-work", "claude-work-2"} {
		res, err := cl.AddProviderAccount(ctx, "claude", " Work ")
		if err != nil {
			t.Fatal(err)
		}
		if conf := res.Config.Providers[want]; res.Provider != want || conf.Extends != "claude" || conf.Label != "Claude Code · Work" || conf.Env != nil {
			t.Fatalf("added %s %+v, want %s", res.Provider, conf, want)
		}
		if info, err := os.Stat(filepath.Join(home, "."+want)); err != nil || !info.IsDir() {
			t.Fatalf("folder of %s: %v", want, err)
		}
	}
	list, err := cl.ListProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{}
	for _, p := range list {
		if p.AccountDir != "" {
			dirs[p.Provider] = p.AccountDir
		}
	}
	if len(dirs) != 2 || dirs["claude-work"] != "~/.claude-work" || dirs["claude-work-2"] != "~/.claude-work-2" {
		t.Errorf("accounts = %v", dirs)
	}
}
