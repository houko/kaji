//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestMuteSilencesInAppNotifications checks the in-app side of mute: a muted workspace or session finishes and fails without telling the present client to notify, its prompts still go out marked muted, and a mute whose end passed clears itself on the next check.
func TestMuteSilencesInAppNotifications(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	events := make(chan protocol.SessionAttentionEvent, 16)
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "mute"}, client.EventHandlers{
		OnSessionAttention: func(ev protocol.SessionAttentionEvent) { events <- ev },
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	// Present but looking at another session, so a finish would normally notify this client.
	if err := cl.SendClientHeartbeat(ctx, protocol.ClientHeartbeat{DeviceType: "desktop", AppVisible: true, LastActivityAt: time.Now().UTC(), FocusedSessionID: "elsewhere"}); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Mute", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Summarize this workspace"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID, sessionID := res.Workspace.ID, res.Session.ID
	next := func() protocol.SessionAttentionEvent {
		t.Helper()
		select {
		case ev := <-events:
			return ev
		case <-ctx.Done():
			t.Fatal("timed out waiting for session_attention_required")
		}
		return protocol.SessionAttentionEvent{}
	}
	if first := next(); !first.ShouldNotify || first.Muted {
		t.Fatalf("unmuted finish: %+v", first)
	}
	snap, err := cl.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := func(reason string) protocol.SessionAttentionEvent {
		t.Helper()
		d.dispatchSessionAttention(session.AttentionSignal{Session: snap, Reason: reason})
		return next()
	}

	ws, err := cl.SetWorkspaceMute(ctx, protocol.WorkspaceMuteRequest{WorkspaceID: wsID, Muted: true})
	if err != nil || !ws.IsMuted(time.Now()) || ws.MutedUntil != nil {
		t.Fatalf("indefinite mute: %+v %v", ws, err)
	}
	for _, reason := range []string{protocol.AttentionFinished, protocol.AttentionError} {
		if ev := dispatch(reason); ev.ShouldNotify || !ev.Muted {
			t.Fatalf("muted %s notified: %+v", reason, ev)
		}
	}
	// A prompt still reaches the client, marked muted, so its MutedAllowUrgent preference decides.
	if ev := dispatch(protocol.AttentionPermission); !ev.ShouldNotify || !ev.Muted {
		t.Fatalf("muted prompt: %+v", ev)
	}
	// Mute is not snooze: the workspace stays where it is.
	if stored, _, _ := d.store.GetWorkspace(wsID); stored.SnoozedUntil != nil {
		t.Fatal("muting snoozed the workspace")
	}

	// A timed mute ends by itself and clears on the next check.
	soon := time.Now().Add(200 * time.Millisecond)
	if _, err := cl.SetWorkspaceMute(ctx, protocol.WorkspaceMuteRequest{WorkspaceID: wsID, Muted: true, Until: &soon}); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	if _, err := cl.SetWorkspaceMute(ctx, protocol.WorkspaceMuteRequest{WorkspaceID: wsID, Muted: true, Until: &past}); err == nil {
		t.Fatal("a mute ending in the past must be rejected")
	}
	time.Sleep(300 * time.Millisecond)
	if ev := dispatch(protocol.AttentionFinished); !ev.ShouldNotify || ev.Muted {
		t.Fatalf("finish after the mute ended: %+v", ev)
	}
	if stored, _, _ := d.store.GetWorkspace(wsID); stored.Muted || stored.MutedUntil != nil {
		t.Fatalf("expired mute not cleared: %+v", stored)
	}

	// Muting one session silences it while its workspace keeps notifying.
	a, err := cl.SetSessionMute(ctx, protocol.SessionMuteRequest{SessionID: sessionID, Muted: true})
	if err != nil || !a.IsMuted(time.Now()) {
		t.Fatalf("session mute: %+v %v", a, err)
	}
	if ev := dispatch(protocol.AttentionFinished); ev.ShouldNotify || !ev.Muted {
		t.Fatalf("muted session notified: %+v", ev)
	}
	if a, err = cl.SetSessionMute(ctx, protocol.SessionMuteRequest{SessionID: sessionID, Muted: false}); err != nil || a.Muted {
		t.Fatalf("session unmute: %+v %v", a, err)
	}
	if ev := dispatch(protocol.AttentionFinished); !ev.ShouldNotify || ev.Muted {
		t.Fatalf("unmuted session: %+v", ev)
	}
}

