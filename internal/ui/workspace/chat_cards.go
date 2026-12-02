package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// pendingQuestionsBar renders Paseo-style interactive QuestionFormCards (AskUserQuestion)
// and PlanApprovalCards (ExitPlanMode) above the composer whenever an agent pauses for input.
func pendingQuestionsBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool {
			ag := app.SelectedAgent()
			return ag != nil && len(ag.PendingQuestions) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			questions := func() []protocol.AgentQuestionRequest {
				if ag := app.SelectedAgent(); ag != nil {
					return ag.PendingQuestions
				}
				return nil
			}
			return core.View{
				TestID: "question-bar",
				Style: core.Style{
					Padding:    core.Symmetric(8, 16),
					Gap:        8,
					Borders:    core.Edges{Top: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.Each(questions, func(q protocol.AgentQuestionRequest) string { return q.ID },
						func(cx *core.Scope, item func() protocol.AgentQuestionRequest, _ func() int) core.Node {
							q := item()
							if q.Kind == "plan" {
								return planApprovalCard(cx, app, q)
							}
							return questionFormCard(cx, app, q)
						}),
				},
			}
		},
	}
}

func planApprovalCard(cx *core.Scope, app *state.AppState, q protocol.AgentQuestionRequest) core.Node {
	colors := ui.ColorsOf(cx)
	feedback := core.NewSignal(cx, "")
	return core.View{
		TestID: "plan-approval-card",
		Style: core.Style{
			Padding:      core.All(12),
			CornerRadius: 10,
			BorderWidth:  1,
			Gap:          8,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderColor: theme.StatusWarning(cx.Dark())}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					ui.Icon(lucide.FileCheck, 15, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					ui.Text(nonEmpty(q.Title, locales.PlanApproveBtn(cx)), 13.5, ui.Semibold, colors.Text),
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
							ui.TextView{Markdown: q.PlanText, Selectable: true},
						},
					}
				},
			},
			ui.Input{
				TestID:          "plan-feedback-input",
				Value:           feedback.Get,
				OnChange:        feedback.Set,
				PlaceholderFunc: func() string { return locales.PlanFeedbackPlaceholder(cx) },
				LabelFunc:       func() string { return locales.PlanFeedbackPlaceholder(cx) },
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
				Children: []core.Node{
					ui.Button{
						TestID:   "plan-revise-btn",
						TextFunc: func() string { return locales.PlanReviseBtn(cx) },
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress: func() {
							app.AnswerQuestion(protocol.QuestionAnswerRequest{
								AgentID:    q.AgentID,
								QuestionID: q.ID,
								Approved:   false,
								Feedback:   strings.TrimSpace(feedback.GetUntracked()),
							})
						},
					},
					ui.Button{
						TestID:   "plan-approve-btn",
						TextFunc: func() string { return locales.PlanApproveBtn(cx) },
						Icon:     lucide.Check,
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							app.AnswerQuestion(protocol.QuestionAnswerRequest{
								AgentID:    q.AgentID,
								QuestionID: q.ID,
								Approved:   true,
								Feedback:   strings.TrimSpace(feedback.GetUntracked()),
							})
						},
					},
				},
			},
		},
	}
}

func questionFormCard(cx *core.Scope, app *state.AppState, q protocol.AgentQuestionRequest) core.Node {
	colors := ui.ColorsOf(cx)
	selected := core.NewSignalFunc(cx, map[string]string{}, nil)
	otherText := core.NewSignal(cx, "")

	// Pre-select first option for single-choice questions for smooth UX
	initMap := make(map[string]string)
	for _, item := range q.Questions {
		key := nonEmpty(item.Header, item.Question)
		if len(item.Options) > 0 && !item.MultiSelect {
			initMap[key] = item.Options[0].Label
		}
	}
	selected.Set(initMap)

	qNodes := make([]core.Node, 0, len(q.Questions))
	for _, qi := range q.Questions {
		item := qi
		key := nonEmpty(item.Header, item.Question)
		optNodes := make([]core.Node, 0, len(item.Options))
		for _, opt := range item.Options {
			o := opt
			isChosen := func() bool {
				cur := selected.Get()[key]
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
			optNodes = append(optNodes, base.Button{
				TestID: "question-opt-" + strings.ToLower(strings.ReplaceAll(o.Label, " ", "-")),
				Label:  o.Label,
				OnPress: func(core.PressEvent) {
					selected.Update(func(m map[string]string) map[string]string {
						next := make(map[string]string, len(m)+1)
						for k, v := range m {
							next[k] = v
						}
						if item.MultiSelect {
							parts := []string{}
							found := false
							for _, p := range strings.Split(next[key], ", ") {
								p = strings.TrimSpace(p)
								if p == "" {
									continue
								}
								if p == o.Label {
									found = true
									continue
								}
								parts = append(parts, p)
							}
							if !found {
								parts = append(parts, o.Label)
							}
							next[key] = strings.Join(parts, ", ")
						} else {
							next[key] = o.Label
						}
						return next
					})
				},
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
					ui.Text(o.Label, 12.5, ui.Semibold, colors.Text),
					core.Show{
						When: func() bool { return o.Description != "" },
						Then: func(cx *core.Scope) core.Node {
							return ui.Text(o.Description, 11.5, ui.Regular, colors.Muted)
						},
					},
				},
			})
		}

		qNodes = append(qNodes, core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						core.Show{
							When: func() bool { return item.Header != "" },
							Then: func(cx *core.Scope) core.Node { return ui.Badge{Text: item.Header} },
						},
						ui.Text(item.Question, 13, ui.Medium, colors.Text),
					},
				},
				core.View{
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
					Children: optNodes,
				},
			},
		})
	}

	return core.View{
		TestID: "question-form-card",
		Style: core.Style{
			Padding:      core.All(12),
			CornerRadius: 10,
			BorderWidth:  1,
			Gap:          10,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					ui.Icon(lucide.MessageSquare, 15, colors.Accent),
					ui.Text(nonEmpty(q.Title, locales.QuestionSubmit(cx)), 13.5, ui.Semibold, colors.Text),
				},
			},
			core.View{Style: core.Style{Gap: 10}, Children: qNodes},
			ui.Input{
				TestID:          "question-other-input",
				Value:           otherText.Get,
				OnChange:        otherText.Set,
				PlaceholderFunc: func() string { return locales.QuestionOtherPlaceholder(cx) },
				LabelFunc:       func() string { return locales.QuestionOtherPlaceholder(cx) },
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
				Children: []core.Node{
					ui.Button{
						TestID:   "question-submit-btn",
						TextFunc: func() string { return locales.QuestionSubmit(cx) },
						Icon:     lucide.Send,
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							ans := make(map[string]string)
							for k, v := range selected.GetUntracked() {
								ans[k] = v
							}
							if extra := strings.TrimSpace(otherText.GetUntracked()); extra != "" {
								ans["Notes"] = extra
							}
							app.AnswerQuestion(protocol.QuestionAnswerRequest{
								AgentID:    q.AgentID,
								QuestionID: q.ID,
								Approved:   true,
								Answers:    ans,
							})
						},
					},
				},
			},
		},
	}
}
