package workspace

import (
	"cmp"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// threadGap stands between two turns, and bubbleWidth is the widest a message of the user's gets.
	threadGap   core.Points = 19
	bubbleWidth core.Points = 300
	// freshFor is how long after it was sent a message still slides in as it shows.
	freshFor = 10 * time.Second
	// requestInView is how much of a request shows before the bar that leads to it goes.
	requestInView core.Points = 60
)

// transcript is the scrolling conversation. It stays at its end while the session writes, until the user scrolls up, and floats what leads back over its foot, so that showing it moves nothing.
func (t *phoneThread) transcript(cx *core.Scope) core.Node {
	app, conv, colors := t.app, t.conv, t.colors
	textview.ProvideSearch(cx, conv.Search())
	match := 0
	cx.Effect(func() {
		if n := conv.Search().Selected(); n != match {
			if match = n; n != 0 {
				conv.StopFollowing()
			}
		}
	})
	following := func() bool { return core.Untracked(cx, conv.AtLatest) }
	// loaded is the height of the transcript when it last asked for older turns, -1 once it left its start.
	last, loaded := core.Points(0), core.Points(-1)
	content := core.NewSignal(cx, core.Points(0))
	nearStart := func(offset, viewport core.Points) {
		switch {
		case offset > viewport:
			loaded = -1
		case viewport > 0 && content.GetUntracked() != loaded && (content.GetUntracked() <= viewport || !following()):
			loaded = content.GetUntracked()
			app.LoadOlderTimeline(core.Untracked(cx, t.sessionID))
		}
	}
	return core.View{TestID: "pane-chat", Style: phone.Fill, Children: []core.Node{
		core.Scroll{
			TestID: "session-conversation", Ref: conv.Scroll(), AnchorContent: true, Style: phone.Fill,
			Behavior: phone.Typing,
			OnScroll: func(e core.ScrollEvent) {
				switch {
				case e.Offset.Y+e.Size.Height >= e.ContentSize.Height-2:
					if !following() {
						conv.JumpToLatest()
					}
				case e.Offset.Y < last-1:
					conv.StopFollowing()
				}
				last = e.Offset.Y
				t.offset.Set(e.Offset.Y)
				if !e.Stale {
					nearStart(e.Offset.Y, e.Size.Height)
				}
			},
			// The keyboard and the composer take from its height.
			OnLayout: func(b core.Bounds) {
				t.height.Set(b.Size.Height)
				if following() {
					conv.Scroll().ScrollToEnd(false)
				}
			},
			Children: []core.Node{core.View{
				OnLayout: func(b core.Bounds) {
					content.Set(b.Size.Height)
					if following() {
						conv.Scroll().ScrollToEnd(false)
					}
					if h := t.height.GetUntracked(); h > 0 && b.Size.Height <= h {
						nearStart(0, h)
					}
				},
				Style: core.Style{FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 10, Bottom: 18, Left: phone.Inset, Right: phone.Inset}},
				Children: []core.Node{core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), Gap: threadGap}, Children: []core.Node{
					t.older(cx),
					t.earlierWork(cx),
					t.rules(cx),
					core.EachFunc(t.entries.Get, func(e chatview.PhoneEntry) chatEntryKey {
						return chatEntryKey{
							host:    t.entriesHost,
							session: t.entriesSess,
							key:     e.Key,
						}
					}, equalPhoneEntry, func(cx *core.Scope, item func() chatview.PhoneEntry, _ func() int) core.Node {
						return t.entry(cx, item)
					}),
					t.empty(cx),
					t.recap(cx),
					t.asks(cx),
					t.delivery(cx),
					t.pending(cx),
					t.beside(cx),
				}}},
			}},
		},
		t.syncStatus(cx),
		core.Show{When: t.requestAway, Then: func(cx *core.Scope) core.Node {
			return core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Left: core.Pt(phone.DeckInset), Right: core.Pt(phone.DeckInset), Bottom: core.Pt(8)}, Children: []core.Node{
				base.Button{TestID: "thread-waits", LabelFunc: func() string { return t.waitsText(cx) }, OnPress: func(core.PressEvent) { t.showRequest() },
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(8, 14)}.Merge(phone.Rounded(phone.RadiusCard)),
					StyleFunc: func() core.Style {
						return phone.Pressed(cx)().Merge(core.Style{Background: colors.Surface2(), BorderWidth: 1, BorderColor: colors.Line()})
					}, Children: []core.Node{
						theme.Icon(lucide.Hand, 18, colors.Text), phone.Label(func() string { return t.waitsText(cx) }, phone.TypeButton.Merge(phone.Grow), colors.Text, 1), theme.Icon(lucide.ArrowDown, 18, colors.Muted),
					}},
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return !conv.AtLatest() && t.offset.Get()+t.height.Get() < content.Get()-phone.Target }, Then: func(cx *core.Scope) core.Node {
				return core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Right: core.Pt(phone.DeckInset), Bottom: core.Pt(8)}, Children: []core.Node{
					base.Button{TestID: "thread-latest", LabelFunc: func() string { return locales.ChatJumpToLatest(cx) }, OnPress: func(core.PressEvent) { conv.JumpToLatest() },
						Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), CornerRadius: phone.Target / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						StyleFunc: func() core.Style {
							return phone.Pressed(cx)().Merge(core.Style{Background: colors.Surface2(), BorderWidth: 1, BorderColor: colors.Line()})
						}, Children: []core.Node{theme.Icon(lucide.ArrowDown, 20, colors.Text)}},
				}}
			}}
		}},
	}}
}

