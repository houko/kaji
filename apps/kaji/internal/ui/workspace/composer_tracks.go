package workspace

import (
	"cmp"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ChildSessions lists the sessions parentID delegated to; its side chats have their own track.
func ChildSessions(app *state.AppState, parentID string) []protocol.SessionSnapshot {
	return app.ChildSessionsOf(parentID)
}

func VisibleProviderSubagents(ag *protocol.SessionSnapshot) []protocol.ProviderSubagent {
	if ag == nil {
		return nil
	}
	var out []protocol.ProviderSubagent
	for _, s := range ag.ProviderSubagents {
		if !s.Dismissed {
			out = append(out, s)
		}
	}
	return out
}

func ChildIsRunning(a protocol.SessionSnapshot) bool {
	if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || a.WaitingOn != nil {
		return true
	}
	for _, it := range a.BackgroundWork {
		if !it.Idle {
			return true
		}
	}
	return false
}

// ChildIsFinished mirrors the daemon's archive-finished rule: settled, nothing queued, waiting for nothing, no background work keeping it busy.
func ChildIsFinished(a protocol.SessionSnapshot) bool {
	switch a.Status {
	case protocol.SessionStatusIdle, protocol.SessionStatusError, protocol.SessionStatusClosed:
	default:
		return false
	}
	return len(a.QueuedMessages) == 0 && !ChildIsRunning(a)
}

func BackgroundKindLabel(cx *core.Scope, kind string) string {
	switch kind {
	case protocol.BackgroundWorkKindShell:
		return locales.BackgroundWorkShell(cx)
	case protocol.BackgroundWorkKindMonitor:
		return locales.BackgroundWorkMonitor(cx)
	case protocol.BackgroundWorkKindHeartbeat:
		return locales.BackgroundWorkHeartbeat(cx)
	default:
		return locales.BackgroundWorkOther(cx)
	}
}

func BackgroundKindIcon(kind string) func() *core.SVG {
	switch kind {
	case protocol.BackgroundWorkKindShell:
		return lucide.SquareTerminal
	case protocol.BackgroundWorkKindMonitor:
		return lucide.MonitorDot
	case protocol.BackgroundWorkKindHeartbeat:
		return lucide.HeartPulse
	default:
		return lucide.Activity
	}
}

func SubagentStatusVariant(status protocol.ProviderSubagentStatus) ui.BadgeVariant {
	switch status {
	case protocol.ProviderSubagentRunning:
		return ui.BadgeAccent
	case protocol.ProviderSubagentCompleted:
		return ui.BadgeSuccess
	case protocol.ProviderSubagentFailed:
		return ui.BadgeDanger
	default:
		return ui.BadgeNeutral
	}
}

func ChildStatusLabel(cx *core.Scope, a protocol.SessionSnapshot) string {
	switch {
	case protocol.SessionNeedsInput(a):
		return locales.SubagentStatusAwaitingApproval(cx)
	case ChildIsRunning(a):
		return cmp.Or(theme.ActivityLabel(cx, protocol.SessionActivity(a)), locales.SubagentStatusRunning(cx))
	case protocol.SessionStateBucket(a) == protocol.BucketWaitingReset:
		return locales.SubagentStatusWaitingReset(cx)
	case a.Status == protocol.SessionStatusError:
		return locales.SubagentStatusFailed(cx)
	default:
		return locales.SubagentStatusIdle(cx)
	}
}

// FormatElapsed renders a compact running time such as 42s, 3m 05s or 1h 02m.
func FormatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int64(d.Round(time.Second) / time.Second)
	h := secs / 3600
	m := (secs % 3600) / 60
	s := secs % 60
	var buf [24]byte
	b := buf[:0]
	switch {
	case h > 0:
		b = strconv.AppendInt(b, h, 10)
		b = append(b, 'h', ' ')
		if m < 10 {
			b = append(b, '0')
		}
		b = strconv.AppendInt(b, m, 10)
		b = append(b, 'm')
	case m > 0:
		b = strconv.AppendInt(b, m, 10)
		b = append(b, 'm', ' ')
		if s < 10 {
			b = append(b, '0')
		}
		b = strconv.AppendInt(b, s, 10)
		b = append(b, 's')
	default:
		b = strconv.AppendInt(b, s, 10)
		b = append(b, 's')
	}
	return string(b)
}

