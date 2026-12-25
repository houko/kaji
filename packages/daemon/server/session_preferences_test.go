//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHostSessionPreferences(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	opts := Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"}
	ctx := t.Context()
	start := func() *Daemon {
		d, err := Start(opts)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	connect := func(d *Daemon, h client.EventHandlers) *client.Client {
		cl := client.New(client.Options{URL: d.WSURL()}, h)
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		return cl
	}
	const private = "secret-in-an-ordinary-environment-variable"
	func() {
		d := start()
		defer d.Close()
		a := connect(d, client.EventHandlers{})
		defer a.Close()
		updates := make(chan protocol.SessionPreferences, 8)
		b := connect(d, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
			var prefs protocol.SessionPreferences
			if sm.Type == protocol.MsgSessionPreferencesEvent && json.Unmarshal(sm.Data, &prefs) == nil {
				updates <- prefs
			}
		}})
		defer b.Close()
		model := "model-a"
		one, err := a.UpdateSessionPreferences(ctx, protocol.SessionPreferenceChange{Provider: "codex", Model: &model, Thinking: "high"})
		if err != nil || one.Revision != 1 {
			t.Fatalf("first write: %+v, %v", one, err)
		}
		select {
		case ev := <-updates:
			if ev.ProviderPreferences["codex"].Model != model {
				t.Fatalf("second client got %+v", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no preferences event")
		}
		results := make(chan error, 2)
		go func() {
			_, err := a.UpdateSessionPreferences(ctx, protocol.SessionPreferenceChange{WorktreeByProject: map[string]bool{"/repo": true}})
			results <- err
		}()
		go func() {
			_, err := b.UpdateSessionPreferences(ctx, protocol.SessionPreferenceChange{Provider: "claude", Mode: "plan"})
			results <- err
		}()
		for range 2 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		cfg, err := a.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Providers = map[string]protocol.ProviderUserConf{"codex": {Env: map[string]string{"NONSTANDARD": private}}}
		cfg.CustomACP = []protocol.CustomACPProviderConfig{{ID: "extra", Command: "extra", Env: map[string]string{"FOO": private}}}
		cfg.TerminalProfiles = []protocol.TerminalProfile{{ID: "profile", Env: map[string]string{"BAR": private}}}
		assertPublic := func(val protocol.DaemonConfig, err error) {
			t.Helper()
			raw, e := json.Marshal(val)
			if err != nil || e != nil || bytes.Contains(raw, []byte(private)) {
				t.Fatalf("unsafe config response: %v, %v", err, e)
			}
		}
		assertPublic(a.SetDaemonConfig(ctx, cfg))
		assertPublic(b.GetDaemonConfig(ctx))
		assertPublic(b.ReloadDaemonConfig(ctx))
		roundTrip, err := b.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		roundTrip.DefaultModel = "other"
		assertPublic(b.SetDaemonConfig(ctx, roundTrip))
	}()
	d := start()
	defer d.Close()
	cl := connect(d, client.EventHandlers{})
	defer cl.Close()
	got, err := cl.SessionPreferences(ctx)
	if err != nil || got.Revision != 3 || !got.WorktreeByProject["/repo"] || got.Provider != "claude" || got.ProviderPreferences["codex"].ThinkingByModel["model-a"] != "high" || got.ProviderPreferences["claude"].Mode != "plan" {
		t.Fatalf("preferences after restart: %+v %v", got, err)
	}
	cfg := d.cfgMgr.Config()
	if cfg.Providers["codex"].Env["NONSTANDARD"] != private || cfg.CustomACP[0].Env["FOO"] != private || cfg.TerminalProfiles[0].Env["BAR"] != private {
		t.Fatal("settings round trip lost a host environment")
	}
	empty := ""
	got, err = cl.UpdateSessionPreferences(ctx, protocol.SessionPreferenceChange{Provider: "codex", Model: &empty})
	if err != nil || got.ProviderPreferences["codex"].Model != "" {
		t.Fatal("could not reset to CLI model")
	}
}