// asks is what the workspace waits for the user with, in the conversation where the work stopped.
func (t *phoneThread) asks(cx *core.Scope) core.Node {
	app := t.app
	return core.Group{
		core.Show{When: func() bool { return phoneOffers(app) }, Then: func(cx *core.Scope) core.Node {
			return core.View{Ref: t.request, OnLayout: func(b core.Bounds) { t.requestBox.Set(b) }, Children: []core.Node{
				phone.Requests(cx, app, phone.InThread, nil, func(req state.ControlRequest) { t.openRequest(req) }),
			}}
		}},
		t.stopped(cx),
		t.slotCards(cx),
	}
}

// phoneOffers reports whether something stands where requests do: one that waits, its outcome, or the next conversation (tracked).
func phoneOffers(app *state.AppState) bool {
	if len(app.Control.Requests()) > 0 {
		return true
	}
	r, ok := app.Control.Current()
	if !ok {
		return false
	}
	_, next := app.Control.Next(r.Key)
	return next
}

// openRequest shows a request in full: a finished mission is a page of its own, and everything else is here.
func (t *phoneThread) openRequest(req state.ControlRequest) {
	if req.Kind == state.ControlAccept {
		t.app.Shell.OpenStudioOrder(req.Mission.ID)
		return
	}
	t.showRequest()
}

func (t *phoneThread) showRequest() {
	t.conv.StopFollowing()
	t.request.Reveal(core.RevealOptions{Vertical: core.ScrollAlignEnd, Animated: true, Margin: core.Edges{Bottom: 18}})
}

// requestAway reports whether a request waits that the user has scrolled off (tracked).
func (t *phoneThread) requestAway() bool {
	if len(t.app.Control.Requests()) == 0 {
		return false
	}
	box, top := t.requestBox.Get(), t.offset.Get()
	if box.Size.Height == 0 || t.height.Get() == 0 {
		return false
	}
	return box.Origin.Y > top+t.height.Get()-requestInView || box.Origin.Y+box.Size.Height < top+requestInView
}

func (t *phoneThread) waitsText(cx *core.Scope) string {
	if reqs := t.app.Control.Requests(); len(reqs) > 0 {
		return phone.RequestKind(cx, reqs[0])
	}
	return locales.PhThreadWaits(cx)
}

// older shows that turns from before are on their way.
func (t *phoneThread) older(cx *core.Scope) core.Node {
	loading := func() bool { v := t.View.Get(); return v != nil && v.LoadingOlder.Get() }
	return core.Show{When: loading, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "thread-older", Style: core.Style{Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: t.colors.Faint}}}
	}}
}

// syncStatus floats over the transcript while it catches up with the host, and offers another try once that failed. That the host is away is OfflineBar's to say.
func (t *phoneThread) syncStatus(cx *core.Scope) core.Node {
	app, colors := t.app, t.colors
	status := func() state.TimelineSyncStatus {
		if v := t.View.Get(); v != nil && phone.Online(app) {
			return v.Status.Get()
		}
		return state.TimelineSynced
	}
	failed := func() bool { return status() == state.TimelineSyncFailed }
	return core.Show{When: func() bool { s := status(); return s == state.TimelineUpdating || s == state.TimelineSyncFailed }, Then: func(cx *core.Scope) core.Node {
		return core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Top: core.Pt(8), Left: core.Pt(phone.DeckInset), Right: core.Pt(phone.DeckInset), AlignItems: core.AlignCenter}, Children: []core.Node{
			core.View{TestID: "timeline-sync-status", Style: core.Style{MaxWidth: core.Pct(100), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(0, 14), CornerRadius: phone.Target / 2},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface2(), BorderWidth: 1, BorderColor: colors.Line()}
				}, Children: []core.Node{
					core.Show{When: failed, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.CircleAlert, 18, colors.Danger) }, Else: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }},
					phone.Label(func() string {
						if failed() {
							return locales.TimelineSyncFailed(cx)
						}
						return locales.TimelineUpdating(cx)
					}, phone.TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 2),
					core.Show{When: failed, Then: func(cx *core.Scope) core.Node {
						return phone.TextAction(cx, "timeline-sync-retry", func() string { return locales.TimelineSyncRetry(cx) }, func() { app.RetryTimelineSync(core.Untracked(cx, t.sessionID)) })
					}},
				}},
		}}
	}}
}

// entry is one line of the transcript. A row's ref lets a jump to a prompt reveal it.
func (t *phoneThread) entry(cx *core.Scope, item func() chatview.PhoneEntry) core.Node {
	first := core.Untracked(cx, item)
	switch first.Kind {
	case chatview.PhoneTime:
		return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{phone.Label(func() string { return phoneWhen(cx, first.At) }, phone.TypeMeta, t.colors.Faint, 1)}}
	case chatview.PhoneWork:
		return t.work(cx, item)
	case chatview.PhoneFiles:
		return t.filesCard(cx, item)
	}
	ref, seq := &core.Ref{}, first.Row.Sequence
	t.rowRefs[seq] = ref
	cx.Cleanup(func() {
		if t.rowRefs[seq] == ref {
			delete(t.rowRefs, seq)
		}
	})
	style := core.Style{}
	if cx.Now().Sub(first.Row.Timestamp) < freshFor {
		style.Animated = arriving(cx)
	}
	return core.View{Ref: ref, Style: style, Children: []core.Node{t.message(cx, func() protocol.TimelineRow { return item().Row })}}
}

