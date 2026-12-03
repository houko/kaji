package workspace

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// prActivityPanel shows a pull request's checks one per row and its GitHub-style timeline: reviews with the threads submitted with them, standalone threads with their file position and resolution, and comments. Each item can be added to the chat composer as context, as Paseo's pull-request-panel does. Threads can be replied to, resolved and reopened, and several selected threads can be queued for the agent as one prompt (Orca's checks panel); the review form submits a comment, approval or change request (T3 Code's PullRequestReviewForm).
func prActivityPanel(cx *core.Scope, app *state.AppState, pr protocol.PullRequestInfo) core.Node {
	colors := ui.ColorsOf(cx)
	timeline := core.NewSignalFunc(cx, (*protocol.PRTimeline)(nil), nil)
	loadErr := core.NewSignal(cx, "")
	loading := core.NewSignal(cx, true)
	selected := core.NewSignalFunc(cx, map[string]bool(nil), nil)
	replyThread := core.NewSignal(cx, "")
	replyText := core.NewSignal(cx, "")
	pendingThreads := core.NewSignalFunc(cx, map[string]bool(nil), nil)
	reviewOpen := core.NewSignal(cx, false)
	reviewBody := core.NewSignal(cx, "")
	reviewEvent := core.NewSignal(cx, protocol.PRReviewComment)
	submittingReview := core.NewSignal(cx, false)

	// reload refetches the timeline after a write; the current one stays visible meanwhile.
	reload := func() {
		ws := app.SelectedWorkspace()
		if ws == nil {
			return
		}
		app.LoadPRTimeline(ws.Cwd, pr.Number, func(tl *protocol.PRTimeline, err error) {
			loading.Set(false)
			if err != nil {
				loadErr.Set(err.Error())
				return
			}
			loadErr.Set("")
			timeline.Set(tl)
		})
	}
	reload()
	entries := core.NewMemoFunc(cx, func() []protocol.PRTimelineEntry {
		tl := timeline.Get()
		if tl == nil {
			return nil
		}
		return protocol.BuildPRTimeline(tl.Items)
	}, nil)
	setPending := func(threadID string, on bool) {
		next := map[string]bool{}
		for k, v := range pendingThreads.GetUntracked() {
			next[k] = v
		}
		if on {
			next[threadID] = true
		} else {
			delete(next, threadID)
		}
		pendingThreads.Set(next)
	}
	toggleSelected := func(threadID string, on bool) {
		next := map[string]bool{}
		for k, v := range selected.GetUntracked() {
			next[k] = v
		}
		if on {
			next[threadID] = true
		} else {
			delete(next, threadID)
		}
		selected.Set(next)
	}
	setResolved := func(th protocol.PRThread, resolved bool) {
		prev := timeline.GetUntracked()
		timeline.Set(state.WithPRThreadResolved(prev, th.ID, resolved))
		setPending(th.ID, true)
		app.SetPRThreadResolved(pr.Number, th.ID, resolved, func(err error) {
			setPending(th.ID, false)
			if err != nil {
				timeline.Set(prev)
				return
			}
			reload()
		})
	}
	sendReply := func(th protocol.PRThread) {
		text := strings.TrimSpace(replyText.GetUntracked())
		if text == "" {
			return
		}
		prev := timeline.GetUntracked()
		timeline.Set(state.WithPRThreadReply(prev, th.ID, text, time.Now()))
		replyThread.Set("")
		replyText.Set("")
		setPending(th.ID, true)
		app.ReplyToPRThread(pr.Number, th.ID, text, func(err error) {
			setPending(th.ID, false)
			if err != nil {
				timeline.Set(prev)
				replyThread.Set(th.ID)
				replyText.Set(text)
				return
			}
			reload()
		})
	}
	selectedThreads := func() []protocol.PRThread {
		sel := selected.GetUntracked()
		var out []protocol.PRThread
		for _, e := range entries.GetUntracked() {
			if e.Thread != nil && sel[e.Thread.ID] {
				out = append(out, *e.Thread)
			}
			for _, th := range e.Threads {
				if sel[th.ID] {
					out = append(out, th)
				}
			}
		}
		return out
	}
	queueForAgent := func() {
		threads := selectedThreads()
		if len(threads) == 0 {
			return
		}
		prompt := state.PRThreadsPrompt(pr, threads, diffContents(app))
		selected.Set(nil)
		app.ActivePane.Set(state.PaneChat)
		app.SendPrompt(prompt)
		app.NotifyInfo(locales.GitPRQueued(cx, len(threads)))
	}
	submitReview := func() {
		req := protocol.ForgePRReviewRequest{Number: pr.Number, Event: reviewEvent.GetUntracked(), Body: reviewBody.GetUntracked()}
		submittingReview.Set(true)
		app.SubmitPRReview(req, func(err error) {
			submittingReview.Set(false)
			if err != nil {
				return
			}
			reviewOpen.Set(false)
			reviewBody.Set("")
			reviewEvent.Set(protocol.PRReviewComment)
			app.NotifyInfo(locales.GitPRReviewSubmitted(cx))
			reload()
		})
	}

	attachButton := func(testID, name, key string, text func() string) core.Node {
		return ui.IconButton{
			TestID:    testID,
			Icon:      lucide.MessageSquarePlus,
			Size:      22,
			LabelFunc: func() string { return locales.GitPRAddToChat(cx) },
			OnPress: func() {
				app.AttachPRContext(name, key, text())
				app.NotifyInfo(locales.GitPRAddToChat(cx) + ": " + name)
			},
		}
	}

	sectionTitle := func(text func() string) core.Node {
		return ui.Textf(text, 11.5, ui.Semibold, colors.Muted)
	}

	checkRow := func(cx *core.Scope, c protocol.CICheck) core.Node {
		st := state.CheckState(c)
		children := []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					switch st {
					case "success":
						return core.Style{Background: theme.DotSuccess(cx.Dark())}
					case "failure":
						return core.Style{Background: theme.DotDanger(cx.Dark())}
					default:
						return core.Style{Background: theme.DotRunning(cx.Dark())}
					}
				},
			},
			core.Text{
				Content:   c.Name,
				MaxLines:  1,
				Style:     core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
			},
			ui.Text(st, 11, ui.Regular, colors.Muted),
		}
		if st == "failure" {
			children = append(children, attachButton("btn-pr-check-attach-"+c.Name, c.Name, fmt.Sprintf("pr:%d:check:%s", pr.Number, c.Name), func() string { return state.PRCheckContext(pr, c) }))
		}
		if c.URL != "" {
			children = append(children, ui.IconButton{
				Icon:  lucide.ExternalLink,
				Size:  22,
				Label: c.Name,
				OnPress: func() {
					cx.OpenURL(c.URL, nil)
				},
			})
		}
		return core.View{
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(2, 0), MinHeight: core.Pt(24)},
			Children: children,
		}
	}

	reviewBadge := func(cx *core.Scope, stateName string) core.Node {
		switch stateName {
		case "approved":
			return ui.Badge{TextFunc: func() string { return locales.GitPRReviewApproved(cx) }, Variant: ui.BadgeSuccess}
		case "changes_requested":
			return ui.Badge{TextFunc: func() string { return locales.GitPRReviewChangesRequested(cx) }, Variant: ui.BadgeDanger}
		default:
			return ui.Badge{TextFunc: func() string { return locales.GitPRReviewCommented(cx) }}
		}
	}

	itemHeader := func(cx *core.Scope, it protocol.PRTimelineItem, extra ...core.Node) core.Node {
		children := []core.Node{
			ui.Text(it.Author, 12, ui.Semibold, colors.Text),
		}
		if it.Kind == "review" {
			children = append(children, reviewBadge(cx, it.ReviewState))
		}
		children = append(children, core.View{Style: core.Style{FlexGrow: 1}})
		if !it.CreatedAt.IsZero() {
			children = append(children, ui.Text(it.CreatedAt.Local().Format("Jan 2 15:04"), 11, ui.Regular, colors.Muted))
		}
		children = append(children, extra...)
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: children}
	}

	body := func(text string) core.Node {
		return core.Text{
			Content:   strings.TrimSpace(text),
			MaxLines:  8,
			Style:     core.Style{FontSize: 12, LineHeightMultiple: 1.4},
			StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
		}
	}

	card := func(testID string, children ...core.Node) core.Node {
		return core.View{
			TestID: testID,
			Style:  core.Style{Gap: 6, Padding: core.All(8), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
			},
			Children: children,
		}
	}

	replyComposer := func(cx *core.Scope, th protocol.PRThread) core.Node {
		return core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				ui.Input{
					TestID:          "pr-thread-reply-input-" + th.ID,
					Value:           replyText.Get,
					OnChange:        replyText.Set,
					Multiline:       true,
					PlaceholderFunc: func() string { return locales.GitPRThreadReplyPlaceholder(cx) },
					Label:           locales.GitPRThreadReply(cx),
					Style:           core.Style{MinHeight: core.Pt(56)},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6},
					Children: []core.Node{
						ui.Button{
							TextFunc: func() string { return locales.ActionCancel(cx) },
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress: func() {
								replyThread.Set("")
								replyText.Set("")
							},
						},
						ui.Button{
							TestID:   "btn-pr-thread-send-" + th.ID,
							TextFunc: func() string { return locales.GitPRThreadSend(cx) },
							Icon:     lucide.Send,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return strings.TrimSpace(replyText.Get()) == "" },
							OnPress:  func() { sendReply(th) },
						},
					},
				},
			},
		}
	}

	threadActions := func(cx *core.Scope, th protocol.PRThread) core.Node {
		busy := func() bool { return pendingThreads.Get()[th.ID] }
		resolve := ui.Button{
			TestID:   "btn-pr-thread-resolve-" + th.ID,
			TextFunc: func() string { return locales.GitPRThreadResolve(cx) },
			Icon:     lucide.CircleCheck,
			Variant:  ui.ButtonGhost,
			Size:     ui.SizeSmall,
			Disabled: busy,
			OnPress:  func() { setResolved(th, true) },
		}
		if th.IsResolved {
			resolve = ui.Button{
				TestID:   "btn-pr-thread-unresolve-" + th.ID,
				TextFunc: func() string { return locales.GitPRThreadUnresolve(cx) },
				Icon:     lucide.RotateCcw,
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				Disabled: busy,
				OnPress:  func() { setResolved(th, false) },
			}
		}
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
			Children: []core.Node{
				ui.Button{
					TestID:   "btn-pr-thread-reply-" + th.ID,
					TextFunc: func() string { return locales.GitPRThreadReply(cx) },
					Icon:     lucide.Reply,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					Disabled: busy,
					OnPress: func() {
						if replyThread.GetUntracked() != th.ID {
							replyText.Set("")
						}
						replyThread.Set(th.ID)
					},
				},
				resolve,
			},
		}
	}

	threadView := func(cx *core.Scope, th protocol.PRThread) core.Node {
		head := []core.Node{
			ui.Checkbox{
				TestID:    "pr-thread-select-" + th.ID,
				Checked:   func() bool { return selected.Get()[th.ID] },
				OnChange:  func(on bool) { toggleSelected(th.ID, on) },
				LabelFunc: func() string { return locales.GitPRThreadSelect(cx) },
			},
			ui.Icon(lucide.FileCode, 12, colors.Muted),
			core.Text{
				Content:   state.PRLocation(th.Path, th.StartLine, th.Line),
				MaxLines:  1,
				Style:     core.Style{FontSize: 11.5, FontFamily: core.FontMonospace, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
		}
		if th.IsResolved {
			head = append(head, ui.Badge{TextFunc: func() string { return locales.GitPRThreadResolved(cx) }, Variant: ui.BadgeSuccess})
		}
		if th.IsOutdated {
			head = append(head, ui.Badge{TextFunc: func() string { return locales.GitPRThreadOutdated(cx) }, Variant: ui.BadgeWarn})
		}
		name := state.PRLocation(th.Path, th.StartLine, th.Line)
		head = append(head, attachButton("btn-pr-thread-attach-"+th.ID, name, fmt.Sprintf("pr:%d:%s", pr.Number, th.ID), func() string { return state.PRThreadContext(pr, th) }))
		children := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: head}}
		for _, c := range th.Comments {
			style := core.Style{Gap: 3, Padding: core.Edges{Left: 10}, Borders: core.Edges{Left: 2}}
			if strings.HasPrefix(c.ID, "pending:") {
				style.Opacity = core.Alpha(0.6)
			}
			children = append(children, core.View{
				Style: style,
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}}
				},
				Children: []core.Node{itemHeader(cx, c), body(c.Body)},
			})
		}
		children = append(children, core.Show{
			When: func() bool { return replyThread.Get() == th.ID },
			Then: func(cx *core.Scope) core.Node { return replyComposer(cx, th) },
			Else: func(cx *core.Scope) core.Node { return threadActions(cx, th) },
		})
		return core.View{
			TestID: "pr-thread-" + th.ID,
			Style:  core.Style{Gap: 6, Padding: core.All(8), CornerRadius: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset()}
			},
			Children: children,
		}
	}

	entryView := func(cx *core.Scope, e protocol.PRTimelineEntry) core.Node {
		switch e.Kind {
		case "thread":
			return card("pr-entry-"+e.ID, threadView(cx, *e.Thread))
		default:
			it := *e.Item
			children := []core.Node{
				itemHeader(cx, it, attachButton("btn-pr-item-attach-"+it.ID, it.Author, fmt.Sprintf("pr:%d:%s", pr.Number, it.ID), func() string { return state.PRActivityContext(pr, it) })),
			}
			if strings.TrimSpace(it.Body) != "" {
				children = append(children, body(it.Body))
			}
			for _, th := range e.Threads {
				children = append(children, threadView(cx, th))
			}
			return card("pr-entry-"+e.ID, children...)
		}
	}

	// entryKey changes with a thread's resolution and replies, so an entry re-renders after an optimistic update or a reload.
	entryKey := func(e protocol.PRTimelineEntry) string {
		key := e.ID
		threads := e.Threads
		if e.Thread != nil {
			threads = append(threads, *e.Thread)
		}
		for _, th := range threads {
			key += fmt.Sprintf("|%s:%t:%d", th.ID, th.IsResolved, len(th.Comments))
		}
		return key
	}

	reviewForm := func(cx *core.Scope) core.Node {
		return core.View{
			TestID: "pr-review-form",
			Style:  core.Style{Gap: 6, Padding: core.All(8), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
			},
			Children: []core.Node{
				ui.Input{
					TestID:          "pr-review-body",
					Value:           reviewBody.Get,
					OnChange:        reviewBody.Set,
					Multiline:       true,
					PlaceholderFunc: func() string { return locales.GitPRReviewBodyPlaceholder(cx) },
					Label:           locales.GitPRReview(cx),
					Style:           core.Style{MinHeight: core.Pt(64)},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 6},
					Children: []core.Node{
						ui.Select[string]{
							TestID:   "pr-review-event",
							Style:    core.Style{Width: core.Pt(150), Height: core.Pt(28), FontSize: 12},
							Value:    reviewEvent.Get,
							OnChange: reviewEvent.Set,
							Label:    locales.GitPRReview(cx),
							Options: []ui.Option[string]{
								{Value: protocol.PRReviewComment, Label: locales.GitPRReviewEventComment(cx)},
								{Value: protocol.PRReviewApprove, Label: locales.GitPRReviewEventApprove(cx)},
								{Value: protocol.PRReviewRequestChanges, Label: locales.GitPRReviewEventRequestChanges(cx)},
							},
						},
						ui.Button{
							TestID:   "btn-pr-review-submit",
							TextFunc: func() string { return locales.GitPRReviewSubmit(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Busy:     submittingReview.Get,
							Disabled: func() bool {
								// Approving needs no summary; a comment or change request does (inline comments go through the diff pane).
								return reviewEvent.Get() != protocol.PRReviewApprove && strings.TrimSpace(reviewBody.Get()) == ""
							},
							OnPress: submitReview,
						},
					},
				},
			},
		}
	}

	activityHeader := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(26)},
		Children: []core.Node{
			sectionTitle(func() string { return locales.GitPRActivity(cx) }),
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{
				When: func() bool { return len(selected.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.Button{
						TestID:   "btn-pr-queue-agent",
						TextFunc: func() string { return locales.GitPRQueueForAgent(cx, len(selected.Get())) },
						Icon:     lucide.Bot,
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  queueForAgent,
					}
				},
			},
			ui.Button{
				TestID:   "btn-pr-review",
				TextFunc: func() string { return locales.GitPRReview(cx) },
				Icon:     lucide.ListChecks,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { reviewOpen.Update(func(v bool) bool { return !v }) },
			},
		},
	}

	return core.View{
		TestID: "git-pr-activity",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(pr.Checks) > 0 },
				Then: func(cx *core.Scope) core.Node {
					rows := []core.Node{sectionTitle(func() string { return fmt.Sprintf("%s (%d)", locales.GitPRChecks(cx), len(pr.Checks)) })}
					for _, c := range pr.Checks {
						rows = append(rows, checkRow(cx, c))
					}
					return core.View{TestID: "git-pr-checks", Style: core.Style{Gap: 2}, Children: rows}
				},
			},
			activityHeader,
			core.Show{
				When: reviewOpen.Get,
				Then: reviewForm,
			},
			core.Show{
				When: loading.Get,
				Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string { return locales.GitPRActivityLoading(cx) }, 12, ui.Regular, colors.Muted)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return loadErr.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return ui.Textf(loadErr.Get, 12, ui.Regular, func() core.Color { return theme.StatusDanger(cx.Dark()) })
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(entries.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return ui.Textf(func() string { return locales.GitPRActivityEmpty(cx) }, 12, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "git-pr-timeline",
										Style:  core.Style{Gap: 6},
										Children: []core.Node{
											core.Each(entries.Get, entryKey,
												func(cx *core.Scope, eFn func() protocol.PRTimelineEntry, _ func() int) core.Node {
													return entryView(cx, eFn())
												}),
										},
									}
								},
							}
						},
					}
				},
			},
		},
	}
}

