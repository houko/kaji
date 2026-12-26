package workspace

import (
	"context"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// overviewLabel says in one sentence what a stretch of session work did, such as "Edited 2 files and ran 3 commands · 1 failed" (Paseo tool-calls/detail-level/overview/label.ts). Reasoning stays in the details unless it is all there is.
func overviewLabel(cx *core.Scope, s chatview.Summary) string {
	var parts [5]string
	n := 0
	if s.EditedFiles > 0 {
		parts[n] = locales.ToolGroupEditedFiles(cx, s.EditedFiles)
		n++
	}
	if s.Commands > 0 {
		parts[n] = locales.ToolGroupCommands(cx, s.Commands)
		n++
	}
	if s.ReadFiles > 0 {
		parts[n] = locales.ToolGroupReadFiles(cx, s.ReadFiles)
		n++
	}
	if s.Searches > 0 {
		parts[n] = locales.ToolGroupSearches(cx, s.Searches)
		n++
	}
	if s.OtherTools > 0 {
		parts[n] = locales.ToolGroupOtherTools(cx, s.OtherTools)
		n++
	}
	if n == 0 {
		if s.Thoughts > 0 {
			return locales.ToolGroupThought(cx)
		}
		return ""
	}
	and := locales.ToolGroupAnd(cx)
	var b strings.Builder
	totalLen := 0
	for i := 0; i < n; i++ {
		totalLen += len(parts[i])
	}
	var failedText string
	if s.Failed > 0 {
		failedText = locales.ToolGroupFailed(cx, s.Failed)
		totalLen += len(" · ") + len(failedText)
	}
	b.Grow(totalLen + len(and) + n*2 + 4)
	switch n {
	case 1:
		b.WriteString(parts[0])
	case 2:
		b.WriteString(parts[0])
		b.WriteByte(' ')
		b.WriteString(and)
		b.WriteByte(' ')
		b.WriteString(parts[1])
	default:
		for i := 0; i < n-1; i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(parts[i])
		}
		b.WriteString(", ")
		b.WriteString(and)
		b.WriteByte(' ')
		b.WriteString(parts[n-1])
	}
	if failedText != "" {
		b.WriteString(" · ")
		b.WriteString(failedText)
	}
	return upperFirst(b.String())
}

func upperFirst(s string) string {
	if s == "" {
		return ""
	}
	if b := s[0]; b < utf8.RuneSelf {
		if b < 'a' || b > 'z' {
			return s
		}
		var out strings.Builder
		out.Grow(len(s))
		out.WriteByte(b - ('a' - 'A'))
		out.WriteString(s[1:])
		return out.String()
	}
	r, size := utf8.DecodeRuneInString(s)
	up := unicode.ToUpper(r)
	if up == r {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + utf8.UTFMax)
	out.WriteRune(up)
	out.WriteString(s[size:])
	return out.String()
}

// summaryBadge is the disclosure row a tool-call group or a folded turn shows: an icon, the summary and a chevron, with a spinner while work in it still runs.
func summaryBadge(cx *core.Scope, testID string, icon func() *core.SVG, label func() string, expanded func() bool, loading func() bool, onToggle func()) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Button{
		TestID:    testID,
		LabelFunc: label,
		OnPress:   func(core.PressEvent) { onToggle() },
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			AlignSelf:    core.AlignStart,
			Gap:          6,
			Padding:      core.Symmetric(4, 10),
			CornerRadius: 999,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			return core.Style{BorderColor: colors.Line(), Color: colors.Muted(), Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: []core.Node{
			core.Show{
				When: loading,
				Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 12} },
				Else: func(cx *core.Scope) core.Node { return theme.Icon(icon, 13, colors.Muted) },
			},
			core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)}},
			theme.IconOf(func() *core.SVG {
				if expanded() {
					return lucide.ChevronDown()
				}
				return lucide.ChevronRight()
			}, 12, colors.Muted),
		},
	}
}