// arriving lets a new message rise into its place.
func arriving(cx *core.Scope) *core.AnimatedStyle {
	if core.Untracked(cx, cx.Env().ReduceMotion) {
		return nil
	}
	in := core.NewAnimatedValue(cx, 0)
	cx.StartAnimation(core.Timing(in, 1, core.TimingConfig{Duration: 160 * time.Millisecond, Easing: core.BezierEasing(core.EaseOut)}), nil)
	return &core.AnimatedStyle{Opacity: in, TranslateY: core.Interpolate(in, core.Interpolation{Input: []float64{0, 1}, Output: []float64{8, 0}})}
}

func (t *phoneThread) message(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	app, colors := t.app, t.colors
	item := func() protocol.TimelineItem { return row().Item }
	first := core.Untracked(cx, row)
	if lim := first.Item.Limit; lim != nil {
		return phoneNote(cx, turnLimitIcon(*lim), colors.Waiting, func() string { return turnLimitText(cx, *lim) })
	}
	if r := first.Item.Retry; r != nil {
		return core.View{TestID: "turn-retry-notice", Children: []core.Node{phoneNote(cx, lucide.RefreshCw, colors.Waiting, func() string { return withReason(turnRetryText(cx, *r), r.Error) })}}
	}
	if h := first.Item.Handover; h != nil {
		return core.View{TestID: "model-handover-row", Children: []core.Node{phoneNote(cx, lucide.ArrowRightLeft, colors.Waiting, func() string { return withReason(modelHandoverText(cx, app, first.Item), h.Error) })}}
	}
	switch first.Item.Type {
	case protocol.TimelineUserMessage:
		return t.bubble(cx, row)
	case protocol.TimelineAssistantMessage:
		return t.reply(cx, row)
	case protocol.TimelineError:
		return t.failure(cx, row)
	case protocol.TimelineUsageResumed:
		return phoneNote(cx, lucide.TimerReset, colors.Faint, func() string { return locales.UsageLimitResumed(cx) })
	case protocol.TimelineCompaction:
		return phoneNote(cx, lucide.FoldVertical, colors.Faint, func() string {
			d := protocol.CompactionDetail{Trigger: protocol.CompactionManual}
			if c := item().Compaction; c != nil {
				d = *c
			}
			text := compactionSummary(cx, d, item().Streaming)
			if d.Error != "" && !item().Streaming {
				text += "\n" + d.Error
			}
			return text
		})
	case protocol.TimelineGoalTurn:
		return phoneNote(cx, lucide.Goal, colors.Faint, func() string { return goalTurnText(cx, item().Goal) })
	case protocol.TimelineGoalAchieved:
		return phoneNote(cx, lucide.Goal, colors.Up, func() string {
			if g := item().Goal; g != nil {
				return locales.GoalAchieved(cx, g.Turns, phoneSpan(cx, time.Duration(g.DurationMs)*time.Millisecond)) + "\n" + g.Objective
			}
			return ""
		})
	case protocol.TimelineAutoReview:
		tint := colors.Faint
		if r := first.Item.AutoReview; r != nil && r.Decision == protocol.AutoReviewBlock {
			tint = colors.Danger
		}
		return phoneNote(cx, lucide.ShieldCheck, tint, func() string {
			r := item().AutoReview
			switch {
			case r == nil:
				return ""
			case r.Notice:
				return locales.AutoReviewUnavailableNotice(cx)
			}
			text := autoReviewSummary(cx, *r)
			if why := autoReviewNote(cx, r); why != "" {
				text += "\n" + why
			}
			return text
		})
	case protocol.TimelineToolCall:
		return t.event(cx, row)
	case protocol.TimelinePromptCanceled:
		return phoneNote(cx, lucide.MessageSquareX, colors.Faint, func() string { return promptCanceledText(cx, item()) })
	case protocol.TimelineTurnInterrupted:
		return PhoneTurnInterrupted(cx, item)
	case protocol.TimelineVisual:
		return t.visual(cx, first.Item)
	case protocol.TimelineRestack:
		return t.restack(cx, row)
	case protocol.TimelinePlugin:
		return timelineRowNode(cx, app, t.sessionID, row, t.conv, t.promptRefs)
	}
	return phoneNote(cx, lucide.Info, colors.Faint, func() string { return item().Text })
}

// withReason is text with what the agent reported on the line below it.
func withReason(text, reason string) string {
	if reason = strings.TrimSpace(reason); reason != "" {
		text += "\n" + reason
	}
	return text
}

// recap says what the session was for and where it stands, for a user who comes back to it. It goes with the next turn.
func (t *phoneThread) recap(cx *core.Scope) core.Node {
	text := func() string {
		if ask := recapAsk(cx, t.app); ask != "" {
			return ask + "\n" + currentRecap(t.app)
		}
		return currentRecap(t.app)
	}
	return core.Show{When: func() bool { return currentRecap(t.app) != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "session-recap", LabelFunc: saying(cx, locales.SessionRecap), Children: []core.Node{phoneNote(cx, lucide.ClockFading, t.colors.Faint, text)}}
	}}
}

