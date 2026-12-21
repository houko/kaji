//go:build !js

package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioProfileRoundTrip(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	events := make(chan protocol.StudioProfile, 4)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		var p protocol.StudioProfile
		if sm.Type == protocol.MsgStudioProfileEvent && json.Unmarshal(sm.Data, &p) == nil {
			events <- p
		}
	}})
	ctx := t.Context()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	op, err := cl.StudioOperations(ctx)
	if err != nil || op.Profile.Revision != 0 || op.Profile.Kind != protocol.StudioKindGame {
		t.Fatalf("fresh profile %+v %v", op.Profile, err)
	}
	p := op.Profile
	p.Kind, p.Language, p.Floors = protocol.StudioKindContent, "ja", 2
	saved, err := cl.SetStudioProfile(ctx, p)
	if err != nil || saved.Revision != 1 || saved.Kind != protocol.StudioKindContent {
		t.Fatalf("saved %+v %v", saved, err)
	}
	select {
	case ev := <-events:
		if ev.Revision != 1 || ev.Floors != 2 || ev.Language != "ja" {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("profile change was not announced")
	}
	if _, err := cl.SetStudioProfile(ctx, p); err == nil {
		t.Fatal("stale revision accepted")
	}
	op, err = cl.StudioOperations(ctx)
	if err != nil || op.Profile.Revision != 1 || op.Profile.Floors != 2 {
		t.Fatalf("reloaded %+v %v", op.Profile, err)
	}
}

// TestStudioProfileEventReachesStudioReaders proves the profile broadcast follows the Studio read requirement: a paired device with workspace.read hears the change, one without it does not, and neither may write the profile.
func TestStudioProfileEventReachesStudioReaders(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "pw")
	d := startTestDaemon(t, home)
	ctx := t.Context()
	owner, err := dialAs(t, d, "pw", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	listen := func(label string, perms []protocol.DaemonPermission) (*client.Client, chan protocol.StudioProfile) {
		t.Helper()
		inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Label: label, Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		events := make(chan protocol.StudioProfile, 4)
		cl, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
			var p protocol.StudioProfile
			if sm.Type == protocol.MsgStudioProfileEvent && json.Unmarshal(sm.Data, &p) == nil {
				events <- p
			}
		}})
		if err != nil {
			t.Fatalf("%s invitation rejected: %v", label, err)
		}
		return cl, events
	}
	reader, readerEvents := listen("Studio reader", []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead})
	_, outsiderEvents := listen("Daemon reader", []protocol.DaemonPermission{protocol.PermDaemonRead})

	op, err := reader.StudioOperations(ctx)
	if err != nil {
		t.Fatalf("workspace.read must load Studio and its profile: %v", err)
	}
	p := op.Profile
	p.Kind, p.Floors = protocol.StudioKindAgency, 3
	if _, err := reader.SetStudioProfile(ctx, p); err == nil {
		t.Fatal("a session without daemon.manage changed the Studio profile")
	}
	saved, err := owner.SetStudioProfile(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-readerEvents:
		if ev.Revision != saved.Revision || ev.Kind != protocol.StudioKindAgency || ev.Floors != 3 {
			t.Fatalf("reader event %+v, want %+v", ev, saved)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a workspace.read session never heard the profile change")
	}
	// The reader's event proves the broadcast went out; give the outsider's queue the same window before asserting silence.
	select {
	case ev := <-outsiderEvents:
		t.Fatalf("a session without workspace.read received the profile change: %+v", ev)
	case <-time.After(500 * time.Millisecond):
	}
}