// SubagentTranscriptDialog shows a provider subagent's own timeline, live while it runs.
func SubagentTranscriptDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	viewer := app.SubagentViewer()
	descriptor := func() (protocol.ProviderSubagent, bool) { return reviewdata.SubagentAt(app, viewer.Get()) }
	rows := func() []protocol.TimelineRow {
		ref := viewer.Get()
		if ref.SubagentID == "" {
			return nil
		}
		return app.SubagentTimelineSignal(ref.ParentSessionID, ref.SubagentID).Get()
	}
	return motion.Dialog{
		TestID: "subagent-transcript-dialog",
		Open:   func() bool { return viewer.Get().SubagentID != "" },
		TitleFunc: func() string {
			if s, ok := descriptor(); ok {
				l, _ := reviewdata.SubagentLabel(s)
				return l
			}
			return locales.SubagentsTitle(cx)
		},
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w < theme.CompactBreakpoint {
				return core.Style{Width: core.Pct(100), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}
			}
			return core.Style{Width: core.Pt(640), MaxWidth: core.Pt(700)}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				viewer.Set(state.SubagentRef{})
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							motion.Badge{
								TextFunc:    func() string { s, _ := descriptor(); return reviewdata.SubagentStatusLabel(cx, s.Status) },
								VariantFunc: func() ui.BadgeVariant { s, _ := descriptor(); return SubagentStatusVariant(s.Status) },
							},
							theme.Textf(func() string {
								s, _ := descriptor()
								_, secondary := reviewdata.SubagentLabel(s)
								return secondary
							}, 12, ui.Regular, colors.Muted),
							core.View{Style: core.Style{FlexGrow: 1}},
							motion.IconButton{
								TestID:    "subagent-transcript-close",
								Icon:      lucide.X,
								Size:      24,
								LabelFunc: func() string { return locales.ActionClose(cx) },
								OnPress:   func() { viewer.Set(state.SubagentRef{}) },
							},
						},
					},
					core.Show{
						When: func() bool { return len(rows()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string { return locales.SubagentTranscriptEmpty(cx) }, 12.5, ui.Regular, colors.Muted)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Scroll{
								TestID: "subagent-transcript",
								Style:  core.Style{MaxHeight: core.Pt(440)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 10, Padding: core.Edges{Right: 6}},
										Children: []core.Node{
											core.EachFunc(rows, func(r protocol.TimelineRow) int64 { return r.Sequence }, reviewdata.EqualTimelineRow,
												func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
													return SubagentTimelineRow(cx, app, item)
												}),
										},
									},
								},
							}
						},
					},
				},
			},
		},
	}
}

// SubagentTimelineRow renders one entry of a subagent transcript without the parent-only actions (fork, rewind) of the main timeline.
func SubagentTimelineRow(cx *core.Scope, app *state.AppState, item func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	switch item().Item.Type {
	case protocol.TimelineReasoning:
		return core.View{
			Style:     core.Style{Padding: core.Edges{Left: 10}, Borders: core.Edges{Left: 2}},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}} },
			Children: []core.Node{
				core.Text{ContentFunc: func() string { return item().Item.Text }, Style: core.Style{FontSize: 12.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
			},
		}
	case protocol.TimelineToolCall:
		return core.View{
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Border()} },
			Children: []core.Node{
				theme.Icon(reviewdata.ToolIcon(item().Item.Detail), 13, colors.Muted),
				core.Text{ContentFunc: func() string { return item().Item.ToolName }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
				core.Text{ContentFunc: func() string { return reviewdata.ToolSummary(item().Item.Detail) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
				theme.ToolStatusMark(cx, func() protocol.TimelineItem { return item().Item }),
			},
		}
	default:
		return ui.TextView{
			MarkdownFunc: func() string { return item().Item.Text },
			StyleOf:      theme.CodeText(app),
			Options:      textview.Options{},
			Selectable:   true,
		}
	}
}
