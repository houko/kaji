package workspace

import (
	"encoding/base64"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionConversation is one session's transcript as a chat view lays it out, shared by the main chat and the session split: the timeline of the session sessionID names, its history window, the turns the reader opened, and the rows and prompts that loading older history and the outline rail scroll to.
type SessionConversation struct {
	App       *state.AppState
	SessionID func() string
	Conv      *chat.ConversationState
	// Timeline is the session's rows and View its history window, nil without a session.
	Timeline *core.Memo[[]protocol.TimelineRow]
	View     *core.Memo[*state.TimelineView]
	// Prompts are the user messages, for the outline rail.
	Prompts     *core.Memo[[]protocol.TimelineRow]
	projected   *core.Memo[[]chatview.Entry]
	projHost    string
	projSession string
	// Turns the reader opened, by session and prompt sequence.
	expandedTurns *core.Signal[map[string]bool]
	// held names the turns that stay unfolded once they end, as the reader left the end of the transcript.
	held *core.Signal[heldTurns]
	// reading is where the unread part begins.
	reading *readingPlace
	// rowRefs locate rendered rows so jumping to a prompt can reveal one; promptRefs are the user messages on screen, by sequence, for the outline rail to scroll to.
	RowRefs    map[int64]*core.Ref
	PromptRefs map[int64]*core.Ref
}

// heldTurns are the turns that keep their rows until the reader is back at the end of the transcript, so nothing they read folds away or moves: the turn that ran as they left the end, and every later one.
type heldTurns struct {
	// session is whose turns they are, empty while none are held.
	session string
	// last is the sequence of the last row as the reader left the end, and running whether its turn still ran.
	last    int64
	running bool
}

// holds reports whether the turn of session id between the prompt with sequence host and the row with sequence last stays unfolded.
func (h heldTurns) holds(id string, host, last int64) bool {
	return h.session != "" && h.session == id && (host > h.last || h.running && last >= h.last)
}

func NewSessionConversation(cx *core.Scope, app *state.AppState, sessionID func() string, conv *chat.ConversationState) *SessionConversation {
	c := &SessionConversation{
		App:           app,
		SessionID:     sessionID,
		Conv:          conv,
		expandedTurns: app.Chat.Disclosure,
		held:          core.NewSignal(cx, heldTurns{}),
		RowRefs:       make(map[int64]*core.Ref),
		PromptRefs:    map[int64]*core.Ref{},
	}
	c.Timeline = core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if id := sessionID(); id != "" {
			return app.TimelineSignal(id).Get()
		}
		return nil
	}, nil)
	c.View = core.NewMemo(cx, func() *state.TimelineView {
		if id := sessionID(); id != "" {
			return app.TimelineView(id)
		}
		return nil
	})
	// A jump to a prompt reveals its row once the rows that reach back to it mount, and stops following the end so a streaming reply does not pull the transcript away from it.
	cx.Effect(func() {
		v := c.View.Get()
		if v == nil {
			return
		}
		seq := v.RevealSeq.Get()
		if seq == 0 {
			return
		}
		// Reveal after the commit that mounts the rows the reveal targets.
		cx.Post(func() {
			if ref := c.RowRefs[seq]; ref != nil {
				conv.StopFollowing()
				ref.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart})
			}
			v.RevealSeq.Set(0)
		})
	})
	c.projected = core.NewMemoFunc(cx, func() []chatview.Entry {
		id := sessionID()
		host := app.ActiveHostID.Get()
		c.projHost = host
		c.projSession = id
		open, held := c.expandedTurns.Get(), c.held.Get()
		// Find reaches folded turns: while it has a query every turn shows its rows.
		searching := conv.SearchOpen() && conv.Search().Query() != ""
		var turnOpen func(int64) bool
		var groupClosed func(string) bool
		if searching {
			turnOpen = func(int64) bool { return true }
		} else if len(open) > 0 {
			draftKey := app.Chat.SessionDraftKey(id)
			prefix := host + "/" + id + "/"
			turnOpen = func(seq int64) bool { return open[turnKey(draftKey, seq)] }
			groupClosed = func(k string) bool { return open[prefix+k] }
		}
		var holdsFn func(int64, int64) bool
		if held.session != "" && held.session == id {
			holdsFn = func(hostSeq, last int64) bool { return held.holds(id, hostSeq, last) }
		}
		return chatview.ProjectReading(c.Timeline.Get(), chatview.ParseDisplay(app.Chat.Display.Get()), c.Running(), turnOpen, groupClosed, holdsFn)
	}, nil)
	cx.Effect(func() {
		id, held := sessionID(), heldTurns{}
		if !conv.AtLatest() && id != "" && len(c.Timeline.Get()) > 0 {
			if held = c.held.GetUntracked(); held.session != id {
				cx.Untrack(func() {
					held = heldTurns{session: id, last: chatview.LastSequence(c.projected.Get()), running: c.Running()}
				})
			}
		}
		c.held.Set(held)
	})
	c.reading = newReadingPlace(cx, c)
	var (
		prevPrompts       []protocol.TimelineRow
		prevPromptSession string
		prevPromptApply   uint64
		prevPromptSeq     uint64
	)
	c.Prompts = core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		id := sessionID()
		rows := c.Timeline.Get()
		// O(1) fast path for streaming assistant/tool chunks via applyStreamEvent.
		if prevPrompts != nil && id != "" && id == prevPromptSession {
			if applySeq, promptSeq, _, ok := app.TimelineStreamCounters(id, rows); ok && applySeq != prevPromptApply && promptSeq == prevPromptSeq {
				prevPromptApply = applySeq
				return prevPrompts
			}
		}
		// Zero-allocation fallback for direct Signal.Set updates without prompt changes.
		if prevPrompts != nil {
			matched := 0
			same := true
			for i := range rows {
				r := &rows[i]
				if r.Item.Type == protocol.TimelineUserMessage && strings.TrimSpace(r.Item.Text) != "" {
					if matched >= len(prevPrompts) || prevPrompts[matched].Sequence != r.Sequence || prevPrompts[matched].Item.Text != r.Item.Text {
						same = false
						break
					}
					matched++
				}
			}
			if same && matched == len(prevPrompts) {
				prevPromptSession = id
				if applySeq, promptSeq, _, ok := app.TimelineStreamCounters(id, rows); ok {
					prevPromptApply = applySeq
					prevPromptSeq = promptSeq
				} else {
					prevPromptApply = 0
					prevPromptSeq = 0
				}
				return prevPrompts
			}
		}
		prevPrompts = chatview.Prompts(rows)
		prevPromptSession = id
		if applySeq, promptSeq, _, ok := app.TimelineStreamCounters(id, rows); ok {
			prevPromptApply = applySeq
			prevPromptSeq = promptSeq
		} else {
			prevPromptApply = 0
			prevPromptSeq = 0
		}
		return prevPrompts
	}, timelinePromptsEqual)
	return c
}

