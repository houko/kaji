package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// autoReviewNoteRow is the note line of a permission card auto mode handed to the user; it renders nothing for other requests.
func autoReviewNoteRow(cx *core.Scope, r *protocol.AutoReview) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return workspace.AutoReviewNote(cx, r) != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "perm-auto-review-note",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
				Children: []core.Node{
					theme.Icon(lucide.ShieldQuestionMark, 13, colors.Muted),
					core.Text{
						ContentFunc: func() string { return workspace.AutoReviewNote(cx, r) },
						Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(1)},
						StyleFunc:   theme.Colored(colors.Muted),
					},
				},
			}
		},
	}
}
