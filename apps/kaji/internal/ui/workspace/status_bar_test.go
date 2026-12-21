package workspace

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceNoticesMostPressingFirst(t *testing.T) {
	untrusted := &protocol.UntrustedWorkspaceSource{Number: 7, HeadRepository: "fork/widgets"}
	removed := &protocol.WorkspaceRecoveryState{Kind: protocol.RecoveryKindRecoverable, Action: protocol.RecoveryRestore}
	running := &protocol.WorkspaceSetupSnapshot{Status: protocol.SetupRunning}
	mirror := &protocol.MirrorSnapshot{ID: "m-1"}
	cases := []struct {
		name   string
		ws     *protocol.Workspace
		rec    *protocol.WorkspaceRecoveryState
		setup  *protocol.WorkspaceSetupSnapshot
		mirror *protocol.MirrorSnapshot
		want   []workspaceNotice
	}{
		{"no workspace", nil, removed, running, mirror, nil},
		{"nothing to say", &protocol.Workspace{}, nil, &protocol.WorkspaceSetupSnapshot{Status: protocol.SetupCompleted}, nil, nil},
		{"every notice", &protocol.Workspace{UntrustedSource: untrusted}, nil, running, mirror, []workspaceNotice{noticeUntrusted, noticeSetup, noticeMirror}},
		{"setup over mirror", &protocol.Workspace{}, nil, &protocol.WorkspaceSetupSnapshot{Status: protocol.SetupBlocked}, mirror, []workspaceNotice{noticeSetup, noticeMirror}},
		// An archived workspace runs no setup; one whose worktree went says so rather than that it is archived.
		{"archived", &protocol.Workspace{Archived: true}, nil, running, mirror, []workspaceNotice{noticeMirror, noticeArchived}},
		{"archived and removed", &protocol.Workspace{Archived: true, UntrustedSource: untrusted}, removed, running, nil, []workspaceNotice{noticeUntrusted, noticeRecovery}},
		{"a missing workspace is no recovery", &protocol.Workspace{Archived: true}, &protocol.WorkspaceRecoveryState{Reason: "workspace_not_found"}, nil, nil, []workspaceNotice{noticeArchived}},
	}
	for _, c := range cases {
		if got := workspaceNotices(c.ws, c.rec, c.setup, c.mirror); !slices.Equal(got, c.want) {
			t.Errorf("%s: notices = %v, want %v", c.name, got, c.want)
		}
	}
}