// event is something the daemon told the session about, as another session finishing. Pressing it opens the session it came from.
func (t *phoneThread) event(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	app, colors := t.app, t.colors
	icon, tint := phone.Icon(lucide.Info), colors.Faint
	if e, ok := chatview.EventOf(core.Untracked(cx, row)); ok {
		icon = eventIcon(e.Name)
		if e.Name == "session_errored" || e.Name == "checks_given_up" {
			tint = colors.Danger
		}
	}
	said := func() string {
		e, _ := chatview.EventOf(row())
		return eventText(cx, app, row(), e)
	}
	note := phoneNote(cx, icon, tint, func() string {
		text := said()
		if text == "" {
			if d := row().Item.Detail; d != nil && d.Description != "" {
				return d.Description
			}
			return row().Item.ToolName
		}
		if e, _ := chatview.EventOf(row()); e.Preview != "" {
			text += "\n" + e.Preview
		}
		return text
	})
	return core.Show{When: func() bool { return app.EventSource(row()) != nil }, Then: func(cx *core.Scope) core.Node {
		return base.Button{TestID: "thread-event", LabelFunc: func() string { return nonEmpty(said(), row().Item.ToolName) + ". " + locales.ShellOpen(cx) },
			OnPress: func(core.PressEvent) { app.OpenEventSource(core.Untracked(cx, t.sessionID), core.Untracked(cx, row)) },
			Style:   core.Style{MinHeight: core.Pt(phone.Target), JustifyContent: core.JustifyCenter}, StyleFunc: phone.Pressed(cx), Children: []core.Node{note}}
	}, Else: func(*core.Scope) core.Node { return note }}
}

// phoneNote is a line of the transcript that nobody said: what happened to the turn.
func phoneNote(cx *core.Scope, icon phone.Icon, tint func() core.Color, text func() string) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, Gap: 9}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(18), Height: core.Pt(20), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(icon, 16, tint)}},
		phone.Label(text, phone.TypeMeta.Merge(core.Style{FontSize: 14, LineHeight: 20}).Merge(phone.Grow), colors.Muted, 0),
	}}
}

// acting makes a message open its actions on a long press, and gives assistive technology the same ones by name.
func (t *phoneThread) acting(cx *core.Scope, id string, style core.Style, row func() protocol.TimelineRow, children ...core.Node) core.Node {
	return core.View{TestID: id, Style: style, Children: children, DelayLongPress: 350 * time.Millisecond,
		OnLongPress: func(core.PressEvent) {
			cx.PlayHaptic(core.HapticLight)
			t.menu.show(core.Untracked(cx, row))
		},
		AccessibilityActionsFunc: func() []core.AccessibilityAction {
			var out []core.AccessibilityAction
			for _, a := range t.actions(cx, row()) {
				out = append(out, core.AccessibilityAction{Name: a.TestID, Label: a.Text()})
			}
			return out
		},
		OnAccessibilityAction: func(name string) {
			for _, a := range t.actions(cx, core.Untracked(cx, row)) {
				if a.TestID == name {
					a.OnPress()
				}
			}
		},
	}
}

// bubble is a message of the user's, with what they attached over its text.
func (t *phoneThread) bubble(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	seq, ref := core.Untracked(cx, row).Sequence, &core.Ref{}
	t.promptRefs[seq] = ref
	cx.Cleanup(func() {
		if t.promptRefs[seq] == ref {
			delete(t.promptRefs, seq)
		}
	})
	if studioBrief(core.Untracked(cx, row).Item.Text) {
		return core.View{Ref: ref, Children: []core.Node{t.briefLine(cx, row)}}
	}
	return core.View{Ref: ref, Style: core.Style{AlignItems: core.AlignEnd, Padding: core.Edges{Left: 44}}, Children: []core.Node{
		t.acting(cx, "user-message", core.Style{MaxWidth: core.Pt(bubbleWidth)}, row, phoneBubble(cx, func() string { return row().Item.Text }, func(cx *core.Scope) core.Node {
			return core.Each(func() []protocol.SessionAttachment { return row().Item.Attachments }, func(a protocol.SessionAttachment) string { return state.AttachmentKey(a) + a.Name }, func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
				return sentAttachment(cx, t.app, core.Untracked(cx, t.sessionID), core.Untracked(cx, item))
			})
		})),
	}}
}

// phoneBubble is the look of the user's own text.
func phoneBubble(cx *core.Scope, text func() string, above func(*core.Scope) core.Node) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{Padding: core.Symmetric(9, 14), Gap: 8, MinWidth: core.Pt(0), CornerRadii: core.Corners{TopLeft: 20, TopRight: 20, BottomLeft: 20, BottomRight: 6}, BorderCurve: core.BorderCurveContinuous}, StyleFunc: theme.Filled(colors.Mine), Children: []core.Node{
		above(cx),
		// A TextView shows the text as written and lets Find reach it.
		core.Show{When: func() bool { return strings.TrimSpace(text()) != "" }, Then: func(cx *core.Scope) core.Node {
			return clipped(cx, text, ui.TextView{DocumentFunc: func() textview.Document { return plainDocument(text()) }, StyleOf: func(p textview.Part) core.Style {
				if p == textview.PartRoot {
					return phone.TypeBubble.Merge(core.Style{Color: colors.OnMine(), SelectionColor: colors.WaitingFill().Faded(.35)})
				}
				return core.Style{}
			}})
		}},
	}}
}