type ChatEntryKey struct {
	Host    string
	Session string
	Key     string
}

func timelinePromptsEqual(a, b []protocol.TimelineRow) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || &a[0] == &b[0] {
		return true
	}
	for i := range a {
		if a[i].Sequence != b[i].Sequence || a[i].Item.Text != b[i].Item.Text {
			return false
		}
	}
	return true
}

func turnKey(sessionID string, seq int64) string { return sessionID + ":" + strconv.FormatInt(seq, 10) }

// Session is the session the conversation shows, or nil (tracked).
func (c *SessionConversation) Session() *protocol.SessionSnapshot {
	return c.App.Session(c.SessionID())
}

// Running reports whether the session is running a turn (tracked).
func (c *SessionConversation) Running() bool {
	ag := c.Session()
	return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
}

// working reports whether the session runs without waiting on a permission or a question, when the transcript shows that it works (tracked).
func (c *SessionConversation) Working() bool {
	ag := c.Session()
	return c.Running() && len(ag.PendingPermissions) == 0 && len(ag.PendingQuestions) == 0
}

// unread reports whether the session's history has not been read yet, so that a transcript without rows says nothing (tracked).
func (c *SessionConversation) Unread() bool {
	v := c.View.Get()
	return v != nil && !v.Loaded.Get()
}

