package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// mirrorBar is the workspace's mirror strip under the header (Amp `amp sync`): on a connected host's workspace it names the local checkout it is mirrored to, on that local checkout the host it comes from, followed by live, syncing or why it paused, with pause or resume, stop, and stop with the checkout switched back to its branch.
func mirrorBar(cx *core.Scope, app *state.AppState) core.Node {
	mirror := func() *protocol.MirrorSnapshot {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.Mirror.ForWorkspace(*ws)
		}
		return nil
	}
	return core.Show{
		When: func() bool { return mirror() != nil },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			cur := func() protocol.MirrorSnapshot {
				if m := mirror(); m != nil {
					return *m
				}
				return protocol.MirrorSnapshot{}
			}
			paused := func() bool { return cur().State == protocol.MirrorPaused }
			tone := func() core.Color {
				if paused() {
					return theme.StatusWarning(cx.Dark())
				}
				return colors.Accent()
			}
			action := func(testID string, text func() string, icon func() *core.SVG, run func(protocol.MirrorSnapshot)) core.Node {
				return ui.Button{
					TestID:   testID,
					TextFunc: text,
					Icon:     icon,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					OnPress:  func() { run(cur()) },
				}
			}
			return core.View{
				TestID: "workspace-mirror-bar",
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        10,
					Padding:    core.Symmetric(4, 14),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					ui.Icon(func() *core.SVG {
						if paused() {
							return lucide.CirclePause()
						}
						return lucide.FolderSync()
					}, 14, tone),
					core.Text{
						TestID:      "workspace-mirror-status",
						ContentFunc: func() string { return mirrorStatusText(cx, app, cur()) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.Show{
						When: func() bool { return !paused() && cur().State != protocol.MirrorApplied },
						Then: func(cx *core.Scope) core.Node {
							return action("workspace-mirror-pause", func() string { return locales.WorkspaceMirrorPause(cx) }, lucide.CirclePause, func(m protocol.MirrorSnapshot) {
								app.Mirror.SetPaused(m.ID, true)
							})
						},
					},
					core.Show{
						When: paused,
						Then: func(cx *core.Scope) core.Node {
							return action("workspace-mirror-resume", func() string { return locales.WorkspaceMirrorResume(cx) }, lucide.Play, func(m protocol.MirrorSnapshot) {
								app.Mirror.SetPaused(m.ID, false)
							})
						},
					},
					action("workspace-mirror-stop", func() string { return locales.WorkspaceMirrorStop(cx) }, lucide.CircleStop, func(m protocol.MirrorSnapshot) {
						app.Mirror.Stop(m.ID, false)
					}),
					core.Show{
						When: func() bool { return cur().OriginalBranch != "" },
						Then: func(cx *core.Scope) core.Node {
							return action("workspace-mirror-restore", func() string { return locales.WorkspaceMirrorStopRestore(cx, cur().OriginalBranch) }, lucide.Undo2, func(m protocol.MirrorSnapshot) {
								app.Mirror.Stop(m.ID, true)
							})
						},
					},
				},
			}
		},
	}
}

// mirrorStatusText says where the mirror goes (or comes from) and its state, or why it paused.
func mirrorStatusText(cx *core.Scope, app *state.AppState, m protocol.MirrorSnapshot) string {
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
			if m.Error != "" {
				// The daemon's error says what failed (a missing base commit, a patch that did not apply), which the user needs to act on.
				reason += ": " + m.Error
			}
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