// sentAttachment is what a sent message carries: a picture, or a line that opens it.
func sentAttachment(cx *core.Scope, app *state.AppState, sessionID string, att protocol.SessionAttachment) core.Node {
	colors := phone.ColorsOf(cx)
	if state.IsPicture(att) {
		return base.Button{TestID: "thread-image", LabelFunc: func() string { return pictureName(cx, att) }, OnPress: func(core.PressEvent) { openSentPicture(app, sessionID, att) }, StyleFunc: phone.Pressed(cx),
			Children: []core.Node{HostImage(cx, app, att, core.Style{Width: core.Pct(100), MinWidth: core.Pt(200), Height: core.Pt(150)}.Merge(phone.Rounded(phone.RadiusBox)), core.Cover)}}
	}
	icon, label, open := phone.Icon(lucide.Paperclip), cmp.Or(att.Name, path.Base(att.Path)), func() { app.OpenFileLink(att.Path) }
	switch {
	case att.Type == protocol.AttachmentSessionRef:
		icon, label, open = contextAttachmentIcon(att), state.ContextAttachmentLabel(att), func() { app.OpenSessionDeepLink(app.SessionRefChipLink(att.Path)) }
	case protocol.IsContextAttachment(att):
		icon, label, open = contextAttachmentIcon(att), state.ContextAttachmentLabel(att), nil
	case protocol.IsForgeAttachment(att):
		icon, label, open = lucide.CircleDot, state.ForgeAttachmentLabel(att), func() { cx.OpenURL(att.URL, nil) }
		if att.Type == protocol.AttachmentForgeChangeRequest {
			icon = lucide.GitPullRequest
		}
	}
	body := []core.Node{theme.Icon(icon, 17, colors.OnMine), phone.Label(func() string { return label }, phone.TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.OnMine, 2)}
	line := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}
	if open == nil {
		return core.View{Style: line, Children: body}
	}
	return base.Button{TestID: "thread-attachment", LabelFunc: func() string { return label }, OnPress: func(core.PressEvent) { open() }, Style: line.Merge(core.Style{MinHeight: core.Pt(phone.Target)}), StyleFunc: phone.Pressed(cx), Children: body}
}

// reply is what the session says: text on the page, without a bubble, a name or a portrait.
func (t *phoneThread) reply(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	translation := translationOf(t.app, t.sessionID, row, readableReply)
	return t.acting(cx, "assistant-message", core.Style{MinWidth: core.Pt(0)}, row, phoneText(cx, t.app, translation.text, core.Untracked(cx, row).Item.Streaming, false, nil), translation.phoneLine(cx))
}

// phoneText is Markdown in the type of the conversation. Selectable text goes to selection as the user selects.
func phoneText(cx *core.Scope, app *state.AppState, text func() string, streaming, selectable bool, selection func(core.TextSelection)) core.Node {
	colors := phone.ColorsOf(cx)
	return reading.Text(cx, app, ui.TextView{
		MarkdownFunc: text, Options: textview.Options{Streaming: streaming}, FadeIn: 140 * time.Millisecond, Selectable: selectable, OnTextSelection: selection,
		OnLinkPress:  func(e textview.LinkPressEvent) { openReplyLink(app, e.URL) },
		LinkMenu:     webLinkMenu(cx, app),
		RenderImage:  func(cx *core.Scope, img textview.Image) core.Node { return replyImage(cx, app, img) },
		OnImagePress: func(img textview.Image) { openReplyImage(app, app.SelectedSessionID.GetUntracked(), img) },
		Extensions:   []textview.Extension{redactedExtension}, RenderCustom: redactedChip,
		StyleOf:              phoneTextStyle(colors),
		CodeBlockActions:     []textview.CodeAction{{ID: textview.CopyAction, Label: locales.ActionCopy(cx)}},
		NoCodeBlockScrollbar: true,
		RenderCodeBlockAction: func(cx *core.Scope, a textview.CodeBlockAction) core.Node {
			return core.View{Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.IconOf(func() *core.SVG {
				if a.Done() {
					return lucide.Check()
				}
				return lucide.Copy()
			}, 17, colors.Muted)}}
		},
	})
}

func phoneTextStyle(colors phone.Colors) func(textview.Part) core.Style {
	return func(p textview.Part) core.Style {
		switch p {
		case textview.PartRoot:
			return phone.TypeReading.Merge(core.Style{Color: colors.Text(), Gap: 8})
		case textview.PartHeading1:
			return core.Style{FontSize: 20, LineHeight: 28}
		case textview.PartHeading2:
			return core.Style{FontSize: 18, LineHeight: 26}
		case textview.PartHeading3, textview.PartHeading4, textview.PartHeading5, textview.PartHeading6:
			return core.Style{FontSize: 16, LineHeight: 25, Color: colors.Text()}
		case textview.PartList:
			return core.Style{Gap: 6}
		case textview.PartCode:
			return phone.TypeMonoName.Merge(core.Style{Background: colors.Surface2(), Color: colors.Text(), CornerRadius: 5})
		case textview.PartCodeBlock:
			// The copy button has a column of its own, so it never lies on the code.
			return phone.Rounded(phone.RadiusButton).Merge(core.Style{Direction: core.Row, Background: colors.CodeFill(), BorderWidth: 1, BorderColor: colors.Line()})
		case textview.PartCodeBlockHeader:
			return core.Style{Position: core.Relative, Padding: core.All(core.Zero), FlexShrink: core.NoShrink}
		case textview.PartCodeBlockAction:
			return core.Style{Padding: core.All(core.Zero), Background: core.Transparent, BorderWidth: core.Zero}
		case textview.PartCodeBlockScroll:
			return phone.Grow.Merge(core.Style{Padding: core.Edges{Top: 12, Bottom: 12, Left: 14}})
		case textview.PartCodeBlockCode:
			return phone.TypeMono.Merge(core.Style{Color: colors.Text()})
		case textview.PartTableCell:
			return core.Style{FontSize: 15, LineHeight: 22}
		case textview.PartLink:
			return core.Style{Color: colors.AccentText(), TextDecorationColor: colors.AccentText().Faded(.4)}
		}
		return core.Style{}
	}
}