// untrustedWorkspaceBanner names the fork a checkout came from and offers to allow its scripts, as Paseo's workspace automation gate does.
func untrustedWorkspaceBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "untrusted-workspace-banner",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(6, 14),
			Borders:        core.Edges{Bottom: 1},
			Gap:            10,
			FlexShrink:     core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1)},
				Children: []core.Node{
					ui.Icon(lucide.ShieldAlert, 14, func() core.Color { return core.RGB(0xd97706) }),
					ui.Textf(func() string {
						ws := app.SelectedWorkspace()
						if ws == nil || ws.UntrustedSource == nil {
							return ""
						}
						return locales.WorkspaceUntrustedBanner(cx, strconv.Itoa(ws.UntrustedSource.Number), ws.UntrustedSource.HeadRepository)
					}, 12, ui.Medium, colors.Text),
				},
			},
			ui.Button{
				TestID:   "btn-trust-workspace",
				TextFunc: func() string { return locales.WorkspaceTrustAction(cx) },
				Icon:     lucide.ShieldCheck,
				Variant:  ui.ButtonSecondary,
				Size:     ui.SizeSmall,
				OnPress: func() {
					if ws := app.SelectedWorkspace(); ws != nil {
						app.TrustWorkspace(ws.ID)
					}
				},
			},
		},
	}
}
