package workspace

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// stepEdge is where a step's text and its hairline start.
	stepEdge core.Points = 50
	// failedLines is how much of a failed step's output its row shows, and outputChunk how many lines of a long output go into one text.
	failedLines = 12
	outputChunk = 200
)

func (t *phoneThread) openSteps(turn int64) {
	t.steps.Set(turn)
	t.stepsOpen.Set(true)
}

// stepsSheet lists what the session did in a turn, flat and in order. It gives way to the page of an output and is back after it.
func (t *phoneThread) stepsSheet(cx *core.Scope) core.Node {
	app, colors := t.app, t.colors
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
		fq := newFoldQuery(q)
		var out []chatview.Step
		for i := range all {
			s := &all[i]
			if fq.matches(stepTitle(cx, *s)) {
				out = append(out, *s)
				continue
			}
			for j := range s.Rows {
				r := &s.Rows[j]
				if fq.matches(toolSummary(r.Item.Detail)) || fq.matches(r.Item.Text) || fq.matches(toolOutput(r.Item.Detail)) {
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
		core.EachFunc(shown.Get, func(s chatview.Step) string { return s.Key }, equalStep, func(cx *core.Scope, step func() chatview.Step, _ func() int) core.Node {
			return stepRow(cx, app, step, true)
		}),
	}}
}

// stepIcon draws a step: a tool call by its kind, passed ones of a command in green and failed ones in rose.
func stepIcon(s chatview.Step) phone.Icon {
	r := s.Row()
	switch r.Item.Type {
	case protocol.TimelineReasoning:
		return lucide.Lightbulb
	case protocol.TimelineTodo:
		return lucide.ListTodo
	case protocol.TimelineAssistantMessage:
		return lucide.MessageSquareText
	}
	if r.Item.Detail != nil {
		switch r.Item.Detail.Type {
		case protocol.ToolDetailShell:
			return lucide.Terminal
		case protocol.ToolDetailRead:
			return lucide.FileText
		case protocol.ToolDetailEdit:
			return lucide.FilePen
		case protocol.ToolDetailWrite:
			return lucide.FilePlus
		case protocol.ToolDetailSearch:
			return lucide.TextSearch
		}
	}
	return toolIcon(r.Item.Detail)
}

// stepTitle says in words what a step did.
func stepTitle(cx *core.Scope, s chatview.Step) string {
	r := s.Row()
	switch r.Item.Type {
	case protocol.TimelineReasoning:
		return locales.PhThreadThought(cx)
	case protocol.TimelineAssistantMessage:
		return oneLine(r.Item.Text)
	case protocol.TimelineTodo:
		done := 0
		for _, it := range r.Item.Todos {
			if it.Status == "completed" {
				done++
			}
		}
		return locales.PhThreadTasks(cx, strconv.Itoa(done), strconv.Itoa(len(r.Item.Todos)))
	}
	d := r.Item.Detail
	if d == nil {
		return r.Item.ToolName
	}
	file := path.Base(d.FilePath)
	switch d.Type {
	case protocol.ToolDetailRead:
		if len(s.Rows) > 1 {
			return upperFirst(locales.PhThreadRead(cx, len(s.Rows)))
		}
		return locales.PhThreadReadOne(cx, file)
	case protocol.ToolDetailEdit:
		return locales.PhThreadChanged(cx, file)
	case protocol.ToolDetailWrite:
		return locales.PhThreadCreated(cx, file)
	case protocol.ToolDetailSearch:
		return locales.PhThreadSearch(cx)
	case protocol.ToolDetailFetch:
		return locales.PhThreadFetched(cx)
	case protocol.ToolDetailShell:
		return nonEmpty(d.Description, locales.PhThreadCommandRan(cx))
	case protocol.ToolDetailSubAgent:
		return nonEmpty(d.Description, locales.PhThreadSubagent(cx))
	}
	return nonEmpty(d.Description, r.Item.ToolName)
}

// stepDetail is what a step did it with: a command, a query or the files.
func stepDetail(s chatview.Step) (text string, mono bool) {
	r := s.Row()
	switch r.Item.Type {
	case protocol.TimelineReasoning:
		return oneLine(r.Item.Text), false
	case protocol.TimelineAssistantMessage, protocol.TimelineTodo:
		return "", false
	}
	if len(s.Rows) > 1 {
		names := make([]string, len(s.Rows))
		for i, r := range s.Rows {
			names[i] = path.Base(r.Item.Detail.FilePath)
		}
		return strings.Join(names, ", "), true
	}
	if d := r.Item.Detail; d != nil && toolSummary(d) != d.Description {
		return oneLine(toolSummary(d)), true
	}
	return "", false
}

// stepRow is a step with what it was done with. Unless whole is set it does not open the rest, which only the steps of a conversation of its own have a page for.
func stepRow(cx *core.Scope, app *state.AppState, step func() chatview.Step, whole bool) core.Node {
	colors := phone.ColorsOf(cx)
	detail := func() protocol.ToolCallDetail {
		if d := step().Row().Item.Detail; d != nil {
			return *d
		}
		return protocol.ToolCallDetail{}
	}
	title := func() string { return stepTitle(cx, step()) }
	kind := core.Untracked(cx, step).Row().Item.Type
	delta := func() (int, int) {
		switch d := detail(); d.Type {
		case protocol.ToolDetailEdit:
			return chatview.LineDelta(d.OldString, d.NewString)
		case protocol.ToolDetailWrite:
			return chatview.LineDelta("", nonEmpty(d.Content, d.NewString))
		}
		return 0, 0
	}
	running := func() bool { return step().Row().Item.ToolStatus == protocol.ToolCallRunning }
	icon := core.Show{When: running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 17, LineWidth: 2, Tint: colors.Up} }, Else: func(*core.Scope) core.Node {
		return theme.IconOf(func() *core.SVG { return stepIcon(step())() }, 20, func() core.Color {
			s := step()
			switch {
			case s.Failed():
				return colors.Danger()
			case detail().Type == protocol.ToolDetailShell && s.Row().Item.ToolStatus == protocol.ToolCallCompleted:
				return colors.Up()
			}
			return colors.Text()
		})
	}}
	lines := 1
	if kind == protocol.TimelineAssistantMessage {
		lines = 3
	}
	words := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 10}, Children: []core.Node{
			phone.Label(title, phone.TypeLabel.Merge(phone.Grow), colors.Text, lines),
			phoneCounts(cx, "", phone.TypeMono.Merge(core.Style{LineHeight: 22}), func() int { n, _ := delta(); return n }, func() int { _, n := delta(); return n }),
		}},
		core.Show{When: func() bool { text, _ := stepDetail(step()); return text != "" }, Then: func(*core.Scope) core.Node {
			style := phone.TypeMeta
			if _, mono := stepDetail(core.Untracked(cx, step)); mono {
				style = phone.TypeMono.Merge(core.Style{LineHeight: 20})
			}
			return phone.Label(func() string { text, _ := stepDetail(step()); return text }, style, colors.Faint, 1)
		}},
	}
	open := func() { openStep(app, core.Untracked(cx, step)) }
	opens := func() bool { return whole && stepOpens(step()) }
	row := core.Style{Direction: core.Row, Gap: 14, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Top: 11, Bottom: 11}, MinHeight: core.Pt(phone.Target)}
	head := []core.Node{
		core.View{Style: core.Style{Width: core.Pt(20), Height: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{icon}},
		core.View{Style: phone.Grow.Merge(core.Style{Gap: 1, JustifyContent: core.JustifyCenter}), Children: words},
	}
	kids := []core.Node{core.Show{When: opens, Then: func(cx *core.Scope) core.Node {
		return base.Button{TestID: "thread-step", LabelFunc: title, OnPress: func(core.PressEvent) { open() }, Style: row, StyleFunc: phone.Pressed(cx), Children: head}
	}, Else: func(cx *core.Scope) core.Node { return core.View{TestID: "thread-step", Style: row, Children: head} }}}
	under := core.Style{Padding: core.Edges{Left: stepEdge, Right: phone.Inset}}
	if kind == protocol.TimelineTodo {
		kids = append(kids, core.View{Style: under.Merge(core.Style{Gap: 6, Margin: core.Edges{Bottom: 12}}), Children: []core.Node{
			core.Each(func() []protocol.TodoItem { return step().Row().Item.Todos }, func(it protocol.TodoItem) string { return it.ID + it.Content }, func(cx *core.Scope, it func() protocol.TodoItem, _ func() int) core.Node { return todoLine(cx, it) }),
		}})
	}
	output := func() string { return strings.TrimRight(detail().Output, "\n") }
	lineCount := func() int { return strings.Count(output(), "\n") + 1 }
	kids = append(kids, core.Show{When: func() bool { return step().Failed() && output() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: under, Children: []core.Node{
			core.View{TestID: "thread-step-output", Style: core.Style{Padding: core.Symmetric(10, 12)}.Merge(phone.Rounded(phone.RadiusBox)), StyleFunc: theme.Filled(colors.CommandFill), Children: []core.Node{
				phone.Label(func() string {
					return tailLines(output(), failedLines)
				}, phone.TypeMono.Merge(core.Style{LineHeight: 20}), colors.Muted, 0),
			}},
			core.Show{When: func() bool { return whole && lineCount() > failedLines }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{AlignItems: core.AlignStart, Margin: core.Edges{Left: -8}}, Children: []core.Node{
					phone.TextAction(cx, "thread-step-full", func() string { return locales.PhThreadOutputLines(cx, lineCount()) }, open),
				}}
			}, Else: func(*core.Scope) core.Node { return core.View{Style: core.Style{Height: core.Pt(13)}} }},
		}}
	}}, phone.Hairline(cx, stepEdge))
	return core.View{Children: kids}
}