// TestMuteSuppressesPushAndBodies checks the push side: a muted workspace's finish sends no push, its prompt does until the device turns MutedAllowUrgent off, and a finish push is titled "<workspace> · <session>" with the workspace status or the reply's first sentence as its body.
func TestMuteSuppressesPushAndBodies(t *testing.T) {
	var mu sync.Mutex
	var pushes []map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		pushes = append(pushes, body)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hook.Close()
	take := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		out := pushes
		pushes = nil
		return out
	}

	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// No heartbeat: nobody is present, so attention goes out as pushes.
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	prefs := protocol.DefaultNotificationPreferences()
	prefs.Events.SessionFinished = true
	register := func() {
		t.Helper()
		if _, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: "hook-1", Platform: "webhook", EndpointURL: hook.URL, Preferences: &prefs}); err != nil {
			t.Fatal(err)
		}
	}
	register()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Payments API", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Fix refunds"}, InitialPrompt: "Summarize this workspace"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID, sessionID := res.Workspace.ID, res.Session.ID
	if _, err := cl.WaitForFinish(ctx, sessionID, 15000); err != nil {
		t.Fatal(err)
	}
	snap, err := cl.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	settle := func() []map[string]any {
		d.attnDispatch.Wait()
		return take()
	}
	dispatch := func(reason string) []map[string]any {
		d.dispatchSessionAttention(session.AttentionSignal{Session: snap, Reason: reason})
		return settle()
	}
	// The first turn's own finish push goes out on its own goroutine; wait for it so it does not count below.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if len(settle()) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no push for the first finish")
		}
	}

	// The finish push names the workspace and the session and says the reply's first sentence.
	got := dispatch(protocol.AttentionFinished)
	if len(got) != 1 || got[0]["title"] != "Payments API · Fix refunds" {
		t.Fatalf("finish push: %+v", got)
	}
	if body, _ := got[0]["body"].(string); body == "" || utf8.RuneCountInString(body) > protocol.FinishedNotificationBodyRunes {
		t.Fatalf("finish push body: %q", body)
	}
	// A status the session wrote since the turn started becomes the body.
	status := "Refund retries reproduced; testing the idempotency key fix"
	if _, err := d.setWorkspaceStatus(protocol.WorkspaceStatusRequest{WorkspaceID: wsID, Comment: &status}); err != nil {
		t.Fatal(err)
	}
	if got := dispatch(protocol.AttentionFinished); len(got) != 1 || got[0]["body"] != status {
		t.Fatalf("status body: %+v", got)
	}

	if _, err := d.setWorkspaceMute(protocol.WorkspaceMuteRequest{WorkspaceID: wsID, Muted: true}); err != nil {
		t.Fatal(err)
	}
	if got := dispatch(protocol.AttentionFinished); len(got) != 0 {
		t.Fatalf("muted finish pushed: %+v", got)
	}
	if got := dispatch(protocol.AttentionError); len(got) != 0 {
		t.Fatalf("muted error pushed: %+v", got)
	}
	if got := dispatch(protocol.AttentionPermission); len(got) != 1 {
		t.Fatalf("muted prompt with MutedAllowUrgent on: %+v", got)
	}
	prefs.MutedAllowUrgent = false
	register()
	if got := dispatch(protocol.AttentionPermission); len(got) != 0 {
		t.Fatalf("muted prompt with MutedAllowUrgent off: %+v", got)
	}
}

