package review

import (
	"path"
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
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// stepEdge is where a step's text and its hairline start.
	StepEdge core.Points = 50
	// failedLines is how much of a failed step's output its row shows, and outputChunk how many lines of a long output go into one text.
	failedLines = 12
	OutputChunk = 200
)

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
	return reviewdata.ToolIcon(r.Item.Detail)
}

// StepTitle says in words what a step did.
func StepTitle(cx *core.Scope, s chatview.Step) string {
	r := s.Row()
	switch r.Item.Type {
	case protocol.TimelineReasoning:
		return locales.PhThreadThought(cx)
	case protocol.TimelineAssistantMessage:
		return OneLine(r.Item.Text)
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
			return reviewdata.UpperFirst(locales.PhThreadRead(cx, len(s.Rows)))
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
		return reviewdata.NonEmpty(d.Description, locales.PhThreadCommandRan(cx))
	case protocol.ToolDetailSubAgent:
		return reviewdata.NonEmpty(d.Description, locales.PhThreadSubagent(cx))
	}
	return reviewdata.NonEmpty(d.Description, r.Item.ToolName)
}

// StepDetail is what a step did it with: a command, a query or the files.
func StepDetail(s chatview.Step) (text string, mono bool) {
	r := s.Row()
	switch r.Item.Type {
	case protocol.TimelineReasoning:
		return OneLine(r.Item.Text), false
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
	if d := r.Item.Detail; d != nil && reviewdata.ToolSummary(d) != d.Description {
		return OneLine(reviewdata.ToolSummary(d)), true
	}
	return "", false
}

// StepRow is a step with what it was done with. Unless whole is set it does not open the rest, which only the steps of a conversation of its own have a page for.
func StepRow(cx *core.Scope, app *state.AppState, step func() chatview.Step, whole bool) core.Node {
	colors := phone.ColorsOf(cx)
	detail := func() protocol.ToolCallDetail {
		if d := step().Row().Item.Detail; d != nil {
			return *d
		}
		return protocol.ToolCallDetail{}
	}
	title := func() string { return StepTitle(cx, step()) }
	kind := core.Untracked(cx, step).Row().Item.Type
	delta := func() (int, int) {
		switch d := detail(); d.Type {
		case protocol.ToolDetailEdit:
			return chatview.LineDelta(d.OldString, d.NewString)
		case protocol.ToolDetailWrite:
			return chatview.LineDelta("", reviewdata.NonEmpty(d.Content, d.NewString))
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
			PhoneCounts(cx, "", phone.TypeMono.Merge(core.Style{LineHeight: 22}), func() int { n, _ := delta(); return n }, func() int { _, n := delta(); return n }),
		}},
		core.Show{When: func() bool { text, _ := StepDetail(step()); return text != "" }, Then: func(*core.Scope) core.Node {
			style := phone.TypeMeta
			if _, mono := StepDetail(core.Untracked(cx, step)); mono {
				style = phone.TypeMono.Merge(core.Style{LineHeight: 20})
			}
			return phone.Label(func() string { text, _ := StepDetail(step()); return text }, style, colors.Faint, 1)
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
	under := core.Style{Padding: core.Edges{Left: StepEdge, Right: phone.Inset}}
	if kind == protocol.TimelineTodo {
		kids = append(kids, core.View{Style: under.Merge(core.Style{Gap: 6, Margin: core.Edges{Bottom: 12}}), Children: []core.Node{
			core.Each(func() []protocol.TodoItem { return step().Row().Item.Todos }, func(it protocol.TodoItem) string { return it.ID + it.Content }, func(cx *core.Scope, it func() protocol.TodoItem, _ func() int) core.Node { return todoLine(cx, it) }),
		}})
	}
	kids = append(kids, reviewdata.ToolPictures(cx, app, func() protocol.TimelineRow { return step().Row() }, core.Style{Padding: core.Edges{Left: StepEdge, Right: phone.Inset, Bottom: 12}}))
	output := func() string { return strings.TrimRight(detail().Output, "\n") }
	lineCount := func() int { return strings.Count(output(), "\n") + 1 }
	kids = append(kids, core.Show{When: func() bool { return step().Failed() && output() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: under, Children: []core.Node{
			core.View{TestID: "thread-step-output", Style: core.Style{Padding: core.Symmetric(10, 12)}.Merge(phone.Rounded(phone.RadiusBox)), StyleFunc: theme.Filled(colors.CommandFill), Children: []core.Node{
				phone.Label(func() string {
					return TailLines(output(), failedLines)
				}, phone.TypeMono.Merge(core.Style{LineHeight: 20}), colors.Muted, 0),
			}},
			core.Show{When: func() bool { return whole && lineCount() > failedLines }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{AlignItems: core.AlignStart, Margin: core.Edges{Left: -8}}, Children: []core.Node{
					phone.TextAction(cx, "thread-step-full", func() string { return locales.PhThreadOutputLines(cx, lineCount()) }, open),
				}}
			}, Else: func(*core.Scope) core.Node { return core.View{Style: core.Style{Height: core.Pt(13)}} }},
		}}
	}}, phone.Hairline(cx, StepEdge))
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
	return reviewdata.ToolOutput(r.Item.Detail) != ""
}

// openStep shows the whole of a step: the file it read, the sub-agent it started, or a page with its output.
func openStep(app *state.AppState, s chatview.Step) {
	r := s.Row()
	switch d := r.Item.Detail; {
	case len(s.Rows) == 1 && d != nil && d.Type == protocol.ToolDetailRead:
		app.OpenFileLink(d.FilePath)
		return
	case core.Untracked(app.Scope, func() bool { return reviewdata.ProviderSubagentFor(app, r) != "" }):
		app.OpenSubagentTranscript(r.SessionID, core.Untracked(app.Scope, func() string { return reviewdata.ProviderSubagentFor(app, r) }))
		return
	}
	seqs := make([]string, len(s.Rows))
	for i, r := range s.Rows {
		seqs[i] = strconv.FormatInt(r.Sequence, 10)
	}
	app.Shell.OpenPhoneDetail(state.PhoneThreadDetail, "output:"+r.SessionID+":"+strings.Join(seqs, ","))
}

// TailLines returns at most the last n newline-separated lines of s without allocating.
func TailLines(s string, n int) string {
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
