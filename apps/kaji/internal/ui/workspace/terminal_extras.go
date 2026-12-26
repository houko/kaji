package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TerminalActivityDot is a terminal tab's status dot (Paseo's running dot): working, finished or waiting for input, and nothing while the terminal's activity is unknown.
func TerminalActivityDot(cx *core.Scope, item func() protocol.TerminalInfo) core.Node {
	state := func() string {
		a := item().Activity
		switch {
		case a == nil:
			return ""
		case a.AttentionReason == protocol.TerminalAttentionNeedsInput:
			return protocol.TerminalAttentionNeedsInput
		case a.AttentionReason == protocol.TerminalAttentionFinished:
			return protocol.TerminalAttentionFinished
		case a.State == protocol.TerminalActivityWorking:
			return protocol.TerminalActivityWorking
		}
		return ""
	}
	return core.Show{
		When: func() bool { return state() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "terminal-activity-" + item().ID,
				LabelFunc: func() string {
					switch state() {
					case protocol.TerminalAttentionNeedsInput:
						return locales.TerminalStatusNeedsInput(cx)
					case protocol.TerminalAttentionFinished:
						return locales.TerminalStatusFinished(cx)
					}
					return locales.TerminalStatusWorking(cx)
				},
				Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					dark := cx.Dark()
					switch state() {
					case protocol.TerminalAttentionNeedsInput:
						return core.Style{Background: theme.DotWarning(dark)}
					case protocol.TerminalAttentionFinished:
						return core.Style{Background: theme.DotSuccess(dark)}
					}
					return core.Style{Background: theme.DotRunning(dark)}
				},
			}
		},
	}
}

func ProfileLabel(p protocol.TerminalProfile) string {
	if p.Name != "" {
		return p.Name
	}
	return p.ID
}
