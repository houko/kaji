package thread

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (t *phoneThread) openSteps(turn int64) {
	t.steps.Set(turn)
	t.stepsOpen.Set(true)
}

// stepsSheet lists what the session did in a turn, flat and in order. It gives way to the page of an output and is back after it.
func (t *phoneThread) stepsSheet(cx *core.Scope) core.Node {
	app, colors := t.App, t.colors
	entry := core.NewMemoFunc(cx, func() chatview.PhoneEntry {
		turn := t.steps.Get()
		entries := t.entries.Get()
		for i := range entries {
			if entries[i].Kind == chatview.PhoneWork && entries[i].Turn == turn {
				return entries[i]
			}
		}
		return chatview.PhoneEntry{}
	}, equalPhoneEntry).Get
	searching, query := core.NewSignal(cx, false), core.NewSignal(cx, "")
	allSteps := core.NewMemoFunc(cx, func() []chatview.Step {
		if !t.stepsOpen.Get() {
			return nil
		}
		return chatview.Steps(entry().Steps)
	}, nil).Get
	steps := core.NewMemoFunc(cx, func() []chatview.Step {
		all := allSteps()
		if len(all) == 0 {
			return nil
		}
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		if q == "" {
			return all
		}
		fq := workspace.NewFoldQuery(q)
		var out []chatview.Step
		for i := range all {
			s := &all[i]
			if fq.Matches(reviewui.StepTitle(cx, *s)) {
				out = append(out, *s)
				continue
			}
			for j := range s.Rows {
				r := &s.Rows[j]
				if fq.Matches(reviewdata.ToolSummary(r.Item.Detail)) || fq.Matches(r.Item.Text) || fq.Matches(reviewdata.ToolOutput(r.Item.Detail)) {
					out = append(out, *s)
					break
				}
			}
		}
		return out
	}, nil).Get
	count := func() string { return locales.PhThreadSteps(cx, len(allSteps())) }
	field := &core.Ref{}
	// The rows stay while the sheet slides out, so its height does not change under it.
	shown := core.NewSignalFunc(cx, []chatview.Step(nil), nil)
	cx.Effect(func() {
		if t.stepsOpen.Get() {
			shown.Set(steps())
		}
	})
	return phone.Sheet{TestID: "thread-steps-sheet", NoTitle: true, Title: count, Open: func() bool { return t.stepsOpen.Get() && t.onTop() }, OnClose: func() {
		t.stepsOpen.Set(false)
		searching.Set(false)
		query.Set("")
	}, Children: []core.Node{
		core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
			cx.Post(field.Focus)
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Left: phone.Inset, Right: 4}, MinHeight: core.Pt(52)}, Children: []core.Node{
				ui.Input{TestID: "thread-steps-find", Ref: field, Value: query.Get, OnChange: query.Set, PlaceholderFunc: func() string { return locales.PhThreadFindSteps(cx) }, LabelFunc: func() string { return locales.PhThreadFindSteps(cx) }, Style: phone.Grow.Merge(core.Style{MinHeight: core.Pt(phone.Target), FontSize: 16}).Merge(phone.Rounded(phone.RadiusButton))},
				phone.IconButton{TestID: "thread-steps-find-close", Icon: lucide.X, Label: func() string { return locales.ActionClose(cx) }, OnPress: func() { searching.Set(false); query.Set("") }},
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, Padding: core.Edges{Left: phone.Inset, Right: 6}, MinHeight: core.Pt(52)}, Children: []core.Node{
				core.Text{Role: core.RoleHeader, ContentFunc: count, Style: phone.TypeName, StyleFunc: theme.Colored(colors.Text), MaxLines: 1},
				phone.Label(func() string { return phoneSpan(cx, entry().Elapsed) }, phone.TypeBody.Merge(phone.Grow), colors.Muted, 1),
				phone.IconButton{TestID: "thread-steps-search", Icon: lucide.Search, Label: func() string { return locales.PhThreadFindSteps(cx) }, OnPress: func() { searching.Set(true) }},
			}}
		}},
		core.EachFunc(shown.Get, func(s chatview.Step) string { return s.Key }, reviewui.EqualStep, func(cx *core.Scope, step func() chatview.Step, _ func() int) core.Node {
			return reviewui.StepRow(cx, app, step, true)
		}),
	}}
}