// historyLoading shows that an unread history is on its way, once that takes long enough to notice. A lost connection and a failed read have a notice of their own.
func (c *SessionConversation) HistoryLoading(cx *core.Scope, tint func() core.Color) core.Node {
	slow := core.NewSignal(cx, false)
	cx.Effect(func() {
		// The wait starts over when the chat turns to another session.
		c.View.Get()
		slow.Set(false)
		cx.AfterFunc(200*time.Millisecond, func() { slow.Set(true) })
	})
	return core.Show{When: func() bool {
		v, conn := c.View.Get(), c.App.ConnStatus.Get()
		return slow.Get() && v != nil && v.Status.Get() == state.TimelineSynced && (conn == "connected" || conn == "")
	}, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "timeline-loading", Style: core.Style{Padding: core.Symmetric(48, 24), AlignItems: core.AlignCenter}, Children: []core.Node{
			ui.Spinner{Size: 20, LineWidth: 2, Tint: tint, LabelFunc: func() string { return locales.TimelineLoading(cx) }},
		}}
	}}
}

func setDisclosure(app *state.AppState, key string, on bool) {
	app.Chat.Disclosure.Update(func(m map[string]bool) map[string]bool { next := maps.Clone(m); next[key] = on; return next })
}

func pinTurn(app *state.AppState, session string, sequence int64) {
	rows := app.TimelineSignal(session).GetUntracked()
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Sequence <= sequence && chatview.IsTurnTrigger(rows[i]) {
			setDisclosure(app, turnKey(app.Chat.SessionDraftKey(session), rows[i].Sequence), true)
			return
		}
	}
}

func (c *SessionConversation) toggleTurn(seq int64) {
	k := turnKey(c.App.Chat.SessionDraftKey(core.Untracked(c.App.Scope, c.SessionID)), seq)
	c.expandedTurns.Update(func(m map[string]bool) map[string]bool {
		next := make(map[string]bool, len(m)+1)
		for key, v := range m {
			next[key] = v
		}
		next[k] = !m[k]
		return next
	})
}

// JumpToPrompt scrolls the user message with sequence seq into view, and stops following the end so a streaming reply leaves it there.
func (c *SessionConversation) JumpToPrompt(seq int64) {
	if ref := c.PromptRefs[seq]; ref != nil {
		c.Conv.StopFollowing()
		ref.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart, Animated: true, Margin: core.Edges{Top: 12}})
	}
}

// followPromptKeys goes to the previous or the next prompt when the keys for it are pressed while the conversation is the one of pane.
func (c *SessionConversation) followPromptKeys(cx *core.Scope, pane string) {
	cx.Effect(func() {
		if step := c.App.Shell.StepPrompt.Get(); step.Pane == pane && step.By != 0 {
			cx.Untrack(func() {
				c.App.Shell.StepPrompt.Set(state.PromptStep{})
				c.stepPrompt(step.By)
			})
		}
	})
}

// promptMargin is the room left above a prompt that was gone to.
const promptMargin core.Points = 12

// stepPrompt puts the next prompt in direction by at the top of the view: before the first one that is loaded it goes to the start, which loads older turns, and after the last one to the end, which it follows again.
func (c *SessionConversation) stepPrompt(by int) {
	view, ok := c.Conv.Scroll().Bounds()
	content, laid := c.Conv.Scroll().ContentBounds()
	if !ok || !laid {
		return
	}
	var refs []*core.Ref
	var tops []core.Points
	for _, p := range c.Prompts.GetUntracked() {
		if ref := c.PromptRefs[p.Sequence]; ref != nil {
			if b, ok := ref.Bounds(); ok {
				refs, tops = append(refs, ref), append(tops, b.Origin.Y)
			}
		}
	}
	top := view.Origin.Y + promptMargin
	switch i := promptStep(tops, top, by); {
	case i < 0:
		c.Conv.StopFollowing()
		c.Conv.Scroll().ScrollTo(core.Point{}, false)
	case i == len(tops) || by > 0 && content.Origin.Y+content.Size.Height-tops[i]+promptMargin <= view.Size.Height:
		// All that follows fits on the screen, so the prompt cannot get to the top.
		c.Conv.JumpToLatest()
	default:
		c.Conv.StopFollowing()
		refs[i].Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart, Margin: core.Edges{Top: promptMargin}})
	}
}