// failure is why a turn broke off. The last one offers a way on.
func (t *phoneThread) failure(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	app := t.app
	item := core.Untracked(cx, row).Item
	reason := func() string {
		text := timelineErrorText(cx, item)
		if d := timelineErrorDetail(cx, item); d != "" {
			text += "\n" + d
		}
		return text
	}
	seq := core.Untracked(cx, row).Sequence
	latest := func() bool {
		rows := t.Timeline.Get()
		return !t.Running() && len(rows) > 0 && rows[len(rows)-1].Sequence == seq
	}
	return core.Show{When: latest, Then: func(cx *core.Scope) core.Node {
		goOn := phone.Button{TestID: "thread-continue", Text: func() string { return locales.PhoneContinue(cx) }, Disabled: func() bool { return !phone.Online(app) || app.SelectedSessionMoved() }, OnPress: func() { app.SendRawPrompt(locales.PhoneContinue(cx)) }}
		card := phone.FailedCard{TestID: "thread-failed", Reason: reason, Action: goOn}
		if target := state.RepairSetting(reason(), ""); target != "" {
			card.Action, card.Other = phone.Button{TestID: "chat-repair", Text: func() string { return locales.TaskRepair(cx) }, OnPress: func() { app.OpenSetting(target) }}, &goOn
		}
		return card
	}, Else: func(cx *core.Scope) core.Node { return phoneNote(cx, lucide.CircleX, t.colors.Danger, reason) }}
}

// work is everything the session did in a turn, in one line that opens its steps, and while it works what it does right now.
func (t *phoneThread) work(cx *core.Scope, item func() chatview.PhoneEntry) core.Node {
	colors := t.colors
	open := func() {
		if e := core.Untracked(cx, item); len(e.Steps) > 0 {
			t.openSteps(e.Turn)
		}
	}
	return core.Show{When: func() bool { return item().Live }, Then: func(cx *core.Scope) core.Node {
		call := core.NewMemoFunc(cx, func() protocol.TimelineRow { r, _ := chatview.CurrentCall(item().Steps); return r }, equalTimelineRow).Get
		title := func() string {
			if d := call().Item.Detail; d != nil && toolSummary(d) != "" {
				return oneLine(toolSummary(d))
			}
			return ""
		}
		said := func() string { return cmp.Or(title(), call().Item.ToolName, locales.SessionStatusRunning(cx)) }
		now := everySecond(cx)
		lastLine := func() string {
			if d := call().Item.Detail; d != nil {
				return lastOf(d.Output)
			}
			return ""
		}
		return core.View{Style: core.Style{Gap: threadGap}, Children: []core.Node{t.answer(cx), base.Button{TestID: "thread-working", LabelFunc: said, OnPress: func(core.PressEvent) { open() },
			Style:     core.Style{Padding: core.Symmetric(13, 14), Gap: 8}.Merge(phone.Rounded(phone.RadiusCard)),
			StyleFunc: func() core.Style { return phone.Pressed(cx)().Merge(core.Style{Background: colors.Surface()}) }, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(20)}, Children: []core.Node{
					ui.Spinner{Size: 16, LineWidth: 2, Tint: colors.Up},
					core.Show{When: func() bool { return title() != "" }, Then: func(*core.Scope) core.Node {
						return phone.Label(title, phone.TypeMonoName.Merge(phone.Grow), colors.Text, 1)
					}, Else: func(*core.Scope) core.Node {
						return phone.Label(said, phone.TypeBody.Merge(phone.Grow), colors.Text, 1)
					}},
					core.Show{When: func() bool { return !call().Timestamp.IsZero() }, Then: func(*core.Scope) core.Node {
						return phone.Label(func() string { return phoneSpan(cx, max(0, now().Sub(call().Timestamp))) }, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), colors.Faint, 1)
					}},
				}},
				core.Show{When: func() bool { return lastLine() != "" }, Then: func(*core.Scope) core.Node {
					return phone.Label(lastLine, phone.TypeMono.Merge(core.Style{Margin: core.Edges{Left: 27}}), colors.Faint, 1)
				}},
			}}}}
	}, Else: func(cx *core.Scope) core.Node {
		summary := core.NewMemo(cx, func() chatview.Summary { return chatview.Summarize(item().Steps) }).Get
		text := func() string { return phoneWorkLabel(cx, summary()) }
		value := func() string {
			failed, span := phoneWorkFailedCount(cx, summary().Failed), phoneSpan(cx, item().Elapsed)
			if failed == "" || span == "" {
				return failed + span
			}
			return failed + " · " + span
		}
		return threadLine{TestID: "thread-steps", Icon: lucide.ListChecks, Tint: colors.Muted, Text: text, Value: value, OnPress: open}
	}}
}

