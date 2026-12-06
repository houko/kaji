//go:build !js

package main

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/packages/protocol"
)

func TestKajiDaemonUpdateIdleGateVisualAcceptance(t *testing.T) {
	ui, d, app := startKeepAwakeApp(t, 1280, 900)
	ui.WaitFor("id:home-surface", 3*time.Second)
	cl := dialTestDaemon(t, d)
	// A demo host name keeps the build machine's name out of the screenshots.
	ui.Post(func() {
		info := app.ServerInfo.GetUntracked()
		info.Hostname = "studio"
		app.ServerInfo.Set(info)
	})

	// A running agent (the demo provider waits at its permission prompt) keeps the daemon busy.
	dir, err := os.MkdirTemp("/tmp", "update-gate-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:           dir,
		Title:         "Overnight refactor",
		InitialAgent:  &protocol.AgentConfig{Provider: "demo", Title: "Migrate storage layer"},
		InitialPrompt: "Run shell verification with permission",
	})
	if err != nil || res.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	var busy atomic.Bool
	ui.WaitUntil(10*time.Second, func() bool {
		ui.Post(func() { busy.Store(app.LocalDaemonBusy()) })
		return busy.Load()
	})

	// The permission toast would cover the notice and the settings rows in the screenshots; the agent keeps waiting at its prompt.
	ui.Post(func() { app.Toasts.Dismiss(protocol.AgentNotificationID(res.Agent.ID)) })

	// The app found its managed daemon at an older version: the update waits for the running agent.
	ui.Post(func() {
		app.Lifecycle.Updates.Current.Set(state.DaemonUpdate{From: "1.2.0", To: "1.3.0", Phase: state.UpdateWaiting})
	})
	openNotices(ui, "daemon-update-notice")
	ui.WaitFor("text:Daemon update ready (v1.2.0 → v1.3.0)", 3*time.Second)
	ui.WaitFor("text:Waiting for 1 running agent", 5*time.Second)
	ui.Settle()
	ui.Screenshot("daemon-update-waiting")

	// Restart now names the work it would stop and asks first; cancel keeps the agent running.
	ui.Press("id:daemon-update-restart-now")
	ui.WaitFor("id:daemon-update-confirm", 3*time.Second)
	ui.WaitFor("text:Restart the daemon now?", 3*time.Second)
	ui.WaitUntil(3*time.Second, func() bool {
		for _, s := range ui.Texts() {
			if strings.Contains(s, "Restarting now stops this work:") && strings.Contains(s, "• Migrate storage layer") {
				return true
			}
		}
		return false
	})
	ui.Settle()
	ui.Screenshot("daemon-update-confirm")
	ui.Press("id:daemon-update-confirm-cancel")
	ui.WaitForGone("id:daemon-update-confirm", 3*time.Second)
	var phase atomic.Value
	ui.Post(func() { phase.Store(app.Lifecycle.Updates.Current.Get().Phase) })
	ui.Settle()
	if phase.Load() != state.UpdateWaiting {
		t.Fatalf("update phase after cancel = %v", phase.Load())
	}
	getCtx, getCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer getCancel()
	if ag, err := cl.GetAgent(getCtx, res.Agent.ID); err != nil || ag.Status != protocol.AgentStatusRunning {
		t.Fatalf("agent after cancel: %s, %v", ag.Status, err)
	}

	// Settings > General names the work that holds the restart and offers the daily cap.
	ui.Press("id:nav-settings")
	ui.WaitFor("id:screen-settings", 3*time.Second)
	ui.Press("id:settings-nav-daemon")
	ui.WaitFor("id:settings-daemon-running-work", 3*time.Second)
	ui.WaitFor("id:settings-daemon-update-restarts", 3*time.Second)
	ui.ScrollIntoView("id:settings-daemon-update-restarts-row")
	ui.Settle()
	ui.Screenshot("daemon-update-settings")

	// A rollback replaces the notice with the failure and the log.
	ui.Post(func() {
		app.Lifecycle.Updates.Current.Set(state.DaemonUpdate{From: "1.2.0", To: "1.3.0", Phase: state.UpdateRolledBack, LogPath: "/var/kaji/daemon.log"})
	})
	openNotices(ui, "daemon-update-notice")
	ui.WaitFor("text:Update failed, rolled back to v1.2.0", 3*time.Second)
	ui.WaitFor("text:Log: /var/kaji/daemon.log", 3*time.Second)
	ui.Settle()
	ui.Screenshot("daemon-update-rolled-back")
	ui.Press("id:daemon-update-dismiss")
	ui.WaitForGone("id:daemon-update-notice", 3*time.Second)
}

// TestKajiUpdateChannel checks that Settings > General opts a copy that reads an appcast (Sparkle here) into beta releases through the updater's release channel and back to stable ones.
func TestKajiUpdateChannel(t *testing.T) {
	if !headless() {
		t.Skip("pins the updater's state")
	}
	app, _, _ := startApprovalsTestApp(t, nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterSelf, AutomaticChecks: true, NativePreferences: true}))
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-general")
	app.WaitFor("id:settings-update-channel >> text:Stable", 3*time.Second)
	app.Press("id:settings-update-channel")
	app.Press("id:settings-update-channel-1")
	app.WaitFor("id:settings-update-channel >> text:Beta", 3*time.Second)
	app.Press("id:settings-update-channel")
	app.Press("id:settings-update-channel-0")
	app.WaitFor("id:settings-update-channel >> text:Stable", 3*time.Second)
}

// TestKajiUpdateChannelNeedsAnAppcast checks that a Mac App Store copy, which offers its store page but reads no appcast, keeps the update mode and disables the release channel.
func TestKajiUpdateChannelNeedsAnAppcast(t *testing.T) {
	if !headless() {
		t.Skip("pins the updater's state")
	}
	app, _, _ := startApprovalsTestApp(t, nsgotest.UpdaterState(core.UpdaterState{Managed: core.UpdaterPage, AutomaticChecks: true}), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-general")
	app.WaitFor("id:settings-update-channel", 3*time.Second)
	if !app.Enabled("id:settings-update-mode") {
		t.Fatal("the update mode is disabled for a copy that offers its release page")
	}
	if app.Enabled("id:settings-update-channel") {
		t.Fatal("the release channel is enabled for a copy that reads no appcast")
	}
}
