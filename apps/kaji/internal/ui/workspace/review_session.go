package workspace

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

// ReviewCardText is the findings card's headline: "Review: 4 findings (1 error) · changes requested", or that the reviewer stopped without a verdict.
func ReviewCardText(cx *core.Scope, r protocol.ReviewRun) string {
	text := locales.ReviewSummary(cx, r.Findings.Total)
	if r.Findings.Errors > 0 {
		text += " (" + locales.ReviewSummaryErrors(cx, r.Findings.Errors) + ")"
	}
	switch {
	case r.Status == protocol.ReviewStatusStopped:
		if r.Findings.Total == 0 {
			return locales.ReviewStopped(cx)
		}
		return text + " · " + locales.ReviewStopped(cx)
	case r.Verdict == protocol.ReviewVerdictPass:
		return text + " · " + locales.ReviewVerdictPass(cx)
	default:
		return text + " · " + locales.ReviewVerdictChanges(cx)
	}
}

// ReviewNoteAuthor is the line under a note's header naming the reviewer session that wrote it, with the check and severity of its finding; a note a person wrote shows nothing. The name's TestID is testID followed by the note's ID, as the inline card and the comment column show the same note at once.
func ReviewNoteAuthor(cx *core.Scope, app *state.AppState, note func() protocol.ReviewNote, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return note().AuthorSessionID != "" },
		Then: func(cx *core.Scope) core.Node {
			author := theme.Textf(func() string {
				n := note()
				name := locales.ReviewNoteReviewer(cx)
				for _, a := range app.Sessions.Get() {
					if a.ID == n.AuthorSessionID && a.Title != "" {
						name = a.Title
						break
					}
				}
				if n.Check != "" {
					name += " · " + n.Check
				}
				return name
			}, 11.5, ui.Medium, colors.Muted)
			author.TestID = testID + core.Untracked(cx, note).ID
			author.MaxLines = 1
			author.Style.FlexShrink = core.Shrink(1)
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					theme.Icon(lucide.Bot, 12, colors.Muted),
					author,
					core.Show{
						When: func() bool { return note().Severity != "" },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{
								TextFunc: func() string {
									switch note().Severity {
									case protocol.ReviewSeverityError:
										return locales.ReviewSeverityError(cx)
									case protocol.ReviewSeverityWarning:
										return locales.ReviewSeverityWarning(cx)
									}
									return locales.ReviewSeverityInfo(cx)
								},
								VariantFunc: func() ui.BadgeVariant {
									switch note().Severity {
									case protocol.ReviewSeverityError:
										return ui.BadgeDanger
									case protocol.ReviewSeverityWarning:
										return ui.BadgeWarn
									}
									return ui.BadgeNeutral
								},
							}
						},
					},
				},
			}
		},
	}
}