// answer is what the user said last in this turn, once the card it answered is gone.
func (t *phoneThread) answer(cx *core.Scope) core.Node {
	return core.Show{When: func() bool {
		a := t.answered.Get()
		_, held := t.app.Control.Held(a.Request.Key)
		return a.Outcome != "" && !held
	}, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "thread-answered", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11}, Children: []core.Node{
			theme.Icon(lucide.Check, 18, t.colors.Up),
			phone.Label(func() string { return t.answered.Get().Outcome }, phone.TypeBody.Merge(phone.Grow), t.colors.Muted, 1),
			phone.Label(func() string { return phoneClock(t.answered.Get().At) }, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), t.colors.Faint, 1),
		}}
	}}
}

// WorkLine is the row of a session's work for a page that has no list of its steps: what they came to.
func WorkLine(cx *core.Scope, id string, steps func() []protocol.TimelineRow) core.Node {
	summary := core.NewMemo(cx, func() chatview.Summary { return chatview.Summarize(steps()) }).Get
	return threadLine{TestID: id, Icon: lucide.ListChecks, Tint: phone.ColorsOf(cx).Muted, Text: func() string { return phoneWorkLabel(cx, summary()) }, Value: func() string { return phoneWorkFailedCount(cx, summary().Failed) }}
}

// threadLine is a line of the transcript that opens something: an icon, what it is, a value and a chevron.
type threadLine struct {
	TestID string
	Icon   phone.Icon
	Tint   func() core.Color
	Text   func() string
	Value  func() string
	// OnPress opens it. Without one the line only says something, and has no chevron.
	OnPress func()
	// Disabled may be nil.
	Disabled func() bool
}

func (l threadLine) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	kids := []core.Node{theme.Icon(l.Icon, 18, l.Tint), phone.Label(l.Text, phone.TypeBody.Merge(phone.Grow), colors.Muted, 1)}
	if l.Value != nil {
		kids = append(kids, phone.Label(l.Value, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), colors.Faint, 1))
	}
	line := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, MinHeight: core.Pt(phone.Target)}
	if l.OnPress == nil {
		return core.View{TestID: l.TestID, Style: line, Children: kids}
	}
	return base.Button{TestID: l.TestID, LabelFunc: func() string {
		if l.Value == nil {
			return l.Text()
		}
		return l.Text() + ", " + l.Value()
	}, Disabled: l.Disabled, OnPress: func(core.PressEvent) { l.OnPress() }, Style: line, StyleFunc: func() core.Style {
		if l.Disabled != nil && l.Disabled() {
			return core.Style{Opacity: core.Alpha(.4)}
		}
		return phone.Pressed(cx)()
	},
		Children: append(kids, theme.Icon(lucide.ChevronRight, 17, colors.Faint))}
}

// rules leads to what the session was told at its start.
func (t *phoneThread) rules(cx *core.Scope) core.Node {
	count := func() int {
		if a := t.Session(); a != nil {
			return len(a.Rules)
		}
		return 0
	}
	return core.Show{When: func() bool { return count() > 0 || hasBrief(t.app, t.sessionID()) }, Then: func(cx *core.Scope) core.Node {
		return threadLine{TestID: "task-basis", Icon: lucide.BookOpen, Tint: t.colors.Muted, Text: func() string { return locales.TaskRuleBasis(cx) }, Value: func() string {
			if n := count(); n > 0 {
				return strconv.Itoa(n)
			}
			return ""
		},
			OnPress: func() { t.app.Shell.OpenPhoneDetail(state.PhoneThreadDetail, "rules:"+core.Untracked(cx, t.sessionID)) }}
	}}
}

// empty offers a first message, once the history is known to have none: the latest saved prompts, or a demo agent's scripted ones.
func (t *phoneThread) empty(cx *core.Scope) core.Node {
	app := t.app
	bare := func() bool {
		v := t.View.Get()
		return len(t.Timeline.Get()) == 0 && (v == nil || v.Status.Get() == state.TimelineSynced) && len(app.Control.Requests()) == 0
	}
	loading := core.Show{When: func() bool { return bare() && t.unread() }, Then: func(cx *core.Scope) core.Node { return t.historyLoading(cx, t.colors.Faint) }}
	return core.Group{loading, core.Show{When: func() bool { return bare() && !t.unread() }, Then: func(cx *core.Scope) core.Node {
		button := func(id string, text func() string, press func()) core.Node {
			return phone.Button{TestID: id, Text: text, Disabled: func() bool { return !phone.Online(app) }, OnPress: press}
		}
		demo := func() bool {
			if a := app.SelectedSession(); a != nil {
				return a.Provider == "demo"
			}
			return app.ComposerProvider.Get() == "demo"
		}
		return core.View{TestID: "thread-empty", Style: core.Style{Gap: 10, Padding: core.Edges{Top: 24}}, Children: []core.Node{core.Show{When: demo, Then: func(cx *core.Scope) core.Node {
			var out core.Group
			for i, p := range demoPrompts(cx) {
				out = append(out, button(fmt.Sprintf("thread-demo-%d", i), p.label, func() { app.SendPrompt(p.prompt) }))
			}
			return out
		}, Else: func(cx *core.Scope) core.Node {
			return core.Each(func() []protocol.SavedPrompt { return app.Prompts.Recent(3) }, func(p protocol.SavedPrompt) string { return p.Name }, func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
				name := core.Untracked(cx, item).Name
				return button("empty-chat-prompt-"+name, func() string { return item().DisplayTitle() }, func() { app.Prompts.Start(name, state.PromptRun, nil) })
			})
		}}}}
	}}}
}