// outputPage is a step in full. id names the session and the rows of the step.
func outputPage(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := phone.ColorsOf(cx)
	at := strings.LastIndexByte(id, ':')
	session := id[:max(0, at)]
	rawSeqs := strings.Split(id[at+1:], ",")
	targetSeqs := make([]int64, 0, len(rawSeqs))
	for _, raw := range rawSeqs {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			targetSeqs = append(targetSeqs, v)
		}
	}
	step := core.NewMemoFunc(cx, func() chatview.Step {
		var s chatview.Step
		rows := app.TimelineSignal(session).Get()
		if len(rows) == 0 || len(targetSeqs) == 0 {
			return s
		}
		// Fast O(K log N) lookup when timeline rows are sequence-sorted (the invariant for timelines).
		if len(targetSeqs) == 1 {
			target := targetSeqs[0]
			if pos, ok := slices.BinarySearchFunc(rows, target, func(r protocol.TimelineRow, t int64) int {
				return cmp.Compare(r.Sequence, t)
			}); ok {
				s.Rows = rows[pos : pos+1 : pos+1]
				return s
			}
		}
		for i := range rows {
			seq := rows[i].Sequence
			for _, want := range targetSeqs {
				if seq == want {
					s.Rows = append(s.Rows, rows[i])
					break
				}
			}
		}
		return s
	}, reviewui.EqualStep).Get
	header := func(cx *core.Scope, trailing core.Node) core.Node {
		return phone.PushHeader{Title: func() string {
			if s := step(); len(s.Rows) > 0 {
				return reviewui.StepTitle(cx, s)
			}
			return ""
		}, Detail: func() string {
			if s := step(); len(s.Rows) == 1 {
				text, _ := reviewui.StepDetail(s)
				return text
			}
			return ""
		}, Lined: true, Trailing: trailing, Back: phone.Back(cx, app)}
	}
	return core.Show{When: func() bool { return len(step().Rows) > 1 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "thread-output", Style: phone.Fill, Children: []core.Node{header(cx, nil), phone.Column("thread-output-files", core.Dynamic(func(cx *core.Scope) core.Node {
			var rows []core.Node
			for _, r := range step().Rows {
				file := r.Item.Detail.FilePath
				rows = append(rows, phone.ActionRow{TestID: "thread-output-file", Icon: lucide.FileText, Text: func() string { return file }, Push: true, OnPress: func() { app.OpenFileLink(file) }})
			}
			return phone.Actions(cx, rows...)
		}))}}
	}, Else: func(cx *core.Scope) core.Node {
		row := func() protocol.TimelineRow {
			if s := step(); len(s.Rows) > 0 {
				return s.Row()
			}
			return protocol.TimelineRow{}
		}
		text := func() string {
			if r := row(); r.Item.Detail == nil {
				return r.Item.Text
			}
			return reviewdata.ToolOutput(row().Item.Detail)
		}
		said := core.Untracked(cx, row).Item.Detail == nil
		return core.View{TestID: "thread-output", Style: phone.Fill, Children: []core.Node{
			header(cx, core.Group{
				core.Show{When: func() bool { return app.EventSource(row()) != nil }, Then: func(cx *core.Scope) core.Node {
					return phone.IconButton{TestID: "event-source", Icon: lucide.ArrowUpRight, Label: func() string { return locales.ShellOpen(cx) }, OnPress: func() { app.OpenEventSource(session, core.Untracked(cx, row)) }}
				}},
				phone.IconButton{TestID: "thread-output-copy", Icon: lucide.Copy, Label: func() string { return locales.ActionCopy(cx) }, OnPress: func() {
					cx.SetClipboard(core.Untracked(cx, text))
					cx.PlayHaptic(core.HapticLight)
				}},
			}),
			core.Scroll{Behavior: phone.Typing, TestID: "thread-output-text", Style: phone.Fill, StyleFunc: theme.Filled(colors.CodeFill), Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
				if said {
					return phone.Pad(0, core.View{Style: core.Style{Padding: core.Symmetric(14, 0)}, Children: []core.Node{reviewui.PhoneText(cx, app, text, false, true, nil)}})
				}
				shown := func() string { return reviewdata.BesidesEdit(row().Item.Detail) }
				chunks := core.NewMemoFunc(cx, func() []string { return chunksOf(shown(), reviewui.OutputChunk) }, nil).Get
				return core.Group{core.Show{When: func() bool { _, _, ok := reviewdata.ToolEdit(row().Item.Detail); return ok }, Then: func(cx *core.Scope) core.Node { return stepDiff(cx, row) }}, core.View{Selectable: true, Style: core.Style{Padding: core.Symmetric(12, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
					core.Each(func() []int {
						n := make([]int, len(chunks()))
						for i := range n {
							n[i] = i
						}
						return n
					}, func(i int) int { return i }, func(cx *core.Scope, i func() int, _ func() int) core.Node {
						return phone.Label(func() string {
							if all := chunks(); i() < len(all) {
								return all[i()]
							}
							return ""
						}, phone.TypeMono, colors.Text, 0)
					}),
				}}}
			})}},
		}}
	}}
}

// stepDiffLines is how long an edit in the page of a step gets before it scrolls on its own.
const stepDiffLines = 400

// stepDiff shows the edit of a step like the page of changes does, without the numbers it does not know.
func stepDiff(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	before := core.NewMemo(cx, func() string { b, _, _ := reviewdata.ToolEdit(row().Item.Detail); return b }).Get
	after := core.NewMemo(cx, func() string { _, a, _ := reviewdata.ToolEdit(row().Item.Detail); return a }).Get
	view := basediff.DiffView{
		TestID: "thread-output-diff", OldValue: before, NewValue: after,
		LanguageFunc: func() string {
			if d := row().Item.Detail; d != nil {
				return d.FilePath
			}
			return ""
		},
		Unified: true, NoLineNumbers: true, SoftWrap: true, FitContent: true, Selectable: true, Indicators: basediff.IndicatorNone,
		FontFamily: phone.TypeMono.FontFamily, FontSize: phone.TypeMono.FontSize, LineHeight: phone.TypeMono.LineHeight, StylesFunc: diffStyles(cx),
	}
	// A view that fits its lines makes all of them at once, which takes too long for a large file.
	if core.Untracked(cx, func() int { return strings.Count(before(), "\n") + strings.Count(after(), "\n") }) > stepDiffLines {
		view.FitContent, view.Style = false, core.Style{Height: core.Pt(560)}
	}
	return view
}

// chunksOf cuts s into texts of at most n lines, as one text of a whole log is slow to lay out.
func chunksOf(s string, n int) []string {
	if n <= 0 {
		return []string{s}
	}
	newlines := strings.Count(s, "\n")
	if newlines < n {
		return []string{s}
	}
	out := make([]string, 0, newlines/n+1)
	start := 0
	pos := 0
	count := 0
	for {
		nl := strings.IndexByte(s[pos:], '\n')
		if nl < 0 {
			out = append(out, s[start:])
			return out
		}
		abs := pos + nl
		count++
		if count == n {
			out = append(out, s[start:abs])
			start = abs + 1
			count = 0
		}
		pos = abs + 1
	}
}
