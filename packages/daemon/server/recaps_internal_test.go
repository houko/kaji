//go:build !js

package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReturnedTo(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	hb := func(visible bool, at time.Duration, focused, split string) *protocol.ClientHeartbeat {
		return &protocol.ClientHeartbeat{AppVisible: visible, LastActivityAt: now.Add(at), FocusedSessionID: focused, SplitSessionID: split}
	}
	for _, tc := range []struct {
		name       string
		prev, next *protocol.ClientHeartbeat
		want       []string
	}{
		{"a new client", nil, hb(true, 0, "a", "b"), []string{"a", "b"}},
		{"nothing changes", hb(true, 0, "a", ""), hb(true, time.Minute, "a", ""), nil},
		{"another session", hb(true, 0, "a", ""), hb(true, 0, "b", ""), []string{"b"}},
		{"a session moves to the split pane", hb(true, 0, "a", ""), hb(true, 0, "b", "a"), []string{"b"}},
		{"the app comes back", hb(false, 0, "a", ""), hb(true, time.Minute, "a", ""), []string{"a"}},
		{"the user comes back", hb(true, 0, "a", ""), hb(true, time.Hour, "a", ""), []string{"a"}},
		{"the app is hidden", nil, hb(false, 0, "a", ""), nil},
	} {
		if got := returnedTo(tc.prev, tc.next); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestComingBackToASessionWritesItsRecap(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{metadataFakeProvider{}}, RecapIdle: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	setSkip := func(skip bool) {
		t.Helper()
		if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
			c.MetadataGeneration.Providers = []protocol.MetadataGenerationProvider{{Provider: "fakemeta"}}
			c.MetadataGeneration.SkipRecaps = skip
		}); err != nil {
			t.Fatal(err)
		}
	}
	setSkip(true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "fakemeta"}, InitialPrompt: "add a greeting"})
	if err != nil || resp.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	id := resp.Session.ID
	if _, err := cl.WaitForFinish(ctx, id, 20000); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: "and a farewell"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, id, 20000); err != nil {
		t.Fatal(err)
	}
	look := func(sessionID string) {
		t.Helper()
		if err := cl.SendClientHeartbeat(ctx, protocol.ClientHeartbeat{DeviceType: "desktop", AppVisible: true, LastActivityAt: time.Now().UTC(), FocusedSessionID: sessionID}); err != nil {
			t.Fatal(err)
		}
	}
	recap := func() string {
		snap, _ := d.sessions.Get(id)
		if r := snap.CurrentRecap(); r != nil {
			return r.Text
		}
		return ""
	}
	look(id)
	time.Sleep(200 * time.Millisecond)
	if got := recap(); got != "" {
		t.Fatalf("recaps are off, got %q", got)
	}
	setSkip(false)
	look("")
	look(id)
	for recap() == "" {
		if ctx.Err() != nil {
			t.Fatal("no recap")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := recap(); got != "I added the greeting and the farewell." {
		t.Fatalf("recap = %q", got)
	}
	if snap, _ := d.sessions.Get(id); snap.Recap.Ask != "A greeting for the demo app" {
		t.Fatalf("the request in the recap = %q", snap.Recap.Ask)
	}
}
