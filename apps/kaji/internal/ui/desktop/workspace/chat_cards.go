package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// questionCard is the attention slot's card of a pending question: Paseo's PlanApprovalCard (ExitPlanMode) for a plan, its QuestionFormCard (AskUserQuestion) otherwise. focused says whether the slot has the keyboard focus, which shows the keys of its actions.
func questionCard(cx *core.Scope, app *state.AppState, c state.SlotCard, focused func() bool) core.Node {
	q := c.DraftQuestion()
	if q.Kind == state.QuestionKindPlan {
		return planApprovalCard(cx, app, c, focused)
	}
	return questionFormCard(cx, app, c, focused)
}

func planApprovalCard(cx *core.Scope, app *state.AppState, c state.SlotCard, focused func() bool) core.Node {
	q := c.DraftQuestion()
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "plan-approval-card",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(lucide.FileCheck, 15, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					theme.Text(reviewdata.NonEmpty(q.Title, locales.PlanApproveBtn(cx)), 13.5, ui.Semibold, colors.Text),
				},
			},
			core.Show{
				When: func() bool { return strings.TrimSpace(q.PlanText) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(180), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							reading.Text(cx, app, ui.TextView{Markdown: q.PlanText, Selectable: true}),
						},
					}
				},
			},
			motion.Input{
				TestID:          "plan-feedback-input",
				Value:           func() string { return app.QuestionAnswerOf(q).Notes },
				OnChange:        func(v string) { app.SetQuestionNotes(q, v) },
				PlaceholderFunc: func() string { return locales.PlanFeedbackPlaceholder(cx) },
				LabelFunc:       func() string { return locales.PlanFeedbackPlaceholder(cx) },
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
				Children: []core.Node{
					slotKeyed(cx, app, focused, "attention.deny", motion.Action{
						TestID:   "plan-revise-btn",
						TextFunc: func() string { return locales.PlanReviseBtn(cx) },
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.DenyCard(c) },
					}),
					slotKeyed(cx, app, focused, "attention.approve", motion.Action{
						TestID:   "plan-approve-btn",
						TextFunc: func() string { return locales.PlanApproveBtn(cx) },
						Icon:     lucide.Check,
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.ApproveCard(c, false) },
					}),
				},
			},
		},
	}
}

