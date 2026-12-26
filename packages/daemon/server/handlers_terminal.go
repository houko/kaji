//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/terminal"
	"github.com/yldm-ai/kaji/packages/daemon/terminal/agenthooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// terminalActivityPath is where agent hooks report terminal activity (Paseo's /api/terminal-activity).
const terminalActivityPath = "/api/terminal-activity"

// setupTerminalActivity gives new terminals the activity endpoint and CLI their agent hooks report through, turns activity transitions into attention events, and installs the agent hooks when the setting is on.
func (d *Daemon) setupTerminalActivity() {
	_, port, err := net.SplitHostPort(d.listenAddr)
	if err == nil {
		d.terminals.SetActivityEndpoint("http://"+net.JoinHostPort("127.0.0.1", port)+terminalActivityPath, d.hookCLI())
	}
	d.terminals.SetActivityListener(d.onTerminalActivity)
	if d.cfgMgr.Config().EnableTerminalAgentHooks {
		go applyTerminalAgentHooks(true)
	}
}

// hookCLI returns the kaji CLI agent hooks run: the one that started this daemon, whatever its file is called (releases call it kaji-cli), else the one on PATH.
func (d *Daemon) hookCLI() string {
	if exe := cmp.Or(d.opts.WorkerBinary, resolvePTYWorkerBinary()); exe != "" {
		return exe
	}
	for _, name := range []string{"kaji", "kaji-cli"} {
		if p, err := exec.LookPath(name); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
			return p
		}
	}
	return ""
}

// applyTerminalAgentHooks installs Kaji's hooks into the sessions' configs when enabled and removes them when disabled. Installing edits the user's real session configs, so it is opt-in (EnableTerminalAgentHooks); a failure leaves terminals working without activity.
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

// onTerminalActivity raises terminal attention when a terminal's session finishes a turn or waits for input, through the same audience and push plan as hook-reported attention.
func (d *Daemon) onTerminalActivity(info protocol.TerminalInfo, previous *protocol.TerminalActivity) {
	if info.Activity == nil || info.Activity.AttentionReason == "" {
		if previous != nil && previous.AttentionReason != "" {
			d.retireTerminalPush(info.ID)
		}
		return
	}
	if previous != nil && previous.AttentionReason == info.Activity.AttentionReason {
		return
	}
	d.dispatchTerminalAttention(info, info.Activity.AttentionReason)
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

// handleTerminalSessionRPC serves terminal rename, scripted input, focus and what terminals run.
func (d *Daemon) handleTerminalSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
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
		d.sendSessionReply(client, protocol.MsgTerminalInputResp, sm.RequestID, struct {
			Bytes int `json:"bytes"`
		}{Bytes: len(req.Data)}, err)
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
		d.sendSessionReply(client, protocol.MsgTerminalFocusResp, sm.RequestID, rawJSONBool(rawJSONClearedTrue, rawJSONClearedFalse, cleared), err)
		return true

	case protocol.MsgTerminalRunningReq:
		var req protocol.TerminalRunningRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgTerminalRunningResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgTerminalRunningResp, sm.RequestID, protocol.TerminalRunningResult{Running: d.terminals.Running(ctx, req.TerminalIDs)}, nil)
		return true
	}
	return false
}

// setTerminalCwd starts a terminal without a directory of its own in its workspace's.
func (d *Daemon) setTerminalCwd(req *protocol.CreateTerminalRequest) error {
	if req.Cwd != "" || req.WorkspaceID == "" {
		return nil
	}
	ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("workspace not found: %s", req.WorkspaceID)
	}
	req.Cwd = ws.Cwd
	return nil
}
