//go:build !js

package session

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// readOnlyInstructions tell an agent what a side chat held to reading may do, so that it does not try and fail.
	readOnlyInstructions = "This side chat only reads: you cannot change files or run commands that could change anything. When an answer needs such a change, describe it and say that the user can allow changes with the switch of this side chat."
	readOnlyRefusal      = "This side chat only reads, so this was not run. Do not try it another way: answer from what you can read, or say that the user can allow changes with the switch of this side chat."
)

// readOnlyDecision settles what a session held to reading asks permission for. A call that may change something is refused, and one that only reads goes on without the user where mode would not have asked either, as do commands known to change nothing. Whatever else reads is left to the usual course (done is false).
func readOnlyDecision(req protocol.SessionPermissionRequest, mode, cwd string) (resp protocol.PermissionResponseRequest, done bool) {
	resp = protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionAllowOnce}
	if strings.HasPrefix(req.ToolName, "mcp__"+KajiMCPServerName+"__") {
		// Kaji's own server knows which of its tools read.
		return resp, true
	}
	kind, reads := autoreview.Reads(req, cwd)
	if !reads {
		resp.Decision, resp.Message = protocol.PermissionDeny, readOnlyRefusal
		return resp, true
	}
	skipsApproval := mode != protocol.SessionModeAuto && protocol.ClampSessionMode(mode, protocol.SessionModeDefault) != mode
	return resp, kind == autoreview.KindShell || skipsApproval
}
