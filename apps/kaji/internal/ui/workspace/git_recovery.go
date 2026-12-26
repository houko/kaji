package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GitRecoveryTitle names a recoverable git failure.
func GitRecoveryTitle(cx *core.Scope, f *state.GitFailure) string {
	switch {
	case f.Kind == state.GitRecoveryCommit:
		return locales.GitRecoveryCommitHook(cx)
	case f.Kind == state.GitRecoveryPush:
		return locales.GitRecoveryPushRejected(cx)
	case !f.Paused:
		return locales.GitRecoveryMergeAborted(cx, f.BaseBranch)
	}
	switch f.Operation {
	case protocol.GitOperationMerge:
		return locales.GitRecoveryMergeStopped(cx)
	case protocol.GitOperationRebase:
		return locales.GitRecoveryRebaseStopped(cx)
	case protocol.GitOperationCherryPick:
		return locales.GitRecoveryCherryPickStopped(cx)
	}
	return locales.GitRecoveryConflicts(cx)
}
