package forms

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const LaunchChat = string(state.PaneChat)

// WorkspaceCreationLabel names the step a keyed workspace creation is running.
func WorkspaceCreationLabel(cx *core.Scope, snap *protocol.CreationSnapshot) string {
	if snap == nil || snap.SessionID == "" {
		return locales.CreatingWorkspace(cx)
	}
	switch snap.Phase {
	case protocol.CreationWorkspaceReady:
		return locales.StartingSession(cx)
	case protocol.CreationSessionReady, protocol.CreationPromptStarted, protocol.CreationCompleted:
		return locales.SendingPrompt(cx)
	default:
		return locales.CreatingWorkspace(cx)
	}
}

func ModalField(cx *core.Scope, label func() string, _ string, control core.Node) core.Node {
	return ModalFieldErr(cx, label, nil, control)
}

func ModalFieldErr(cx *core.Scope, label func() string, errFn func() string, control core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 10, MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{
				motion.Crest(lucide.Compass, 26, func() bool { return errFn == nil || errFn() == "" }),
				core.View{Style: core.Style{Width: core.Pt(1), FlexGrow: 1, Background: core.RGBA(0xcda866, .58)}},
			}},
			core.View{Style: core.Style{Gap: 5, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
				theme.Textf(label, 13, ui.Semibold, colors.Accent),
				control,
				core.Show{
					When: func() bool { return errFn != nil && errFn() != "" },
					Then: func(cx *core.Scope) core.Node {
						return theme.Textf(errFn, 12, ui.Regular, colors.Danger)
					},
				}}},
		},
	}
}
