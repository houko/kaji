package workspace

import (
	"strconv"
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

// pendingQuestionsBar renders Paseo-style interactive QuestionFormCards (AskUserQuestion) and PlanApprovalCards (ExitPlanMode) above the composer whenever an agent pauses for input. composerFocused keeps the digit shortcuts off while the composer holds the keyboard.
func pendingQuestionsBar(cx *core.Scope, app *state.AppState, agentID func() string, composerFocused func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool {
			ag := app.Agent(agentID())
			return ag != nil && len(ag.PendingQuestions) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			questions := func() []protocol.AgentQuestionRequest {
				if ag := app.Agent(agentID()); ag != nil {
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
						func(cx *core.Scope, item func() protocol.AgentQuestionRequest, index func() int) core.Node {
							q := item()
							if q.Kind == "plan" {
								return planApprovalCard(cx, app, q)
							}
							return questionFormCard(cx, app, q, func() bool { return index() == 0 && !composerFocused() })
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

// questionFormCard is Paseo's QuestionFormCard with t3code's answering aids: digits 1-9 pick the options of the active question while no text field has the keyboard focus (first card only), and each question keeps its own attachment draft, filled by picking or pasting files.
func questionFormCard(cx *core.Scope, app *state.AppState, q protocol.AgentQuestionRequest, primary func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	selected := core.NewSignalFunc(cx, map[string]string{}, nil)
	otherText := core.NewSignal(cx, "")
	// active is the question the digit keys answer: the first, then the next once a single choice is picked.
	active := core.NewSignal(cx, 0)

	// Pre-select first option for single-choice questions for smooth UX
	initMap := make(map[string]string)
	for _, item := range q.Questions {
		key := nonEmpty(item.Header, item.Question)
		if len(item.Options) > 0 && !item.MultiSelect {
			initMap[key] = item.Options[0].Label
		}
	}
	selected.Set(initMap)

	choose := func(index int, label string) {
		item := q.Questions[index]
		key := nonEmpty(item.Header, item.Question)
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
					if p == label {
						found = true
						continue
					}
					parts = append(parts, p)
				}
				if !found {
					parts = append(parts, label)
				}
				next[key] = strings.Join(parts, ", ")
			} else {
				next[key] = label
			}
			return next
		})
		active.Set(index)
		if !item.MultiSelect && index+1 < len(q.Questions) {
			active.Set(index + 1)
		}
	}
	activeKey := func() string {
		if i := active.GetUntracked(); i < len(q.Questions) {
			return nonEmpty(q.Questions[i].Header, q.Questions[i].Question)
		}
		return ""
	}

	qNodes := make([]core.Node, 0, len(q.Questions))
	for qIndex, qi := range q.Questions {
		item := qi
		key := nonEmpty(item.Header, item.Question)
		optNodes := make([]core.Node, 0, len(item.Options))
		for optIndex, opt := range item.Options {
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
			label := []core.Node{ui.Text(o.Label, 12.5, ui.Semibold, colors.Text)}
			if optIndex < 9 {
				label = append([]core.Node{ui.Text(strconv.Itoa(optIndex+1), 11, ui.Semibold, colors.Muted)}, label...)
			}
			optNodes = append(optNodes, base.Button{
				TestID:  "question-opt-" + strings.ToLower(strings.ReplaceAll(o.Label, " ", "-")),
				Label:   o.Label,
				OnPress: func(core.PressEvent) { choose(qIndex, o.Label) },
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
							return ui.Text(o.Description, 11.5, ui.Regular, colors.Muted)
						},
					},
				},
			})
		}

		questionColor := colors.Text
		if len(q.Questions) > 1 {
			questionColor = func() core.Color {
				if active.Get() == qIndex {
					return colors.Accent()
				}
				return colors.Text()
			}
		}
		attachments := func() []protocol.AgentAttachment { return app.QuestionAttachments(q.ID, key) }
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
						core.View{
							Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
							Children: []core.Node{ui.Text(item.Question, 13, ui.Medium, questionColor)},
						},
						ui.IconButton{
							TestID:    "question-attach-" + strconv.Itoa(qIndex),
							Icon:      lucide.Paperclip,
							Size:      24,
							LabelFunc: func() string { return locales.QuestionAttach(cx) },
							OnPress: func() {
								cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: locales.QuestionAttach(cx)}, func(files []core.File, err error) {
									if err == nil {
										app.AttachQuestionFiles(q.AgentID, q.ID, key, files)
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
								core.Each(attachments, state.AttachmentKey, func(cx *core.Scope, att func() protocol.AgentAttachment, _ func() int) core.Node {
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
			// Digits pick options as t3code's pending-input panel does: unmodified, not repeated, and not while a text field (the composer, the custom answer) or a menu holds the keys, which KeyAuto leaves to them.
			core.Show{
				When: primary,
				Then: func(cx *core.Scope) core.Node {
					for d := 1; d <= 9; d++ {
						opt := d - 1
						cx.OnKey(strconv.Itoa(d), func() {
							i := active.GetUntracked()
							if i < len(q.Questions) && opt < len(q.Questions[i].Options) {
								choose(i, q.Questions[i].Options[opt].Label)
							}
						})
					}
					return core.View{}
				},
			},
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
				OnPaste:         func(p core.PasteEvent) { app.AttachQuestionPasted(q.AgentID, q.ID, activeKey(), p) },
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
								AgentID:     q.AgentID,
								QuestionID:  q.ID,
								Approved:    true,
								Answers:     ans,
								Attachments: app.QuestionDraftAttachments(q.ID),
							})
						},
					},
				},
			},
		},
	}
}

// questionAttachmentChip is one file attached to a question's answer, with its remove button.
func questionAttachmentChip(cx *core.Scope, att protocol.AgentAttachment, remove func()) core.Node {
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
			ui.Icon(icon, 11, colors.Muted),
			core.Text{Content: att.Name, MaxLines: 1, Style: core.Style{FontSize: 11.5, MaxWidth: core.Pt(220)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
			ui.IconButton{
				Icon:      lucide.X,
				Size:      16,
				LabelFunc: func() string { return locales.QuestionRemoveAttachment(cx, att.Name) },
				OnPress:   remove,
			},
		},
	}
}
