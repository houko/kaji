package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Composer power tools (T3 Code): Send's ▾ with the stash, the floating Quote button over a selected response, and the chips of quoted responses and files, review comments and session references.

// RunComposerAction performs a composer keyboard action (state.ScopeComposer) in the main composer.
func RunComposerAction(app *state.AppState, id string) {
	if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
		a.Run(app)
	}
}

func ContextAttachmentIcon(a protocol.SessionAttachment) func() *core.SVG {
	switch a.Type {
	case protocol.AttachmentSessionRef:
		return lucide.Bot
	case protocol.AttachmentSideChatResult:
		return lucide.MessageSquareQuote
	case protocol.AttachmentReviewComment:
		return lucide.MessageSquareText
	case protocol.AttachmentFileQuote:
		return lucide.FileText
	case protocol.AttachmentTerminalQuote:
		return lucide.Terminal
	}
	return lucide.TextQuote
}

// sentQuoteChip shows a quoted excerpt of a response or file, side chat answer or review comment a sent prompt carried; it is not pressable, since the quote is the message's own context.
func sentQuoteChip(cx *core.Scope, att protocol.SessionAttachment) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 9), CornerRadius: 6, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} },
		Children: []core.Node{
			theme.Icon(ContextAttachmentIcon(att), 12, colors.Muted),
			core.Text{Content: state.ContextAttachmentLabel(att), MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(320)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		},
	}
}

// quoteSelectionButton floats a Quote button over the text selected in rendered Markdown, an assistant response or a document; quote cites the selection in the composer (T3 Code AssistantSelectionToolbar).
func quoteSelectionButton(cx *core.Scope, selection *core.Signal[core.TextSelection], quote func(text string)) core.Node {
	selected := func() string {
		sel := selection.Get()
		if strings.TrimSpace(sel.Markdown) != "" {
			return sel.Markdown
		}
		return sel.Text
	}
	return core.Show{
		When: func() bool { return strings.TrimSpace(selected()) != "" && selection.Get().Bounds.Size.Height > 0 },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			return core.View{
				// The button's own fill lets the text under it through.
				Style: core.Style{Position: core.Absolute, ZIndex: 10, CornerRadius: ui.RadiusControl},
				StyleFunc: func() core.Style {
					b := selection.Get().Bounds
					// Above the selection, or below it when it starts at the top of the text.
					top := b.Origin.Y - 32
					if top < 0 {
						top = b.Origin.Y + b.Size.Height + 4
					}
					return core.Style{Top: core.Pt(top), Left: core.Pt(b.Origin.X), Background: colors.Surface()}
				},
				Children: []core.Node{
					motion.Action{
						TestID:   "quote-selection",
						TextFunc: func() string { return locales.ComposerQuote(cx) },
						Icon:     lucide.TextQuote,
						Variant:  ui.ButtonSecondary,
						Style:    core.Style{CornerRadius: ui.RadiusControl},
						Size:     ui.SizeSmall,
						OnPress: func() {
							text := core.Untracked(cx, selected)
							selection.Set(core.TextSelection{})
							quote(text)
						},
					},
				},
			}
		},
	}
}