// promptStep is which of the prompts, whose tops are given in order, comes next in direction by from top: -1 before the first one and len(tops) after the last. The one at top itself is where the reader is.
func promptStep(tops []core.Points, top core.Points, by int) int {
	const slack = 2
	if by > 0 {
		for i, y := range tops {
			if y > top+slack {
				return i
			}
		}
		return len(tops)
	}
	for i := len(tops) - 1; i >= 0; i-- {
		if tops[i] < top-slack {
			return i
		}
	}
	return -1
}

// Viewport renders the transcript in a chat.Conversation with its sync status floating over it and, while outline holds, the prompt outline rail; empty is what a chat without rows shows.
func (c *SessionConversation) Viewport(cx *core.Scope, testID string, contentWidth core.Points, empty func(cx *core.Scope) core.Node, outline func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	app := c.App
	return core.View{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			chat.Conversation{
				TestID:       testID,
				State:        c.Conv,
				ContentWidth: contentWidth,
				JumpLabel:    locales.ChatJumpToLatest(cx),
				// Scrolling near the start loads older turns, and the scroll view's anchoring keeps the turn the reader is on in place as they are put before it.
				OnLoadMoreAtStart: func() { app.LoadOlderTimeline(core.Untracked(cx, c.SessionID)) },
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(c.Timeline.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Show{When: c.Unread, Then: func(cx *core.Scope) core.Node { return c.HistoryLoading(cx, colors.Muted) }, Else: empty}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 14, Padding: core.Symmetric(16, 16)},
								Children: []core.Node{
									timelineHistoryStart(cx, app, c.SessionID, c.View.Get),
									ruleBasis(cx, app, c.SessionID),
									core.EachFunc(c.projected.Get, func(e chatview.Entry) ChatEntryKey {
										return ChatEntryKey{
											Host:    c.projHost,
											Session: c.projSession,
											Key:     e.Key,
										}
									}, equalChatEntry,
										func(cx *core.Scope, item func() chatview.Entry, _ func() int) core.Node {
											return c.entryNode(cx, item)
										}),
									// Working indicator when session is actively running (hidden while paused on permission/question prompts)
									core.Show{
										When: c.Working,
										Then: func(cx *core.Scope) core.Node {
											step := core.NewMemo(cx, func() string { return chatview.CurrentStep(c.Timeline.Get()) }).Get
											// The title of the group the session is at names the step and spins. A call that still runs in an earlier group is not in that title.
											named := core.NewMemo(cx, func() bool {
												entries := c.projected.Get()
												if len(entries) == 0 || !entries[len(entries)-1].Live {
													return false
												}
												return step() == "" || step() == chatview.LatestStep(entries[len(entries)-1].Calls)
											}).Get
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 2)},
												Children: []core.Node{
													core.Show{When: func() bool { return !named() }, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 14} }},
													core.Text{ContentFunc: func() string {
														if !named() && step() != "" {
															return step()
														}
														return locales.SessionStatusRunning(cx)
													}, MaxLines: 1, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 12.5}, StyleFunc: theme.Colored(colors.Muted)},
													turnElapsed(cx, app, c.Session),
												},
											}
										},
									},
								},
							}
						},
					},
				},
			},
			timelineSyncStatus(cx, app, c.SessionID, c.View.Get),
			browserMini(cx, app, c.SessionID),
			// Prompt outline rail (wide layouts only, as Paseo's web rail)
			core.Show{
				When: func() bool { return app.Chat.OutlineEnabled.Get() && outline() && len(c.Prompts.Get()) >= 2 },
				Then: func(cx *core.Scope) core.Node { return chatOutlineRail(cx, c.Prompts.Get, c.JumpToPrompt) },
			},
		},
	}
}

