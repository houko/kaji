//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yldm/kaji/pkg/daemon/terminal"
	"github.com/yldm/kaji/pkg/daemon/terminal/agenthooks"
	"github.com/yldm/kaji/pkg/protocol"
)

// terminalActivityPath is where agent hooks report terminal activity (Paseo's /api/terminal-activity).
const terminalActivityPath = "/api/terminal-activity"

// setupTerminalActivity gives new terminals the activity endpoint and CLI their agent hooks report through, turns activity transitions into attention events, and installs the agent hooks when the setting is on.
func (d *Daemon) setupTerminalActivity() {
	_, port, err := net.SplitHostPort(d.listenAddr)
	if err == nil {
		d.terminals.SetActivityEndpoint("http://"+net.JoinHostPort("127.0.0.1", port)+terminalActivityPath, resolveKajiHookCLI())
	}
	d.terminals.SetActivityListener(d.onTerminalActivity)
	if d.cfgMgr.Config().EnableTerminalAgentHooks {
		go applyTerminalAgentHooks(true)
	}
}

// resolveKajiHookCLI returns the kaji CLI agent hooks run: this executable when it is the CLI, else kaji on PATH.
func resolveKajiHookCLI() string {
	if exe, err := os.Executable(); err == nil {
		base := filepath.Base(exe)
		if base == "kaji" || base == "kaji.exe" {
			return exe
		}
	}
	if p, err := exec.LookPath("kaji"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	return ""
}

// applyTerminalAgentHooks installs Kaji's hooks into the agents' configs when enabled and removes them when disabled. Installing edits the user's real agent configs, so it is opt-in (EnableTerminalAgentHooks); a failure leaves terminals working without activity.
func applyTerminalAgentHooks(enabled bool) {
	var err error
	if enabled {
		err = agenthooks.InstallAll(agenthooks.Options{})
	} else {
		err = agenthooks.UninstallAll(agenthooks.Options{})
	}
	if err != nil {
		log.Printf("terminal agent hooks: %v", err)
	}
}

// onTerminalActivity broadcasts terminal_attention_required when a terminal's agent finishes a turn or waits for input, and pushes it to devices when no client is connected to show it.
func (d *Daemon) onTerminalActivity(info protocol.TerminalInfo, previous *protocol.TerminalActivity) {
	if info.Activity == nil || info.Activity.AttentionReason == "" {
		return
	}
	if previous != nil && previous.AttentionReason == info.Activity.AttentionReason {
		return
	}
	ev := protocol.TerminalAttentionEvent{
		TerminalID:  info.ID,
		WorkspaceID: info.WorkspaceID,
		Cwd:         info.Cwd,
		Reason:      info.Activity.AttentionReason,
		Title:       "Terminal finished",
		Body:        info.Title,
	}
	if ev.Reason == protocol.TerminalAttentionNeedsInput {
		ev.Title = "Terminal needs input"
	}
	d.broadcastSessionEvent(protocol.MsgTerminalAttentionEvent, ev)

	d.mu.RLock()
	connected := len(d.clients)
	d.mu.RUnlock()
	if connected == 0 && d.hub != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = d.hub.SendPushNotification(ctx, ev.Title, ev.Body, map[string]any{
				"terminalId":  ev.TerminalID,
				"workspaceId": ev.WorkspaceID,
				"cwd":         ev.Cwd,
				"reason":      ev.Reason,
			})
		}()
	}
}

// handleTerminalActivity takes activity reports from `kaji hooks`: loopback only and gated by each terminal's activity token, so it skips daemon password auth as Paseo's does.
func (d *Daemon) handleTerminalActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var report protocol.TerminalActivityReport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&report); err != nil || report.TerminalID == "" || report.Token == "" {
		http.Error(w, "invalid terminal activity report", http.StatusBadRequest)
		return
	}
	if err := d.terminals.ReportActivity(report.TerminalID, report.Token, report.State); err != nil {
		if errors.Is(err, terminal.ErrActivityForbidden) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleTerminalSessionRPC serves terminal rename, scripted input and focus.
func (d *Daemon) handleTerminalSessionRPC(_ context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgTerminalRenameReq:
		var req protocol.TerminalRenameRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgTerminalRenameResp, sm.RequestID, nil, err)
			return true
		}
		info, err := d.terminals.Rename(req.TerminalID, req.Title)
		d.sendSessionReply(client, protocol.MsgTerminalRenameResp, sm.RequestID, info, err)
		return true

	case protocol.MsgTerminalInputReq:
		var req protocol.TerminalInputRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgTerminalInputResp, sm.RequestID, nil, err)
			return true
		}
		err := d.terminals.WriteInput(req.TerminalID, []byte(req.Data))
		d.sendSessionReply(client, protocol.MsgTerminalInputResp, sm.RequestID, map[string]int{"bytes": len(req.Data)}, err)
		return true

	case protocol.MsgTerminalFocusReq:
		var req struct {
			TerminalID string `json:"terminalId"`
		}
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgTerminalFocusResp, sm.RequestID, nil, err)
			return true
		}
		cleared, err := d.terminals.ClearAttention(req.TerminalID)
		d.sendSessionReply(client, protocol.MsgTerminalFocusResp, sm.RequestID, map[string]bool{"cleared": cleared}, err)
		return true
	}
	return false
}
