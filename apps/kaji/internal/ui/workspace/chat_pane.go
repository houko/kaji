package workspace

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoPrompt is an example that drives one of the demo provider's scripted turns.
type demoPrompt struct {
	Label  func() string
	Prompt string
}

func DemoPrompts(cx *core.Scope) []demoPrompt {
	return []demoPrompt{
		{func() string { return locales.ChatDemoPromptInspect(cx) }, "Inspect the files in this workspace and summarize the architecture."},
		{func() string { return locales.ChatDemoPromptDiff(cx) }, "Review the current git changes and call out any risks or missing tests."},
		{func() string { return locales.ChatDemoPromptPermission(cx) }, "Run shell verification check with permission."},
	}
}

// sentPicture is a picture a sent message carries, small enough to keep the conversation in view. Pressing it shows the whole picture.
func sentPicture(cx *core.Scope, app *state.AppState, att protocol.SessionAttachment) core.Node {
	return motion.Button{
		TestID:    "sent-picture",
		LabelFunc: func() string { return PictureName(cx, att) },
		OnPress:   func(core.PressEvent) { app.LightboxAttachment.Set(&att) },
		Style:     core.Style{CornerRadius: 8, Overflow: core.Hidden, FlexShrink: core.NoShrink},
		Children:  []core.Node{HostImage(cx, app, att, core.Style{Width: core.Pt(120), Height: core.Pt(80)}, core.Cover)},
	}
}