// turnElapsed counts how long the session's turn has run, by the second. It is absent when the host does not say when the turn started.
func turnElapsed(cx *core.Scope, app *state.AppState, session func() *protocol.SessionSnapshot) core.Node {
	startedAt := func() *time.Time {
		if ag := session(); ag != nil {
			return ag.TurnStartedAt
		}
		return nil
	}
	return core.Show{When: func() bool { return startedAt() != nil }, Then: func(cx *core.Scope) core.Node {
		colors, now := ui.ColorsOf(cx), EverySecond(cx)
		return core.Text{TestID: "turn-elapsed", ContentFunc: func() string {
			if at := startedAt(); at != nil {
				return FormatElapsed(app.HostTime(now()).Sub(*at))
			}
			return ""
		}, MaxLines: 1, Style: core.Style{FlexShrink: core.NoShrink, FontSize: 12.5, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(colors.Faint)}
	}}
}

// entryNode renders one projected entry. Every row an entry shows maps to the entry's ref, so the prompts menu can reveal it.
func (c *SessionConversation) entryNode(cx *core.Scope, item func() chatview.Entry) core.Node {
	ref := &core.Ref{}
	var owned []int64
	release := func() {
		for _, seq := range owned {
			if c.RowRefs[seq] == ref {
				delete(c.RowRefs, seq)
			}
		}
		owned = nil
	}
	cx.Effect(func() {
		e := item()
		var same bool
		switch e.Kind {
		case chatview.EntryToolGroup:
			if len(owned) == len(e.Calls) {
				same = true
				for i, r := range e.Calls {
					if owned[i] != r.Sequence {
						same = false
						break
					}
				}
			}
		case chatview.EntryTurnSummary:
			same = len(owned) == 0
		default:
			same = len(owned) == 1 && owned[0] == e.Row.Sequence
		}
		if same {
			return
		}
		release()
		switch e.Kind {
		case chatview.EntryToolGroup:
			owned = make([]int64, 0, len(e.Calls))
			for _, r := range e.Calls {
				owned = append(owned, r.Sequence)
			}
		case chatview.EntryTurnSummary:
		default:
			owned = append(owned, e.Row.Sequence)
		}
		for _, seq := range owned {
			c.RowRefs[seq] = ref
		}
	})
	cx.Cleanup(release)
	var node core.Node
	switch item().Kind {
	case chatview.EntryToolGroup:
		node = toolGroupNode(cx, c.App, c.SessionID, item, c.Conv, c.PromptRefs, func(first, last int64) bool { return c.held.Get().holds(c.SessionID(), first, last) }, c.Working)
	case chatview.EntryTurnSummary:
		node = turnSummaryNode(cx, item, c.toggleTurn)
	default:
		itemRow := func() protocol.TimelineRow { return item().Row }
		var row core.Node
		if item().Row.Item.Type == protocol.TimelineAssistantMessage && item().Row.Item.Limit == nil {
			row = replyNode(cx, c.App, c.SessionID, itemRow, func() bool { return item().FirstReply }, func() bool { return item().LastReply })
		} else {
			row = TimelineRowNode(cx, c.App, c.SessionID, itemRow, c.Conv, c.PromptRefs)
		}
		node = core.Show{
			When: func() bool { return item().Nested },
			Then: func(cx *core.Scope) core.Node { return nestedRows(cx, row) },
			Else: func(cx *core.Scope) core.Node { return row },
		}
	}
	entryKey := core.Untracked(cx, item).Key
	return core.View{Ref: ref, Children: []core.Node{c.reading.lineAbove(cx, func() string { return entryKey }), node}}
}

// sessionQueueDrawer shows pending messages and lets the user reorder them without interrupting the active turn.
func sessionQueueDrawer(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool {
			ag := app.Session(sessionID())
			return ag != nil && len(ag.QueuedMessages) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			queued := func() []protocol.QueuedMessage {
				if ag := app.Session(sessionID()); ag != nil {
					return ag.QueuedMessages
				}
				return nil
			}
			return core.View{
				TestID: "session-queue-drawer",
				Style: core.Style{
					Gap:        4,
					Padding:    core.Symmetric(6, 16),
					Borders:    core.Edges{Top: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							theme.Icon(lucide.ListOrdered, 13, colors.Muted),
							theme.Textf(func() string {
								if ag := app.Session(sessionID()); ag != nil {
									return locales.ComposerQueuedCount(cx, len(ag.QueuedMessages))
								}
								return ""
							}, 12, ui.Medium, colors.Muted),
						},
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(220)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.EachFunc(queued, func(q protocol.QueuedMessage) string {
										return app.ActiveHostID.Get() + ":" + sessionID() + ":" + q.ID
									}, EqualQueuedMessage, func(cx *core.Scope, item func() protocol.QueuedMessage, index func() int) core.Node {
										return queueRow(cx, app, sessionID, queued, item, index)
									}),
								},
							},
						},
					},
				},
			}
		},
	}
}

