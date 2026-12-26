package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// autoReviewRow is the collapsed timeline row of a decision auto mode or a plugin's tool.permission.before made without the user: one line naming the approved or blocked tool (and the plugin), which expands to the reviewed command and the reason. The once-per-session reviewer-unavailable notice is a warning line instead.
func autoReviewRow(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	review := func() protocol.AutoReview {
		if r := itemFn().Item.AutoReview; r != nil {
			return *r
		}
		return protocol.AutoReview{}
	}
	if review().Notice {
		return core.View{
			TestID: "auto-review-unavailable",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
			Children: []core.Node{
				theme.Icon(lucide.ShieldQuestionMark, 13, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
				core.Text{
					ContentFunc: func() string { return locales.AutoReviewUnavailableNotice(cx) },
					Style:       core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
					StyleFunc:   theme.Colored(colors.Muted),
				},
			},
		}
	}
	expanded := core.NewSignal(cx, false)
	blocked := func() bool { return review().Decision == protocol.AutoReviewBlock }
	return core.View{
		TestID: "auto-review-row",
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(2, 8)},
		Children: []core.Node{
			motion.Button{
				TestID:    "auto-review-toggle",
				LabelFunc: func() string { return AutoReviewSummary(cx, review()) },
				OnPress:   func(core.PressEvent) { expanded.Set(!expanded.Get()) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(2, 0)},
				Children: []core.Node{
					theme.IconOf(func() *core.SVG {
						if blocked() {
							return lucide.ShieldX()
						}
						return lucide.ShieldCheck()
					}, 13, func() core.Color {
						if blocked() {
							return theme.StatusWarning(cx.Dark())
						}
						return colors.Muted()
					}),
					core.Text{
						ContentFunc: func() string { return AutoReviewSummary(cx, review()) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
						StyleFunc:   theme.Colored(colors.Muted),
					},
					core.Show{
						When: expanded.Get,
						Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronDown, 12, colors.Muted) },
						Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 12, colors.Muted) },
					},
				},
			},
			motion.Reveal{
				When: expanded.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "auto-review-detail",
						Style:  core.Style{Gap: 4, Padding: core.Edges{Left: 19}},
						Children: []core.Node{
							core.Show{
								When: func() bool { return review().Target != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return review().Target },
										Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
										StyleFunc:   theme.Colored(colors.Muted),
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return review().Reason },
								Style:       core.Style{FontSize: 11.5},
								StyleFunc:   theme.Colored(colors.Text),
							},
						},
					}
				},
			},
		},
	}
}

func AutoReviewSummary(cx *core.Scope, r protocol.AutoReview) string {
	if r.Source == protocol.AutoReviewSourcePlugin {
		if r.Decision == protocol.AutoReviewBlock {
			return locales.PluginPermissionBlocked(cx, r.PluginID, r.ToolName)
		}
		return locales.PluginPermissionAllowed(cx, r.PluginID, r.ToolName)
	}
	if r.Decision == protocol.AutoReviewBlock {
		return locales.AutoReviewBlocked(cx, r.ToolName)
	}
	return locales.AutoReviewAllowed(cx, r.ToolName)
}

// AutoReviewNote explains on a permission card why auto mode asks the user: a consent boundary its static policy never approves, the reviewer being unavailable, or the reviewer's own reason.
func AutoReviewNote(cx *core.Scope, r *protocol.AutoReview) string {
	if r == nil {
		return ""
	}
	switch r.Source {
	case protocol.AutoReviewSourceUnavailable:
		return locales.PermissionAutoReviewUnavailable(cx)
	case protocol.AutoReviewSourcePolicy:
		switch r.Reason {
		case protocol.AutoReviewCodeCredentialPath:
			return locales.PermissionAutoReviewCredential(cx)
		case protocol.AutoReviewCodeSystemPath:
			return locales.PermissionAutoReviewSystemPath(cx)
		case protocol.AutoReviewCodePrivilege:
			return locales.PermissionAutoReviewPrivilege(cx)
		}
	}
	return r.Reason
}

// autoReviewNoteRow is the note line of a permission card auto mode handed to the user; it renders nothing for other requests.
func autoReviewNoteRow(cx *core.Scope, r *protocol.AutoReview) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return AutoReviewNote(cx, r) != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "perm-auto-review-note",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
				Children: []core.Node{
					theme.Icon(lucide.ShieldQuestionMark, 13, colors.Muted),
					core.Text{
						ContentFunc: func() string { return AutoReviewNote(cx, r) },
						Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(1)},
						StyleFunc:   theme.Colored(colors.Muted),
					},
				},
			}
		},
	}
}

// modeDescription is the localized description of Kaji's generic permission modes, or the provider's own description for its native modes.
func modeDescription(cx *core.Scope, m protocol.SessionMode) string {
	switch m.ID {
	case "default":
		return locales.ModeDescriptionDefault(cx)
	case "plan":
		return locales.ModeDescriptionPlan(cx)
	case protocol.SessionModeAuto:
		return locales.ModeDescriptionAuto(cx)
	case "full-access":
		return locales.ModeDescriptionFullAccess(cx)
	}
	return m.Description
}