func TimelineRowNode(cx *core.Scope, app *state.AppState, sessionID func() string, itemFn func() protocol.TimelineRow, conv *chat.ConversationState, promptRefs map[int64]*core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	row := itemFn()
	if row.Item.Limit != nil {
		return TurnLimitRow(cx, itemFn)
	}
	if r := row.Item.Retry; r != nil {
		return turnRetryNotice(cx, *r)
	}
	if row.Item.Handover != nil {
		return modelHandoverRow(cx, app, row.Item)
	}
	switch row.Item.Type {
	case protocol.TimelineUserMessage:
		ref := &core.Ref{}
		seq := row.Sequence
		promptRefs[seq] = ref
		cx.Cleanup(func() {
			if promptRefs[seq] == ref {
				delete(promptRefs, seq)
			}
		})
		promptText := core.NewMemo(cx, func() string { return itemFn().Item.Text })
		hasAttachments := core.NewMemo(cx, func() bool { return len(itemFn().Item.Attachments) > 0 }).Get
		actions, hovered := sentActions(cx, app, sessionID, itemFn), core.NewSignal(cx, false)
		message := chat.Message{
			Outgoing: true,
			Children: []core.Node{
				sentHead(cx, itemFn, actions, hovered.Get),
				core.View{
					Style: core.Style{MinWidth: core.Pt(0), MaxWidth: core.Pt(540), Margin: core.Edges{Top: 5}, Padding: core.Symmetric(10, 14), Gap: 7, CornerRadius: 14, Borders: core.Edges{Right: 3}},
					StyleFunc: func() core.Style {
						colors := ui.ColorsOf(cx)
						return core.Style{Background: ui.Alpha(colors.Accent(), .12), BorderColors: core.EdgeColors{Right: colors.Accent()}, Color: colors.Text()}
					},
					Children: []core.Node{
						// A TextView, not a Text, so the transcript's find reaches prompts; the prompt shows as written.
						core.Show{
							When: func() bool { return promptText.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return ui.TextView{
									DocumentFunc: func() textview.Document { return PlainDocument(promptText.Get()) },
									Selectable:   true,
									Styles:       textview.Styles{textview.PartParagraph: core.Style{FontSize: 14}},
								}
							},
						},
						core.Show{
							When: hasAttachments,
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 6}},
									Children: []core.Node{
										core.Each(func() []protocol.SessionAttachment { return itemFn().Item.Attachments },
											func(a protocol.SessionAttachment) string { return state.AttachmentKey(a) + a.Name },
											func(cx *core.Scope, aFn func() protocol.SessionAttachment, _ func() int) core.Node {
												att := aFn()
												if att.Type == protocol.AttachmentSessionRef {
													return motion.Action{
														Text:    state.ContextAttachmentLabel(att),
														Icon:    ContextAttachmentIcon(att),
														Variant: ui.ButtonOutline,
														Size:    ui.SizeSmall,
														OnPress: func() {
															app.OpenSessionDeepLink(app.SessionRefChipLink(att.Path))
														},
													}
												}
												if protocol.IsContextAttachment(att) {
													return sentQuoteChip(cx, att)
												}
												if protocol.IsForgeAttachment(att) {
													icon := lucide.CircleDot
													if att.Type == protocol.AttachmentForgeChangeRequest {
														icon = lucide.GitPullRequest
													}
													return motion.Action{
														Text:    state.ForgeAttachmentLabel(att),
														Icon:    icon,
														Variant: ui.ButtonOutline,
														Size:    ui.SizeSmall,
														OnPress: func() {
															if att.URL != "" {
																cx.OpenURL(att.URL, nil)
															}
														},
													}
												}
												if IsPicture(att) {
													return sentPicture(cx, app, att)
												}
												return motion.Action{
													Text:    reviewdata.NonEmpty(att.Name, filepath.Base(att.Path)),
													Icon:    lucide.Paperclip,
													Variant: ui.ButtonOutline,
													Size:    ui.SizeSmall,
													OnPress: func() {
														aCopy := att
														app.LightboxAttachment.Set(&aCopy)
													},
												}
											}),
									},
								}
							},
						},
					},
				},
			},
		}
		menu := make([]core.Node, 0, len(actions))
		for _, a := range actions {
			menu = append(menu, a.menuItem(cx, "message-"))
		}
		return core.View{Ref: ref, TestID: "user-message", OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) }, OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) }, Children: []core.Node{ui.ContextMenu{Trigger: message, Children: menu}}}

	case protocol.TimelineReasoning:
		return chat.Reasoning{
			Conversation: conv,
			Text:         func() string { return itemFn().Item.Text },
			Status: func() chat.Status {
				if itemFn().Item.Streaming {
					return chat.Running
				}
				return chat.Completed
			},
			Label:   func() string { return locales.SessionReasoning(cx) },
			Summary: func() string { return locales.SessionReasoning(cx) },
		}

	case protocol.TimelineAssistantMessage:
		always := func() bool { return true }
		return replyNode(cx, app, sessionID, itemFn, always, always)

	case protocol.TimelineToolCall:
		if e, ok := chatview.EventOf(row); ok && EventText(cx, app, row, e) != "" {
			return eventRow(cx, app, sessionID, itemFn, conv)
		}
		key := core.NewMemo(cx, func() string {
			return app.ActiveHostID.Get() + "/" + sessionID() + "/r:" + strconv.FormatInt(itemFn().Sequence, 10)
		}).Get
		hasOut := core.NewMemo(cx, func() bool { return hasToolOutput(itemFn().Item.Detail) }).Get
		output := func() string { return reviewdata.BesidesEdit(itemFn().Item.Detail) }
		edits := core.NewMemo(cx, func() bool { _, _, ok := reviewdata.ToolEdit(itemFn().Item.Detail); return ok }).Get
		logs := core.NewMemo(cx, func() bool { return output() != "" }).Get
		expanded := core.NewMemo(cx, func() bool { return app.Chat.Disclosure.Get()[key()] && hasOut() }).Get
		toolName := core.NewMemo(cx, func() string { return itemFn().Item.ToolName }).Get
		toolSum := core.NewMemo(cx, func() string { return reviewdata.ToolSummary(itemFn().Item.Detail) }).Get
		subagentID := core.NewMemo(cx, func() string { return reviewdata.ProviderSubagentFor(app, itemFn()) }).Get
		toggle := func(core.PressEvent) {
			if !core.Untracked(cx, hasOut) {
				return
			}
			next := !core.Untracked(cx, expanded)
			setDisclosure(app, core.Untracked(cx, key), next)
			if next {
				pinTurn(app, core.Untracked(cx, sessionID), core.Untracked(cx, itemFn).Sequence)
				conv.StopFollowing()
			}
		}
		return core.View{
			Style: core.Style{
				CornerRadius: 8,
				BorderWidth:  1,
				Overflow:     core.Hidden,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				motion.Button{
					LabelFunc: func() string {
						if status := theme.ToolStatusLabel(cx, itemFn().Item); status != "" {
							return toolName() + ", " + status
						}
						return toolName()
					},
					OnPress: toggle,
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Symmetric(8, 10),
						Gap:            8,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								theme.Icon(reviewdata.ToolIcon(row.Item.Detail), 14, colors.Muted),
								core.Text{
									ContentFunc: toolName,
									Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
								core.Text{
									ContentFunc: toolSum,
									MaxLines:    1,
									Style:       core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
								},
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
							Children: []core.Node{
								theme.ToolStatusMark(cx, func() protocol.TimelineItem { return itemFn().Item }),
								core.Show{
									When: func() bool { return subagentID() != "" },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											TestID:    "tool-open-subagent",
											Icon:      lucide.Workflow,
											Size:      22,
											LabelFunc: func() string { return locales.ToolOpenSubagent(cx) },
											OnPress: func() {
												r := itemFn()
												if id := reviewdata.ProviderSubagentFor(app, r); id != "" {
													app.OpenSubagentTranscript(r.SessionID, id)
												}
											},
										}
									},
								},
								motion.IconButton{
									TestID:    "tool-inspect-" + strings.ToLower(row.Item.ToolName),
									Icon:      lucide.Maximize2,
									Size:      22,
									LabelFunc: func() string { return locales.ToolInspectTitle(cx) },
									OnPress: func() {
										rCopy := itemFn()
										app.InspectedToolRow.Set(&rCopy)
									},
								},
							},
						},
					},
				},
				motion.Reveal{
					When: expanded,
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Borders: core.Edges{Top: 1}},
							StyleFunc: func() core.Style {
								return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
							},
							Children: []core.Node{
								core.Show{When: edits, Then: func(cx *core.Scope) core.Node {
									return toolDiff(cx, app, func() *protocol.ToolCallDetail { return itemFn().Item.Detail })
								}},
								core.Show{When: logs, Then: func(cx *core.Scope) core.Node {
									return core.View{Style: core.Style{Padding: core.All(10)}, Children: []core.Node{
										SelectableToolLog(cx, app, output, func() bool { return itemFn().Item.ToolStatus == protocol.ToolCallRunning }, conv),
									}}
								}},
							},
						}
					},
				},
			},
		}

	case protocol.TimelineTodo:
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.Each(func() []protocol.TodoItem { return itemFn().Item.Todos }, func(t protocol.TodoItem) string { return t.ID },
					func(cx *core.Scope, tItem func() protocol.TodoItem, _ func() int) core.Node {
						return core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								theme.IconOf(func() *core.SVG {
									if tItem().Status == "completed" {
										return lucide.CircleCheck()
									}
									return lucide.Circle()
								}, 14, func() core.Color {
									if tItem().Status == "completed" {
										return theme.StatusSuccess(cx.Dark())
									}
									return colors.Muted()
								}),
								core.Text{
									ContentFunc: func() string { return tItem().Content },
									Style:       core.Style{FontSize: 12.5},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
							},
						}
					}),
			},
		}

	case protocol.TimelineError:
		message := []core.Node{
			core.Text{
				ContentFunc: func() string { return TimelineErrorText(cx, itemFn().Item) },
				Style:       core.Style{FontSize: 12.5},
				StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
			},
		}
		// Error rows never change once appended, so the optional detail line is decided when the row is built.
		if target := state.RepairSetting(TimelineErrorText(cx, itemFn().Item)+" "+TimelineErrorDetail(cx, itemFn().Item), ""); target != "" {
			message = append(message, motion.Action{TestID: "chat-repair", TextFunc: func() string { return locales.TaskRepair(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonGhost, OnPress: func() { app.OpenSetting(target) }})
		}
		if TimelineErrorDetail(cx, itemFn().Item) != "" {
			message = append(message, core.Text{
				ContentFunc: func() string { return TimelineErrorDetail(cx, itemFn().Item) },
				Style:       core.Style{FontSize: 11.5},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			})
		}
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			StyleFunc: func() core.Style {
				return core.Style{BorderColor: theme.StatusDanger(cx.Dark())}
			},
			Children: []core.Node{
				theme.Icon(lucide.CircleAlert, 15, func() core.Color { return theme.StatusDanger(cx.Dark()) }),
				core.View{
					Style:    core.Style{Direction: core.Column, Gap: 2, FlexShrink: core.Shrink(1)},
					Children: message,
				},
			},
		}

	case protocol.TimelinePlugin:
		return pluginTimelineCard(cx, itemFn)

	case protocol.TimelineUsageResumed:
		return usageLimitResumedRow(cx)

	case protocol.TimelineCompaction:
		return compactionCard(cx, itemFn)

	case protocol.TimelineGoalTurn:
		return goalTurnRow(cx, itemFn)

	case protocol.TimelineGoalAchieved:
		return goalAchievedDivider(cx, itemFn)

	case protocol.TimelineVisual:
		return visualTimelineCard(cx, app, itemFn)

	case protocol.TimelineAutoReview:
		return autoReviewRow(cx, itemFn)

	case protocol.TimelinePromptCanceled:
		return promptCanceledRow(cx, itemFn)

	case protocol.TimelineRestack:
		return restackTimelineCard(cx, app, itemFn)

	case protocol.TimelineTurnInterrupted:
		return TurnInterruptedRow(cx, itemFn)

	default:
		return core.View{
			Style: core.Style{Padding: core.Symmetric(4, 8), AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return itemFn().Item.Text },
					Style:       core.Style{FontSize: 11.5},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
				},
			},
		}
	}
}