// TestEditWorkspaceLabelsByName checks the daemon path sessions (set_workspace_labels), plugins and the CLI share: names are trimmed, lowercased and de-duplicated, an existing label matches whatever its case, and a new name creates one label with an unused palette colour.
func TestEditWorkspaceLabelsByName(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ws, err := d.store.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Labels", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	backend, err := d.store.SaveLabel(protocol.WorkspaceLabel{ID: "lbl-backend", Name: "Backend", Color: "violet"})
	if err != nil {
		t.Fatal(err)
	}
	ops := daemonOps{d: d}

	res, err := ops.EditWorkspaceLabels(protocol.WorkspaceLabelsEditRequest{WorkspaceID: ws.ID, Add: []string{" Backend ", "urgent", "URGENT", "Needs   Review"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Labels, []string{"Backend", "urgent", "needs review"}) {
		t.Fatalf("labels: %v", res.Labels)
	}
	if len(res.Created) != 2 || res.Created[0].Name != "urgent" || res.Created[0].Color != "sky" || res.Created[1].Color != "emerald" {
		t.Fatalf("created: %+v", res.Created)
	}
	if res.Workspace.LabelIDs[0] != backend.ID {
		t.Fatalf("existing label not reused: %v", res.Workspace.LabelIDs)
	}
	// Adding again creates nothing; removing matches any case.
	res, err = ops.EditWorkspaceLabels(protocol.WorkspaceLabelsEditRequest{WorkspaceID: ws.ID, Add: []string{"Urgent"}, Remove: []string{"BACKEND"}})
	if err != nil || len(res.Created) != 0 || !slices.Equal(res.Labels, []string{"urgent", "needs review"}) {
		t.Fatalf("second edit: %+v %v", res, err)
	}
	all, err := d.store.ListLabels()
	if err != nil || len(all) != 3 {
		t.Fatalf("labels in store: %+v %v", all, err)
	}
	if stored, _, _ := d.store.GetWorkspace(ws.ID); len(stored.LabelIDs) != 2 {
		t.Fatalf("stored label IDs: %v", stored.LabelIDs)
	}
	for _, bad := range []protocol.WorkspaceLabelsEditRequest{
		{WorkspaceID: ws.ID},
		{WorkspaceID: ws.ID, Add: []string{"  "}},
		{WorkspaceID: ws.ID, Add: []string{strings.Repeat("x", protocol.MaxLabelNameRunes+1)}},
		{WorkspaceID: ws.ID, Add: []string{"a"}, Remove: []string{"A"}},
		{WorkspaceID: "missing", Add: []string{"a"}},
	} {
		if _, err := ops.EditWorkspaceLabels(bad); err == nil {
			t.Errorf("expected an error for %+v", bad)
		}
	}
	// The plugin host takes the same path.
	if res, err := (pluginHost{d: d}).PluginSetWorkspaceLabels(protocol.WorkspaceLabelsEditRequest{WorkspaceID: ws.ID, Add: []string{"Deploy"}}); err != nil || !slices.Contains(res.Labels, "deploy") {
		t.Fatalf("plugin labels: %+v %v", res, err)
	}
}

func TestSetWorkspaceColor(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ws, err := d.store.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Tint", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.setWorkspaceColor(protocol.WorkspaceColorRequest{WorkspaceID: ws.ID, Color: " Emerald "}); err != nil || got.Color != "emerald" {
		t.Fatalf("set color: %+v %v", got, err)
	}
	if _, err := d.setWorkspaceColor(protocol.WorkspaceColorRequest{WorkspaceID: ws.ID, Color: "#ff0000"}); err == nil {
		t.Fatal("a free hex colour must be rejected")
	}
	if got, err := d.setWorkspaceColor(protocol.WorkspaceColorRequest{WorkspaceID: ws.ID}); err != nil || got.Color != "" {
		t.Fatalf("clear color: %+v %v", got, err)
	}
}
