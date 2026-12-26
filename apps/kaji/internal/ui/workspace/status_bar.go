package workspace

import (
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceNotice is one of the notices the status bar under the workspace header can show.
type WorkspaceNotice int

// The notices, most pressing first.
const (
	NoticeUntrusted WorkspaceNotice = iota
	NoticeRecovery
	NoticeSetup
	NoticeMirror
	NoticeArchived
)

// WorkspaceNotices lists the notices that apply to ws, most pressing first: a checkout from an untrusted fork, a removed worktree to recover, a setup that runs, failed or waits for approval, a mirror, and an archived workspace. A workspace whose worktree needs recovering says so rather than that it is archived, and has no setup to show.
func WorkspaceNotices(ws *protocol.Workspace, rec *protocol.WorkspaceRecoveryState, setup *protocol.WorkspaceSetupSnapshot, mirror *protocol.MirrorSnapshot) []WorkspaceNotice {
	if ws == nil {
		return nil
	}
	recovering := RecoveryNeedsBanner(rec)
	var out []WorkspaceNotice
	if ws.UntrustedSource != nil {
		out = append(out, NoticeUntrusted)
	}
	if recovering {
		out = append(out, NoticeRecovery)
	}
	if !ws.Archived && !recovering && setup != nil && setup.Status != "" && setup.Status != protocol.SetupCompleted {
		out = append(out, NoticeSetup)
	}
	if mirror != nil {
		out = append(out, NoticeMirror)
	}
	if ws.Archived && !recovering {
		out = append(out, NoticeArchived)
	}
	return out
}