// composerPicture is the thumbnail of the picture att, or an icon until it is read and when it cannot be shown. With opens, pressing it opens the picture whole.
func composerPicture(cx *core.Scope, app *state.AppState, cwd string, att protocol.SessionAttachment, opens bool) core.Node {
	data := pictureData(cx, app, cwd, att)
	broken := core.NewSignal(cx, false)
	return core.Show{
		When: func() bool { return len(data.Get()) > 0 && !broken.Get() },
		Then: func(cx *core.Scope) core.Node {
			picture := core.Image{
				TestID:         "composer-thumbnail",
				Source:         core.ImageSource{Data: data.GetUntracked()},
				ResizeMode:     core.Cover,
				Still:          true,
				Style:          core.Style{Width: core.Pt(24), Height: core.Pt(24), CornerRadius: 5, Overflow: core.Hidden, FlexShrink: core.NoShrink},
				ElementsHidden: true,
				OnError:        func(error) { broken.Set(true) },
			}
			if !opens {
				return picture
			}
			return motion.Button{
				TestID:    "composer-attachment-picture",
				LabelFunc: func() string { return att.Name },
				Tooltip:   core.Text{Content: att.Name},
				OnPress: func(core.PressEvent) {
					// The lightbox reads in the workspace on screen, which need not be where this picture is.
					whole := att
					whole.Data = base64.StdEncoding.EncodeToString(data.GetUntracked())
					app.LightboxAttachment.Set(&whole)
				},
				Children: []core.Node{picture},
			}
		},
		Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Image, 11, ui.ColorsOf(cx).Muted) },
	}
}

// composerAttachmentChip is one attachment waiting in a composer, with the button that removes it.
// ComposerAttachmentChip displays a removable reference in any prompt editor. A picture, which is read in the directory cwd, shows small, and pressing it calls onMarkUp, which opens it to draw on. Where nothing can be drawn, it opens whole.
func ComposerAttachmentChip(cx *core.Scope, app *state.AppState, cwd string, att protocol.SessionAttachment, onMarkUp, onRemove func()) core.Node {
	colors := ui.ColorsOf(cx)
	icon, label, testID := lucide.Paperclip, att.Name, ""
	if protocol.IsForgeAttachment(att) {
		icon, label = lucide.CircleDot, state.ForgeAttachmentLabel(att)
		if att.Type == protocol.AttachmentForgeChangeRequest {
			icon = lucide.GitPullRequest
		}
		testID = "composer-forge-attachment-" + strings.ReplaceAll(state.AttachmentKey(att), ":", "-")
	}
	if protocol.IsContextAttachment(att) {
		icon, label, testID = ContextAttachmentIcon(att), state.ContextAttachmentLabel(att), "composer-context-attachment-"+att.Type
	}
	if IsPicture(att) {
		name := core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 11.5, MaxWidth: core.Pt(260)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }}
		if cx.Env().CanRenderDrawings() {
			face := motion.Button{
				TestID:    "composer-picture",
				LabelFunc: func() string { return locales.MarkupTitle(cx) + ": " + label },
				OnPress:   func(core.PressEvent) { onMarkUp() },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children:  []core.Node{composerPicture(cx, app, cwd, att, false), name},
			}
			return composerChipFrame(cx, testID, onRemove, face)
		}
		return composerChipFrame(cx, testID, onRemove, composerPicture(cx, app, cwd, att, true), name)
	}
	return composerChip(cx, testID, icon, colors.Muted, label, onRemove)
}

