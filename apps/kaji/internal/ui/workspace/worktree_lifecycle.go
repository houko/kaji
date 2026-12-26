package workspace

import (
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxSetupLogRender bounds how much of a command log is laid out at once; the daemon already keeps only the head and tail of long output.
const maxSetupLogRender = 12000

// RecoveryNeedsBanner reports whether the selected workspace shows the recovery banner instead of the plain archived banner.
func RecoveryNeedsBanner(rec *protocol.WorkspaceRecoveryState) bool {
	if rec == nil {
		return false
	}
	if rec.Kind == protocol.RecoveryKindRecoverable {
		return rec.Action == protocol.RecoveryRestore
	}
	return rec.Reason != "workspace_not_found"
}

func RecoveryMessage(cx *core.Scope, ws *protocol.Workspace, rec *protocol.WorkspaceRecoveryState) string {
	if rec.Kind == protocol.RecoveryKindRecoverable {
		if ws != nil && ws.Archived {
			return locales.RecoveryArchivedWorktreeRemoved(cx)
		}
		return locales.RecoveryWorktreeMissing(cx)
	}
	switch rec.Reason {
	case "project_not_found":
		return locales.RecoveryProjectMissing(cx)
	case "project_directory_missing":
		return locales.RecoverySourceMissing(cx)
	}
	return locales.RecoveryDirectoryMissing(cx)
}

func SetupStatusLabel(cx *core.Scope, st protocol.WorkspaceSetupStatus) string {
	switch st {
	case protocol.SetupRunning:
		return locales.SetupStatusRunning(cx)
	case protocol.SetupCompleted:
		return locales.SetupStatusCompleted(cx)
	case protocol.SetupFailed:
		return locales.SetupStatusFailed(cx)
	case protocol.SetupBlocked:
		return locales.SetupStatusBlocked(cx)
	}
	return string(st)
}

func SetupStatusIcon(cx *core.Scope, status func() protocol.WorkspaceSetupStatus, size core.Points) core.Node {
	return core.Show{
		When: func() bool { return status() == protocol.SetupRunning },
		Then: func(cx *core.Scope) core.Node {
			return ui.Spinner{Size: size, LineWidth: 1.5, LabelFunc: func() string { return locales.SetupStatusRunning(cx) }}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				switch status() {
				case protocol.SetupCompleted:
					return theme.Icon(lucide.CircleCheck, size, func() core.Color { return theme.StatusSuccess(cx.Dark()) })
				case protocol.SetupFailed:
					return theme.Icon(lucide.CircleX, size, func() core.Color { return theme.StatusDanger(cx.Dark()) })
				}
				return theme.Icon(lucide.ShieldAlert, size, func() core.Color { return theme.StatusWarning(cx.Dark()) })
			})
		},
	}
}

func CommandStatus(c protocol.WorktreeSetupCommand) protocol.WorkspaceSetupStatus {
	switch c.Status {
	case protocol.SetupCommandCompleted:
		return protocol.SetupCompleted
	case protocol.SetupCommandFailed:
		return protocol.SetupFailed
	}
	return protocol.SetupRunning
}

func RenderSetupLog(log string) string {
	log = strings.TrimRight(log, "\n")
	if len(log) > maxSetupLogRender {
		i := len(log) - maxSetupLogRender
		for i < len(log) && !utf8.RuneStart(log[i]) {
			i++
		}
		log = "…" + log[i:]
	}
	return log
}