// phoneWorkFailedCount says how many steps failed, or nothing. It belongs in the value of a line, which a narrow screen never cuts short.
func phoneWorkFailedCount(cx *core.Scope, n int) string {
	if n > 0 {
		return locales.ToolGroupFailed(cx, n)
	}
	return ""
}

// phoneWorkFailed says how many steps failed, or nothing. It belongs in the value of a line, which a narrow screen never cuts short.
func phoneWorkFailed(cx *core.Scope, steps []protocol.TimelineRow) string {
	return phoneWorkFailedCount(cx, chatview.Summarize(steps).Failed)
}

// phoneWorkLabel says what a turn's work came to by the two things that say most about it, or by one where the line also says that steps failed.
func phoneWorkLabel(cx *core.Scope, s chatview.Summary) string {
	type count struct {
		n   int
		say func(*core.Scope, int) string
	}
	edited, ran, read := count{s.EditedFiles, locales.PhThreadEdited}, count{s.Commands, locales.PhThreadRan}, count{s.ReadFiles, locales.PhThreadRead}
	counts := [5]count{edited, ran, read, {s.Searches, locales.PhThreadSearched}, {s.OtherTools, locales.PhThreadUsed}}
	if edited.n == 0 {
		counts[1], counts[2] = read, ran
	}
	most := 2
	if s.Failed > 0 {
		most = 1
	}
	var parts [2]string
	nParts := 0
	for _, c := range counts {
		if c.n > 0 && nParts < most {
			parts[nParts] = c.say(cx, c.n)
			nParts++
		}
	}
	text := locales.PhThreadThought(cx)
	switch nParts {
	case 1:
		text = parts[0]
	case 2:
		text = locales.PhThreadTwo(cx, parts[0], parts[1])
	}
	return upperFirst(text)
}

// everySecond is the time, which goes on while cx lives (tracked).
func everySecond(cx *core.Scope) func() time.Time {
	now := core.NewSignal(cx, cx.WallTime())
	var tick func()
	tick = func() { now.Set(cx.WallTime()); cx.AfterFunc(time.Second, tick) }
	cx.AfterFunc(time.Second, tick)
	return now.Get
}

func phoneClock(at time.Time) string { return at.Local().Format("15:04") }

// phoneWhen is a day and a time, by name for today and yesterday.
func phoneWhen(cx *core.Scope, at time.Time) string {
	switch daysAgo(cx.WallTime(), at) {
	case 0:
		return locales.PhThreadToday(cx, phoneClock(at))
	case 1:
		return locales.PhThreadYesterday(cx, phoneClock(at))
	}
	at = at.Local()
	return locales.InboxWakeDate(cx, strconv.Itoa(int(at.Month())), strconv.Itoa(at.Day()), phoneClock(at))
}

// daysAgo counts the midnights between at and now.
func daysAgo(now, at time.Time) int {
	now, at = now.Local(), at.Local()
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	return int(day(now).Sub(day(at)).Hours() / 24)
}

// phoneSpan says how long something took in its largest unit, "" for nothing.
func phoneSpan(cx *core.Scope, d time.Duration) string {
	switch d = d.Round(time.Second); {
	case d <= 0:
		return ""
	case d < time.Minute:
		return locales.PhThreadSeconds(cx, strconv.Itoa(int(d/time.Second)))
	case d < time.Hour:
		return locales.PhThreadMinutes(cx, strconv.Itoa(max(1, int(d.Round(time.Minute)/time.Minute))))
	}
	return locales.PhThreadHours(cx, strconv.Itoa(int(d/time.Hour)), strconv.Itoa(int(d%time.Hour/time.Minute)))
}

// oneLine folds a command's lines into one.
func oneLine(s string) string {
	if s == "" {
		return ""
	}
	// Fast path: already clean ASCII single-spaced single line with no leading/trailing space.
	clean := true
	prevSpace := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x80 {
			return strings.Join(strings.Fields(s), " ")
		}
		if b == ' ' {
			if i == 0 || i == len(s)-1 || prevSpace {
				clean = false
			}
			prevSpace = true
		} else if b <= ' ' {
			clean = false
			prevSpace = true
		} else {
			prevSpace = false
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inField := false
	wrote := false
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' {
			if inField {
				if wrote {
					b.WriteByte(' ')
				}
				b.WriteString(s[start:i])
				wrote = true
				inField = false
			}
		} else if !inField {
			start = i
			inField = true
		}
	}
	if inField {
		if wrote {
			b.WriteByte(' ')
		}
		b.WriteString(s[start:])
	}
	return b.String()
}

// lastOf is the last line of s with something in it.
func lastOf(s string) string {
	s = strings.TrimRight(s, " \t\r\n")
	return strings.TrimSpace(s[strings.LastIndexByte(s, '\n')+1:])
}
