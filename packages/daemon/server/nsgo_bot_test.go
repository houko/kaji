//go:build !js

package server_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers/nsgobottest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// An NSGo Bot has one conversation, the user's, so adding and checking it must leave no message there, and neither may the titles Kaji makes for a chat.
func TestNSGoBotFromTheCatalog(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	bot := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, _ string) {
		b.Say(turn, "s1", "Hello to you too.")
		b.Finish(turn, "")
	})
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	const id = protocol.NSGoBotProviderID
	cfg, err := cl.AddACPCatalogEntry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	conf := cfg.Providers[id]
	if conf.Extends != id || conf.Label != "NSGo Bot" || len(conf.Command) != 0 {
		t.Fatalf("config of the added bot = %+v", conf)
	}
	if v, err := cl.VerifyProvider(ctx, id, ""); err != nil || v.Reason != protocol.VerifyUnavailable {
		t.Fatalf("verify a bot without a connection = %+v, %v", v, err)
	}
	conf.Options = map[string]any{protocol.NSGoBotOptionAddress: bot.Host}
	conf.Env = map[string]string{protocol.NSGoBotAccessEnv: bot.Access()}
	cfg.Providers[id] = conf
	if cfg, err = cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), "fingerprint") {
		t.Fatal("the daemon sent the access code back to a client")
	}
	// The next save has no access code, as the client never sees it.
	if _, err = cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	snap, err := cl.RefreshProvider(ctx, id)
	if err != nil || snap.Status != protocol.ProviderStatusReady || len(snap.Models) != 1 || snap.Models[0].ID != "studio-large" {
		t.Fatalf("refresh = %+v, %v", snap, err)
	}
	if v, err := cl.VerifyProvider(ctx, id, ""); err != nil || !v.Connected {
		t.Fatalf("verify = %+v, %v", v, err)
	}
	if got := bot.Prompts(); len(got) != 0 {
		t.Fatalf("setting the bot up sent it %q", got)
	}

	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	session, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: id}, Prompt: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	for {
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: session.ID})
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(page); strings.Contains(string(raw), "Hello to you too.") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Titles are made in the background once a chat has a message.
	time.Sleep(time.Second)
	if got := bot.Prompts(); len(got) != 1 || got[0] != "Hello" {
		t.Fatalf("the bot got %q, want only the user's message", got)
	}
}
