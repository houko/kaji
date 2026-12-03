package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// mirrorChip is the workspace header's mirror status (Amp `amp sync`): on a connected host's workspace it names the local checkout it is mirrored to, on that local checkout the host it comes from, followed by live, syncing or why it paused; its menu pauses, resumes and stops the mirror.
func mirrorChip(cx *core.Scope, app *state.AppState) core.Node {
	mirror := func() *protocol.MirrorSnapshot {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.Mirror.ForWorkspace(*ws)
		}
		return nil
	}
	return core.Show{
		When: func() bool { return mirror() != nil },
		Then: func(cx *core.Scope) core.Node {
			open := core.NewSignal(cx, false)
			cur := func() protocol.MirrorSnapshot {
				if m := mirror(); m != nil {
					return *m
				}
				return protocol.MirrorSnapshot{}
			}
			paused := func() bool { return cur().State == protocol.MirrorPaused }
			item := func(testID string, text func() string, icon func() *core.SVG, run func(protocol.MirrorSnapshot)) core.Node {
				return ui.MenuItem{
					TestID:   testID,
					TextFunc: text,
					Icon:     icon,
					OnSelect: func() {
						open.Set(false)
						run(cur())
					},
				}
			}
			colors := ui.ColorsOf(cx)
			tone := func() core.Color {
				if paused() {
					return theme.StatusWarning(cx.Dark())
				}
				return colors.Muted()
			}
			// ui.Menu names its trigger with its own TestID. The face truncates the label, so a long checkout path gives way to the pane tabs instead of running under them.
			return ui.Menu{
				TestID:       "workspace-mirror-chip",
				Open:         open.Get,
				OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				Trigger: ui.Button{
					Variant: ui.ButtonOutline,
					Size:    ui.SizeSmall,
					Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pt(340)},
				},
				Face: core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(24), Padding: core.Symmetric(0, 9), CornerRadius: ui.RadiusControl, BorderWidth: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					StyleFunc: func() core.Style {
						border := colors.Border()
						if paused() {
							border = tone()
						}
						return core.Style{BorderColor: border}
					},
					Children: []core.Node{
						ui.Icon(func() *core.SVG {
							if paused() {
								return lucide.CirclePause()
							}
							return lucide.FolderSync()
						}, 12, tone),
						core.Text{
							ContentFunc: func() string { return mirrorChipText(cx, app, cur()) },
							MaxLines:    1,
							Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(1)},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
					},
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return !paused() && cur().State != protocol.MirrorApplied },
						Then: func(cx *core.Scope) core.Node {
							return item("workspace-mirror-pause", func() string { return locales.WorkspaceMirrorPause(cx) }, lucide.CirclePause, func(m protocol.MirrorSnapshot) {
								app.Mirror.SetPaused(m.ID, true)
							})
						},
					},
					core.Show{
						When: paused,
						Then: func(cx *core.Scope) core.Node {
							return item("workspace-mirror-resume", func() string { return locales.WorkspaceMirrorResume(cx) }, lucide.Play, func(m protocol.MirrorSnapshot) {
								app.Mirror.SetPaused(m.ID, false)
							})
						},
					},
					ui.MenuSeparator{},
					item("workspace-mirror-stop", func() string { return locales.WorkspaceMirrorStop(cx) }, lucide.CircleStop, func(m protocol.MirrorSnapshot) {
						app.Mirror.Stop(m.ID, false)
					}),
					core.Show{
						When: func() bool { return cur().OriginalBranch != "" },
						Then: func(cx *core.Scope) core.Node {
							return item("workspace-mirror-restore", func() string { return locales.WorkspaceMirrorStopRestore(cx, cur().OriginalBranch) }, lucide.Undo2, func(m protocol.MirrorSnapshot) {
								app.Mirror.Stop(m.ID, true)
							})
						},
					},
				},
			}
		},
	}
}

// mirrorChipText says where the mirror goes (or comes from) and its state, or why it paused.
func mirrorChipText(cx *core.Scope, app *state.AppState, m protocol.MirrorSnapshot) string {
	if m.State == protocol.MirrorPaused {
		reason := ""
		switch m.PauseReason {
		case protocol.MirrorPauseLocalChanges:
			reason = locales.WorkspaceMirrorPauseLocalChanges(cx)
		case protocol.MirrorPauseSourceOffline:
			reason = locales.WorkspaceMirrorPauseSourceOffline(cx, m.SourceHostName)
		case protocol.MirrorPauseTooLarge:
			reason = locales.WorkspaceMirrorPauseTooLarge(cx)
		case protocol.MirrorPauseFailed:
			reason = locales.WorkspaceMirrorPauseFailed(cx)
		}
		if reason == "" {
			return locales.WorkspaceMirrorPaused(cx)
		}
		return locales.WorkspaceMirrorPaused(cx) + " · " + reason
	}
	where := locales.WorkspaceMirrorTo(cx, state.DisplayDir(m.TargetDir))
	if app.Mirror.IsTarget(m) {
		where = locales.WorkspaceMirrorFrom(cx, m.SourceHostName)
	}
	switch m.State {
	case protocol.MirrorSyncing:
		return where + " · " + locales.WorkspaceMirrorStateSyncing(cx)
	case protocol.MirrorApplied:
		return where + " · " + locales.WorkspaceMirrorStateApplied(cx)
	}
	return where + " · " + locales.WorkspaceMirrorStateLive(cx)
}