// hasToolOutput reports whether reviewdata.ToolOutput(d) would return a non-empty string without allocating or joining output buffers.
func hasToolOutput(d *protocol.ToolCallDetail) bool {
	if d == nil {
		return false
	}
	return d.Command != "" || d.OldString != "" || d.NewString != "" || d.Output != "" || d.ExitCode != nil || d.Content != "" || len(d.RawInput) > 0
}

var fileLinkPathByteTable = [256]bool{
	'-': true, '.': true, '/': true, '_': true,
	'0': true, '1': true, '2': true, '3': true, '4': true, '5': true, '6': true, '7': true, '8': true, '9': true,
	'A': true, 'B': true, 'C': true, 'D': true, 'E': true, 'F': true, 'G': true, 'H': true, 'I': true, 'J': true,
	'K': true, 'L': true, 'M': true, 'N': true, 'O': true, 'P': true, 'Q': true, 'R': true, 'S': true, 'T': true,
	'U': true, 'V': true, 'W': true, 'X': true, 'Y': true, 'Z': true,
	'a': true, 'b': true, 'c': true, 'd': true, 'e': true, 'f': true, 'g': true, 'h': true, 'i': true, 'j': true,
	'k': true, 'l': true, 'm': true, 'n': true, 'o': true, 'p': true, 'q': true, 'r': true, 's': true, 't': true,
	'u': true, 'v': true, 'w': true, 'x': true, 'y': true, 'z': true,
}