// todoLine is one item of a task list.
func todoLine(cx *core.Scope, it func() protocol.TodoItem) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, Gap: 9}, Children: []core.Node{
		core.View{Style: core.Style{Height: core.Pt(22), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(func() *core.SVG {
			switch it().Status {
			case "completed":
				return lucide.CircleCheck()
			case "in_progress":
				return lucide.CircleDot()
			}
			return lucide.Circle()
		}, 17, func() core.Color {
			switch it().Status {
			case "completed":
				return colors.Up()
			case "in_progress":
				return colors.Text()
			}
			return colors.Faint()
		})}},
		phone.Label(func() string { return it().Content }, phone.TypeBody.Merge(phone.Grow), colors.Muted, 0),
	}}
}

// stepOpens reports whether a step has more to show than its row.
func stepOpens(s chatview.Step) bool {
	r := s.Row()
	switch {
	case len(s.Rows) > 1:
		return true
	case r.Item.Type == protocol.TimelineTodo:
		return false
	case r.Item.Detail == nil:
		return r.Item.Text != ""
	case r.Item.Detail.Type == protocol.ToolDetailRead:
		return r.Item.Detail.FilePath != ""
	}
	return toolOutput(r.Item.Detail) != ""
}

// openStep shows the whole of a step: the file it read, the sub-agent it started, or a page with its output.
func openStep(app *state.AppState, s chatview.Step) {
	r := s.Row()
	switch d := r.Item.Detail; {
	case len(s.Rows) == 1 && d != nil && d.Type == protocol.ToolDetailRead:
		app.OpenFileLink(d.FilePath)
		return
	case core.Untracked(app.Scope, func() bool { return providerSubagentFor(app, r) != "" }):
		app.OpenSubagentTranscript(r.SessionID, core.Untracked(app.Scope, func() string { return providerSubagentFor(app, r) }))
		return
	}
	seqs := make([]string, len(s.Rows))
	for i, r := range s.Rows {
		seqs[i] = strconv.FormatInt(r.Sequence, 10)
	}
	app.Shell.OpenPhoneDetail(state.PhoneThreadDetail, "output:"+r.SessionID+":"+strings.Join(seqs, ","))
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
	}, equalStep).Get
	header := func(cx *core.Scope, trailing core.Node) core.Node {
		return phone.PushHeader{Title: func() string {
			if s := step(); len(s.Rows) > 0 {
				return stepTitle(cx, s)
			}
			return ""
		}, Detail: func() string {
			if s := step(); len(s.Rows) == 1 {
				text, _ := stepDetail(s)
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
			return toolOutput(row().Item.Detail)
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
					return phone.Pad(0, core.View{Style: core.Style{Padding: core.Symmetric(14, 0)}, Children: []core.Node{phoneText(cx, app, text, false, true, nil)}})
				}
				chunks := core.NewMemoFunc(cx, func() []string { return chunksOf(text(), outputChunk) }, nil).Get
				return core.View{Selectable: true, Style: core.Style{Padding: core.Symmetric(12, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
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
				}}
			})}},
		}}
	}}
}

// tailLines returns at most the last n newline-separated lines of s without allocating.
func tailLines(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	end := len(s)
	found := 0
	for {
		idx := strings.LastIndexByte(s[:end], '\n')
		if idx < 0 {
			return s
		}
		found++
		if found == n {
			return s[idx+1:]
		}
		end = idx
	}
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