// composerChip is a removable chip over a prompt editor, with actions before the button that removes it.
func composerChip(cx *core.Scope, testID string, icon func() *core.SVG, tint func() core.Color, label string, onRemove func(), actions ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return composerChipFrame(cx, testID, onRemove,
		theme.Icon(icon, 11, tint),
		core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 11.5, MaxWidth: core.Pt(260)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		core.Group(actions),
	)
}

func composerChipFrame(cx *core.Scope, testID string, onRemove func(), body ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: testID,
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
		Children: append(body, motion.IconButton{
			Icon:      lucide.X,
			Size:      16,
			LabelFunc: func() string { return locales.ComposerRemoveAttachment(cx) },
			OnPress:   onRemove,
		}),
	}
}

// FocusJoinedDraft gives editor the keyboard, with the caret behind draft, once a queued message was taken into pane's draft for editing.
func FocusJoinedDraft(cx *core.Scope, app *state.AppState, pane string, editor *core.Ref, draft func() string) {
	cx.Effect(func() {
		if app.Chat.QueueJoined.Get() != pane {
			return
		}
		cx.Untrack(func() {
			app.Chat.QueueJoined.Set("")
			editor.Focus()
			end := Utf16Len(draft())
			editor.SetSelection(end, end)
		})
	})
}

// uploadChips are the files that have not arrived in a draft: on their way, or failed with a button that tries again.
func uploadChips(app *state.AppState, uploads func() []state.ComposerUpload) core.Node {
	return core.Each(uploads, func(u state.ComposerUpload) string { return u.ID }, func(cx *core.Scope, item func() state.ComposerUpload, _ func() int) core.Node {
		up := core.Untracked(cx, item)
		remove := func() { app.Chat.CancelUpload(up.ID) }
		return core.Show{When: func() bool { return item().Error != "" }, Then: func(cx *core.Scope) core.Node {
			return composerChip(cx, "composer-upload-failed", lucide.TriangleAlert, ui.ColorsOf(cx).Danger, up.Name, remove, motion.IconButton{
				TestID:    "composer-upload-retry",
				Icon:      lucide.RotateCcw,
				Size:      16,
				LabelFunc: func() string { return locales.ComposerAttachmentRetry(cx) },
				Tooltip:   func() string { return locales.ComposerAttachmentRetry(cx) + ": " + item().Error },
				OnPress:   func() { app.Chat.RetryUpload(up.ID) },
			})
		}, Else: func(cx *core.Scope) core.Node {
			return composerChip(cx, "composer-upload", lucide.Paperclip, ui.ColorsOf(cx).Muted, up.Name+"…", remove)
		}}
	})
}

func queueRecovery(cx *core.Scope, app *state.AppState, id func() string) core.Node {
	key := func() string { return app.ActiveHostID.Get() + "/session:" + id() }
	return core.Show{When: func() bool { return id() != "" && len(app.Chat.Recovered(key())) > 0 }, Then: func(cx *core.Scope) core.Node {
		return motion.Action{TestID: "queue-recovered", Variant: ui.ButtonGhost, Size: ui.SizeSmall, Icon: lucide.Undo2, TextFunc: func() string {
			rows := app.Chat.Recovered(key())
			if len(rows) == 0 {
				return ""
			}
			return locales.QueueRecovered(cx) + " · " + rows[0].Text
		}, Disabled: func() bool {
			if app.SplitSessionID.Get() == id() && app.SplitPane.Get() == state.PaneSessionChat {
				return app.SplitDraft.Get() != "" || len(app.SplitAttachments.Get()) > 0
			}
			return app.ComposerDraft.Get() != "" || len(app.PendingAttachments.Get()) > 0
		}, OnPress: func() { app.Chat.RestoreQueued(key(), 0) }}
	}}
}