// questionFormCard is Paseo's QuestionFormCard with t3code's answering aids: while the attention slot has the keyboard focus the digits pick the options of the active question, a single choice moving on to the next question and sending the answer on the last one, and each question keeps its own attachment draft, filled by picking or pasting files. The answer lives in the app state (AppState.QuestionAnswerOf), so the slot's keys and the card build the same one.
func questionFormCard(cx *core.Scope, app *state.AppState, c state.SlotCard, focused func() bool) core.Node {
	q := c.DraftQuestion()
	colors := ui.ColorsOf(cx)
	answer := func() state.QuestionAnswer { return app.QuestionAnswerOf(q) }
	activeKey := func() string {
		if i := core.Untracked(cx, answer).Active; i < len(q.Questions) {
			return state.QuestionAnswerKey(q.Questions[i])
		}
		return ""
	}

	qNodes := make([]core.Node, 0, len(q.Questions))
	for qIndex, qi := range q.Questions {
		item := qi
		key := state.QuestionAnswerKey(item)
		optNodes := make([]core.Node, 0, len(item.Options))
		for optIndex, opt := range item.Options {
			o := opt
			isChosen := func() bool {
				cur := answer().Picked[key]
				if item.MultiSelect {
					for _, part := range strings.Split(cur, ", ") {
						if part == o.Label {
							return true
						}
					}
					return false
				}
				return cur == o.Label
			}
			label := []core.Node{theme.Text(o.Label, 12.5, ui.Semibold, colors.Text)}
			if optIndex < 9 {
				label = append([]core.Node{theme.Text(strconv.Itoa(optIndex+1), 11, ui.Semibold, colors.Muted)}, label...)
			}
			optNodes = append(optNodes, motion.Button{
				TestID:  "question-opt-" + strings.ToLower(strings.ReplaceAll(o.Label, " ", "-")),
				Label:   o.Label,
				OnPress: func(core.PressEvent) { app.PickQuestionOption(q, qIndex, o.Label) },
				Style: core.Style{
					Padding:      core.Symmetric(8, 10),
					CornerRadius: 8,
					BorderWidth:  1,
					Gap:          2,
				},
				StyleFunc: func() core.Style {
					if isChosen() {
						return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent()}
					}
					return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: label},
					core.Show{
						When: func() bool { return o.Description != "" },
						Then: func(cx *core.Scope) core.Node {
							return theme.Text(o.Description, 11.5, ui.Regular, colors.Muted)
						},
					},
				},
			})
		}

		questionColor := colors.Text
		if len(q.Questions) > 1 {
			questionColor = func() core.Color {
				if answer().Active == qIndex {
					return colors.Accent()
				}
				return colors.Text()
			}
		}
		attachments := func() []protocol.SessionAttachment { return app.QuestionAttachments(q.ID, key) }
		qNodes = append(qNodes, core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						core.Show{
							When: func() bool { return item.Header != "" },
							Then: func(cx *core.Scope) core.Node { return motion.Badge{Text: item.Header} },
						},
						core.View{
							Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
							Children: []core.Node{theme.Text(item.Question, 13, ui.Medium, questionColor)},
						},
						motion.IconButton{
							TestID:    "question-attach-" + strconv.Itoa(qIndex),
							Icon:      lucide.Paperclip,
							Size:      24,
							LabelFunc: func() string { return locales.QuestionAttach(cx) },
							OnPress: func() {
								cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: locales.QuestionAttach(cx)}, func(files []core.File, err error) {
									if err == nil {
										app.AttachQuestionFiles(q.SessionID, q.ID, key, files)
									}
								})
							},
						},
					},
				},
				core.View{
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
					Children: optNodes,
				},
				core.Show{
					When: func() bool { return len(attachments()) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "question-attachments-" + strconv.Itoa(qIndex),
							Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
							Children: []core.Node{
								core.Each(attachments, state.AttachmentKey, func(cx *core.Scope, att func() protocol.SessionAttachment, _ func() int) core.Node {
									return questionAttachmentChip(cx, att(), func() { app.RemoveQuestionAttachment(q.ID, key, att().Path) })
								}),
							},
						}
					},
				},
			},
		})
	}

	return core.View{
		TestID: "question-form-card",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(lucide.MessageSquare, 15, colors.Accent),
					theme.Text(reviewdata.NonEmpty(q.Title, locales.QuestionSubmit(cx)), 13.5, ui.Semibold, colors.Text),
				},
			},
			core.View{Style: core.Style{Gap: 10}, Children: qNodes},
			motion.Input{
				TestID:          "question-other-input",
				Value:           func() string { return answer().Notes },
				OnChange:        func(v string) { app.SetQuestionNotes(q, v) },
				OnPaste:         func(p core.PasteEvent) { app.AttachQuestionPasted(q.SessionID, q.ID, activeKey(), p) },
				PlaceholderFunc: func() string { return locales.QuestionOtherPlaceholder(cx) },
				LabelFunc:       func() string { return locales.QuestionOtherPlaceholder(cx) },
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
				Children: []core.Node{
					slotKeyed(cx, app, focused, "attention.approve", motion.Action{
						TestID:   "question-submit-btn",
						TextFunc: func() string { return locales.QuestionSubmit(cx) },
						Icon:     lucide.Send,
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.ApproveCard(c, false) },
					}),
				},
			},
		},
	}
}

// questionAttachmentChip is one file attached to a question's answer, with its remove button.
func questionAttachmentChip(cx *core.Scope, att protocol.SessionAttachment, remove func()) core.Node {
	colors := ui.ColorsOf(cx)
	icon := lucide.Paperclip
	if att.Type == "image" {
		icon = lucide.Image
	}
	return core.View{
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          4,
			Padding:      core.Symmetric(3, 8),
			CornerRadius: 999,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			theme.Icon(icon, 11, colors.Muted),
			core.Text{Content: att.Name, MaxLines: 1, Style: core.Style{FontSize: 11.5, MaxWidth: core.Pt(220)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
			motion.IconButton{
				Icon:      lucide.X,
				Size:      16,
				LabelFunc: func() string { return locales.QuestionRemoveAttachment(cx, att.Name) },
				OnPress:   remove,
			},
		},
	}
}