// toolGroupNode shows a run of consecutive tool calls as one summary row that opens to the calls (Paseo tool-calls/detail-level/overview/view.tsx). Until the reader opens or closes it, it is open while the session works on it, and afterwards while held keeps the rows between two sequences in place. It spins while working, not while the session waits for the user.
func toolGroupNode(cx *core.Scope, app *state.AppState, sessionID func() string, item func() chatview.Entry, conv *chat.ConversationState, refs map[int64]*core.Ref, held func(first, last int64) bool, working func() bool) core.Node {
	key := core.NewMemo(cx, func() string { return app.ActiveHostID.Get() + "/" + sessionID() + "/" + item().Key }).Get
	spins := core.NewMemo(cx, func() bool { return item().Live && working() }).Get
	open := core.NewMemo(cx, func() bool {
		if on, ok := app.Chat.Disclosure.Get()[key()]; ok {
			return on
		}
		e := item()
		return e.Live || held(e.Calls[0].Sequence, e.Calls[len(e.Calls)-1].Sequence)
	}).Get
	label := core.NewMemo(cx, func() string {
		if e := item(); e.Live {
			if step := chatview.LatestStep(e.Calls); step != "" {
				return step
			}
		}
		return overviewLabel(cx, item().Summary)
	}).Get
	toggle := func() {
		next := !core.Untracked(cx, open)
		setDisclosure(app, core.Untracked(cx, key), next)
		if next && len(core.Untracked(cx, item).Calls) > 0 {
			pinTurn(app, core.Untracked(cx, sessionID), core.Untracked(cx, item).Calls[0].Sequence)
			conv.StopFollowing()
		}
	}
	return core.View{
		Style: core.Style{Gap: 8},
		Children: []core.Node{
			summaryBadge(cx, "tool-group", lucide.Wrench,
				label,
				open,
				spins,
				toggle),
			motion.Reveal{
				When: open,
				Then: func(cx *core.Scope) core.Node {
					return nestedRows(cx, core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.EachFunc(func() []protocol.TimelineRow { return item().Calls }, func(r protocol.TimelineRow) int64 { return r.Sequence }, equalTimelineRow,
								func(cx *core.Scope, row func() protocol.TimelineRow, _ func() int) core.Node {
									return timelineRowNode(cx, app, sessionID, row, conv, refs)
								}),
						},
					})
				},
			},
		},
	}
}

// turnSummaryNode is the row a folded turn leaves under its prompt; pressing it opens the turn's rows beneath it (Paseo agent-stream/turn-collapse/summary-line.tsx).
func turnSummaryNode(cx *core.Scope, item func() chatview.Entry, onToggle func(hostSeq int64)) core.Node {
	label := core.NewMemo(cx, func() string {
		if l := overviewLabel(cx, item().Summary); l != "" && item().Summary.HasWork() {
			return l
		}
		return locales.TurnSummaryDetails(cx)
	}).Get
	expanded := core.NewMemo(cx, func() bool { return item().Expanded }).Get
	return summaryBadge(cx, "turn-summary", lucide.ListCollapse,
		label,
		expanded,
		func() bool { return false },
		func() { onToggle(core.Untracked(cx, item).HostSeq) })
}

// nestedRows indents rows shown inside an opened group or turn behind a rail, as Paseo's turn indent rail.
func nestedRows(cx *core.Scope, content core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Padding: core.Edges{Left: 12}, Margin: core.Edges{Left: 6}, Borders: core.Edges{Left: 2}},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}} },
		Children:  []core.Node{content},
	}
}

// chatOutlineRail is a column of ticks beside the conversation, one per prompt; hovering one magnifies it and shows the prompt, and pressing it scrolls to the prompt (Paseo agent-stream/chat-outline/rail.web.tsx).
func chatOutlineRail(cx *core.Scope, prompts func() []protocol.TimelineRow, jump func(seq int64)) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID:        "chat-outline-rail",
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:       core.Absolute,
			Left:           core.Pt(4),
			Top:            core.Pt(48),
			Bottom:         core.Pt(48),
			JustifyContent: core.JustifyCenter,
			ZIndex:         5,
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pct(100), FlexShrink: core.Shrink(1)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 2, Padding: core.Symmetric(4, 2)},
						Children: []core.Node{
							core.EachFunc(prompts, func(r protocol.TimelineRow) int64 { return r.Sequence }, equalTimelineRow,
								func(cx *core.Scope, row func() protocol.TimelineRow, _ func() int) core.Node {
									preview := func() string { return promptPreview(row().Item.Text) }
									return ui.Tooltip{
										TextFunc:  preview,
										Placement: core.PlaceRight,
										Trigger: motion.Button{
											TestID:    "chat-outline-tick",
											LabelFunc: preview,
											OnPress:   func(core.PressEvent) { jump(row().Sequence) },
											Style:     core.Style{Group: "chat-outline-tick", Padding: core.Symmetric(3, 2), AlignItems: core.AlignStart},
											Children: []core.Node{
												core.View{
													Style: core.Style{Width: core.Pt(10), Height: core.Pt(3), CornerRadius: 2, Transition: motion.Outline},
													StyleFunc: func() core.Style {
														return core.Style{
															Background: colors.Border(),
															GroupStyle: &core.GroupStyle{Name: "chat-outline-tick", Hover: &core.Style{Width: core.Pt(18), Background: colors.Accent()}},
														}
													},
												},
											},
										},
									}
								}),
						},
					},
				},
			},
		},
	}
}

// promptPreview is a prompt's first line, cut to fit a tooltip.
func promptPreview(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	return clipEllipsis(text, 80)
}

func clipEllipsis(s string, maxRunes int) string {
	if len(s) <= maxRunes {
		return s
	}
	runes := 0
	for i := range s {
		if runes == maxRunes {
			return s[:i] + "…"
		}
		runes++
	}
	return s
}

