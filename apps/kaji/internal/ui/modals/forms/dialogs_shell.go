package forms

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ArchiveRiskReasons lists why archiving may lose work (Paseo buildWorktreeArchiveRiskReasons).
func ArchiveRiskReasons(cx *core.Scope, r state.ArchiveRisk) []string {
	var out []string
	if r.Uncommitted {
		var stat []string
		if r.Additions > 0 {
			stat = append(stat, locales.ShellLinesAdded(cx, r.Additions))
		}
		if r.Deletions > 0 {
			stat = append(stat, locales.ShellLinesDeleted(cx, r.Deletions))
		}
		if len(stat) > 0 {
			out = append(out, locales.ShellUncommittedWithDiff(cx, strings.Join(stat, ", ")))
		} else {
			out = append(out, locales.ShellUncommitted(cx))
		}
	}
	if r.Unpushed > 0 {
		out = append(out, locales.ShellUnpushedCommits(cx, r.Unpushed))
	}
	if r.LocalFiles.Total > 0 {
		out = append(out, locales.ShellLocalFilesAtRisk(cx, r.LocalFiles.Total, strings.Join(r.LocalFiles.Sample(3), ", ")))
	}
	if r.LocalFiles.Unknown {
		out = append(out, locales.ShellLocalFilesUnchecked(cx))
	}
	return out
}

// ArchiveConfirmRisk is the risk shown by the single-workspace archive confirmation: the checkout status plus the local files the daemon found when the confirmation was requested.
func ArchiveConfirmRisk(app *state.AppState) (state.ArchiveRisk, bool) {
	w := app.ArchiveConfirmWS.Get()
	if w == nil {
		return state.ArchiveRisk{}, false
	}
	r := state.WorkspaceArchiveRisk(*w)
	if inspected := app.Shell.ArchiveConfirmRisk.Get(); inspected.Workspace.ID == w.ID {
		r.LocalFiles = inspected.LocalFiles
	}
	return r, true
}

// ArchiveConfirmDescription explains the single-workspace archive confirmation.
func ArchiveConfirmDescription(cx *core.Scope, app *state.AppState) string {
	r, ok := ArchiveConfirmRisk(app)
	if !ok {
		return ""
	}
	if reasons := ArchiveRiskReasons(cx, r); len(reasons) > 0 {
		return strings.Join(reasons, "\n")
	}
	if !r.Workspace.OwnsWorktree() {
		return locales.ConfirmArchiveDirtyFolder(cx)
	}
	return locales.ConfirmArchiveDirty(cx)
}

// ArchiveDeleteLabel names the destructive archive action, which reads "Archive anyway" when it would delete local files only the worktree holds.
func ArchiveDeleteLabel(cx *core.Scope, localFilesAtRisk bool, fallback func(*core.Scope) string) string {
	if localFilesAtRisk {
		return locales.ArchiveAnyway(cx)
	}
	return fallback(cx)
}

func ProviderTitle(p protocol.ProviderSnapshotEntry) string {
	if p.Label != "" {
		return p.Label
	}
	return p.Provider
}

func ProviderStatusText(cx *core.Scope, p protocol.ProviderSnapshotEntry) string {
	if !p.Enabled {
		return locales.ShellProviderDisabled(cx)
	}
	switch p.Status {
	case protocol.ProviderStatusReady:
		if p.BinaryPath != "" {
			return locales.ShellAgentInstalled(cx)
		}
		return locales.ShellProviderReady(cx)
	case protocol.ProviderStatusLoading:
		return locales.LocalChecking(cx)
	case protocol.ProviderStatusError:
		return locales.UsageStatusError(cx)
	}
	if p.NeedsNoProgram() {
		return locales.SettingsProviderNotSetUp(cx)
	}
	return locales.ShellProviderMissing(cx)
}