func isFileLinkPathByte(b byte) bool { return fileLinkPathByteTable[b] }

func isFileLinkExt(ext string) bool {
	switch ext {
	case "go", "ts", "tsx", "js", "jsx", "py", "rs", "md", "yaml", "yml", "json", "toml", "sh", "css", "html", "sql",
		"c", "h", "cc", "cpp", "hpp", "cs", "m", "mm", "swift", "kt", "kts", "java", "rb", "php", "lua", "dart", "vue", "svelte", "scss", "proto", "xml", "txt":
		return true
	}
	return false
}

func isValidFileLinkToken(tok string) bool {
	if len(tok) < 4 {
		return false
	}
	file := tok
	// Skip scanning for a line/range suffix if the trailing byte is not a digit.
	if last := tok[len(tok)-1]; last >= '0' && last <= '9' {
		file, _ = chatview.SplitPlace(tok)
	}
	dot := strings.LastIndexByte(file, '.')
	if dot <= 0 || !isFileLinkExt(file[dot+1:]) {
		return false
	}
	for i := 0; i < dot; i++ {
		if !isFileLinkPathByte(file[i]) {
			return false
		}
	}
	return true
}

func ExtractFileLinkTokens(text string) []string {
	if len(text) < 6 {
		return nil
	}
	pos := strings.IndexByte(text, '`')
	if pos < 0 {
		return nil
	}
	var buf [8]string
	n := 0
	rawMatches := 0
	for pos < len(text) && rawMatches < 8 {
		next := strings.IndexByte(text[pos+1:], '`')
		if next < 0 {
			break
		}
		closeIdx := pos + 1 + next
		tok := text[pos+1 : closeIdx]
		if isValidFileLinkToken(tok) {
			rawMatches++
			if !strings.HasPrefix(tok, "http") {
				dup := false
				for i := 0; i < n; i++ {
					if buf[i] == tok {
						dup = true
						break
					}
				}
				if !dup {
					buf[n] = tok
					n++
				}
			}
			// Resume search after the closing backtick (matching FindAllStringSubmatch non-overlapping consumption).
			rem := strings.IndexByte(text[closeIdx+1:], '`')
			if rem < 0 {
				break
			}
			pos = closeIdx + 1 + rem
			continue
		}
		// Closing backtick could be the opening backtick of the next span.
		pos = closeIdx
	}
	if n == 0 {
		return nil
	}
	out := make([]string, n)
	copy(out, buf[:n])
	return out
}