// plainDocument shows text as written, its line breaks kept, so a TextView can show a prompt without reading Markdown in it and the transcript's find reaches it.
func plainDocument(text string) textview.Document {
	if text == "" {
		return textview.Document{Blocks: []textview.Block{textview.Paragraph{}}}
	}
	newlines := strings.Count(text, "\n")
	if newlines == 0 {
		return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: []textview.Inline{textview.Text{Text: text}}}}}
	}
	inl := make([]textview.Inline, 0, newlines*2+1)
	rest := text
	for {
		i := strings.IndexByte(rest, '\n')
		var line string
		if i < 0 {
			line = rest
		} else {
			line = rest[:i]
		}
		if line != "" {
			inl = append(inl, textview.Text{Text: line})
		}
		if i < 0 {
			break
		}
		inl = append(inl, textview.Break{})
		rest = rest[i+1:]
	}
	return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: inl}}}
}

// openReplyLink opens a link pressed in an assistant reply: a file in the editor, a URL where OpenWebLink says (Paseo assistant-file-links).
func openReplyLink(app *state.AppState, url string) {
	openLink(app, chatview.ClassifyLink(url, workspaceRoot(app)))
}

func workspaceRoot(app *state.AppState) string {
	if ws := app.SelectedWorkspace(); ws != nil {
		return ws.Cwd
	}
	return ""
}

func openLink(app *state.AppState, l chatview.Link) {
	switch l.Kind {
	case chatview.LinkExternal:
		app.OpenWebLink(l.URL)
	case chatview.LinkFile:
		app.OpenFileReference(l)
	}
}

// hostImageData reads a picture of folder cwd from the host for done, which gets nil when that fails.
func hostImageData(cx *core.Scope, app *state.AppState, cwd, rel string, done func([]byte)) {
	cl := app.Client()
	if cl == nil {
		done(nil)
		return
	}
	// The download is the image view's: unmounting it cancels the transfer and drops the result.
	parent := cx.Context()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		b, err := cl.DownloadFile(ctx, cwd, rel)
		if err != nil {
			b = nil
		}
		cx.Post(func() { done(b) })
	}()
}

// replyImage shows an image a reply refers to: a URL the platform loads, or a workspace file read through the daemon (Paseo assistant-image/file-acquisition.ts).
func replyImage(cx *core.Scope, app *state.AppState, img textview.Image) core.Node {
	root := ""
	if ws := app.SelectedWorkspace(); ws != nil {
		root = ws.Cwd
	}
	remote, rel := chatview.ImageSource(img.Src, root)
	return linkedImage(cx, app, img, remote, rel)
}

// openReplyImage shows a picture of a reply large, with the other pictures of session sessionID.
func openReplyImage(app *state.AppState, sessionID string, img textview.Image) {
	app.OpenConversationPicture(sessionID, state.LinkedPicture(img.Src, img.Alt, "", app.PictureDirectory(sessionID)))
}

// openDocumentImage shows a picture of the workspace file doc, whose text is markdown, large, with the document's others.
func openDocumentImage(app *state.AppState, doc, markdown string, img textview.Image) {
	cwd := app.PictureDirectory("")
	var among []state.Picture
	for _, other := range chatview.Images(markdown) {
		among = append(among, state.LinkedPicture(other.Src, other.Alt, doc, cwd))
	}
	app.OpenPictureAmong(state.LinkedPicture(img.Src, img.Alt, doc, cwd), among)
}

// documentImage shows an image that the workspace file doc refers to.
func documentImage(cx *core.Scope, app *state.AppState, doc string, img textview.Image) core.Node {
	root := ""
	if ws := app.SelectedWorkspace(); ws != nil {
		root = ws.Cwd
	}
	remote, rel := chatview.ImageSource(img.Src, root)
	if remote == "" {
		rel = chatview.ClassifyDocumentLink(img.Src, doc, root).Path
	}
	return linkedImage(cx, app, img, remote, rel)
}

// linkedImage shows img from the URL remote, or else from the workspace file rel. The text view around it already names it by its alternative text.
func linkedImage(cx *core.Scope, app *state.AppState, img textview.Image, remote, rel string) core.Node {
	ws := app.SelectedWorkspace()
	style := core.Style{MaxWidth: core.Pct(100), MaxHeight: core.Pt(420), CornerRadius: 6}
	if remote != "" {
		return core.Image{Source: core.ImageSource{URI: remote}, ResizeMode: core.Contain, Style: style.Merge(core.Style{Width: core.Pct(100), Height: core.Pt(240)})}
	}
	data := core.NewSignalFunc(cx, []byte(nil), nil)
	failed := core.NewSignal(cx, false)
	if ws != nil && rel != "" {
		hostImageData(cx, app, ws.Cwd, rel, func(b []byte) {
			if len(b) == 0 {
				failed.Set(true)
				return
			}
			data.Set(b)
		})
	} else {
		failed.Set(true)
	}
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return len(data.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.Image{SourceFunc: func() core.ImageSource { return core.ImageSource{Data: data.Get()} }, ResizeMode: core.Contain, Style: style.Merge(core.Style{Width: core.Pct(100), Height: core.Pt(240)})}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Text{
				ContentFunc: func() string {
					if failed.Get() {
						return nonEmpty(img.Alt, img.Src)
					}
					return ""
				},
				Style:     core.Style{FontSize: 12},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			}
		},
	}
}
