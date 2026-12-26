package phone

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RequestPlace is where a RequestCard stands, which decides how much of the request it shows.
type RequestPlace uint8

const (
	// InDeck is the Control page: who asks, four lines, and the answers that need no typing.
	InDeck RequestPlace = iota
	// InThread is the conversation: the whole request with every answer.
	InThread
	// InDock is the foot of one of the workspace's tools: as in the deck, without the head.
	InDock
)

const (
	// shortLines is how much of a command the deck shows, and threadLines the conversation before it is opened.
	shortLines  = 4
	threadLines = 12
	// deckChoices is the most options a question may have to be answered from the deck.
	deckChoices = 4
	// shortChoice is how many characters a choice may have to share its row with another.
	shortChoice = 10
)

// RequestCard is one thing the app waits for the user to decide: a permission, a question, a plan or a finished mission. Mount one card for each Request.Key (Requests does): a card keeps the request it was given, and ignores taps for state.CardGuard after it came up, which were meant for the one before. The outcome of its answer takes the answers' place while state.ControlState holds it.
type RequestCard struct {
	App     *state.AppState
	Request state.ControlRequest
	Place   RequestPlace
	// TestID starts the ids of the card's parts, "request" when empty.
	TestID string
	// Avatar, Name and Work are who asks and what they work on, for the deck's head. Queue stands at its right.
	Avatar     core.Node
	Name, Work func() string
	Queue      core.Node
	// Note stands under a permission's command.
	Note core.Node
	// OnOpen shows the request in full: its conversation, or its order.
	OnOpen func()
}

// RequestKind says what req asks for, in a line.
func RequestKind(cx *core.Scope, req state.ControlRequest) string {
	switch req.Kind {
	case state.ControlPermission:
		p := req.Card.Permission
		switch {
		case p.Command != "":
			return locales.PhoneAsksCommand(cx)
		case p.FilePath != "" && editsFiles(p.ToolName):
			return locales.PhoneAsksEdit(cx)
		}
		return locales.PhoneAsksUse(cx, p.ToolName)
	case state.ControlPlan:
		return locales.PhoneAsksPlan(cx)
	case state.ControlAccept:
		return locales.PhoneAsksAccept(cx)
	}
	if n := len(req.Card.Question.Questions); n > 1 {
		return locales.PhoneAsksQuestions(cx, n)
	}
	return locales.PhoneAsksQuestion(cx)
}

// editsFiles reports whether tool, by the names the providers give theirs, changes the file it asks about.
func editsFiles(tool string) bool {
	switch tool {
	case "Edit", "EditFile", "Write", "WriteFile", "ApplyPatch", "FileChange", "MultiEdit", "NotebookEdit":
		return true
	case "Bash", "Read", "ReadFile", "Search", "Grep", "Glob", "LS", "WebFetch", "WebSearch", "Task", "Agent":
		return false
	}
	return containsASCIIFold(tool, "edit") ||
		containsASCIIFold(tool, "write") ||
		containsASCIIFold(tool, "patch") ||
		containsASCIIFold(tool, "filechange")
}

// containsASCIIFold reports whether s contains the lowercase ASCII substring needle, ignoring ASCII case.
func containsASCIIFold(s, needle string) bool {
	n := len(needle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := needle[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func requestIcon(kind state.ControlRequestKind) Icon {
	switch kind {
	case state.ControlPermission:
		return lucide.SquareTerminal
	case state.ControlPlan:
		return lucide.ListTodo
	case state.ControlAccept:
		return lucide.ClipboardCheck
	}
	return lucide.MessageCircleQuestionMark
}

// permissionText is what a permission would do, in full: its command, else the file or the description it names.
func permissionText(p protocol.SessionPermissionRequest) (text string, mono bool) {
	if t := strings.TrimSpace(p.Command); t != "" {
		return t, true
	}
	if t := strings.TrimSpace(p.FilePath); t != "" {
		return t, true
	}
	if t := strings.TrimSpace(p.Description); t != "" {
		return t, false
	}
	if t := strings.TrimSpace(p.Title); t != "" {
		return t, false
	}
	return "", false
}

// joiner forbids a line break and takes no room. Text styles have no option for where lines break: https://github.com/nsgo-dev/nsgo/issues/5479
const joiner = "\u2060"

// unbrokenCharClass classifies ASCII bytes for unbroken: 0 = punct/break-worthy, 1 = word, 2 = space.
var unbrokenCharClass = [128]uint8{
	' ': 2, '\t': 2, '\n': 2, '\r': 2,
	'0': 1, '1': 1, '2': 1, '3': 1, '4': 1, '5': 1, '6': 1, '7': 1, '8': 1, '9': 1,
	'A': 1, 'B': 1, 'C': 1, 'D': 1, 'E': 1, 'F': 1, 'G': 1, 'H': 1, 'I': 1, 'J': 1,
	'K': 1, 'L': 1, 'M': 1, 'N': 1, 'O': 1, 'P': 1, 'Q': 1, 'R': 1, 'S': 1, 'T': 1,
	'U': 1, 'V': 1, 'W': 1, 'X': 1, 'Y': 1, 'Z': 1, '_': 1,
	'a': 1, 'b': 1, 'c': 1, 'd': 1, 'e': 1, 'f': 1, 'g': 1, 'h': 1, 'i': 1, 'j': 1,
	'k': 1, 'l': 1, 'm': 1, 'n': 1, 'o': 1, 'p': 1, 'q': 1, 'r': 1, 's': 1, 't': 1,
	'u': 1, 'v': 1, 'w': 1, 'x': 1, 'y': 1, 'z': 1,
}

// unbroken is command so that a line breaks at its spaces only: a break after the hyphen of "-count" reads as another flag. One word longer than a line still breaks, as it has to.
func unbroken(command string) string {
	n := len(command)
	if n < 2 {
		return command
	}
	// Count exact insertion points first so strings.Builder allocates once at the exact final size, and return immediately with 0 allocs if none exist.
	inserts := 0
	for i := 0; i < n; {
		c := command[i]
		var next int
		var needCheck bool
		if c < utf8.RuneSelf {
			next = i + 1
			needCheck = unbrokenCharClass[c] == 0
		} else {
			_, size := utf8.DecodeRuneInString(command[i:])
			next = i + size
			needCheck = true
		}
		if needCheck && next < n {
			nc := command[next]
			if nc >= utf8.RuneSelf || unbrokenCharClass[nc] != 2 {
				inserts++
			}
		}
		i = next
	}
	if inserts == 0 {
		return command
	}
	var b strings.Builder
	b.Grow(n + inserts*len(joiner))
	lastCopied := 0
	for i := 0; i < n; {
		c := command[i]
		var next int
		var needCheck bool
		if c < utf8.RuneSelf {
			next = i + 1
			needCheck = unbrokenCharClass[c] == 0
		} else {
			_, size := utf8.DecodeRuneInString(command[i:])
			next = i + size
			needCheck = true
		}
		if needCheck && next < n {
			nc := command[next]
			if nc >= utf8.RuneSelf || unbrokenCharClass[nc] != 2 {
				b.WriteString(command[lastCopied:next])
				b.WriteString(joiner)
				lastCopied = next
			}
		}
		i = next
	}
	b.WriteString(command[lastCopied:])
	return b.String()
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

// containsCommaOption reports whether label appears as an exact element of the ", "-delimited string csv without allocating.
func containsCommaOption(csv, label string) bool {
	for {
		idx := strings.Index(csv, ", ")
		if idx < 0 {
			return csv == label
		}
		if csv[:idx] == label {
			return true
		}
		csv = csv[idx+2:]
	}
}

// requestCard is a mounted RequestCard.
type requestCard struct {
	RequestCard
	cx     *core.Scope
	colors Colors
	// ready is when the card starts to take taps.
	ready time.Time
}

func (r RequestCard) Render(cx *core.Scope) core.Node {
	if r.TestID == "" {
		r.TestID = "request"
	}
	c := &requestCard{RequestCard: r, cx: cx, colors: ColorsOf(cx)}
	c.guard()
	var body []core.Node
	switch r.Request.Kind {
	case state.ControlPermission:
		body = c.permission()
	case state.ControlPlan:
		body = c.plan()
	case state.ControlAccept:
		body = c.accept()
	default:
		body = c.question()
	}
	pad := core.All(14)
	if r.Place == InThread {
		pad = core.Edges{Top: 13, Left: 14, Right: 14, Bottom: 14}
	}
	return core.View{TestID: r.TestID + "-card", Role: core.RoleGroup, LabelFunc: func() string { return RequestKind(cx, r.Request) }, Style: core.Style{Padding: pad, Gap: 12}.Merge(Rounded(RadiusDeck)), StyleFunc: theme.Filled(c.colors.Surface), Children: append([]core.Node{c.head()}, body...)}
}

// guard has the card ignore taps for a moment, as what is under the finger has just changed.
func (c *requestCard) guard() { c.ready = c.cx.Now().Add(state.CardGuard) }

// guarded is press once the card takes taps.
func (c *requestCard) guarded(press func()) func() {
	return func() {
		if !c.cx.Now().Before(c.ready) {
			press()
		}
	}
}

// off reports whether nothing can be answered, as the host that asks does not hear it.
func (c *requestCard) off() bool { return c.Request.Card.HostID == "" && !Online(c.App) }

// answer sends the answer and says outcome in its place. Everything but forward work, such as a denial, gets the lighter haptic.
func (c *requestCard) answer(outcome string, forward bool, send func() bool) {
	if !c.App.Control.Answer(c.Request, outcome, send) {
		return
	}
	if forward {
		c.cx.PlayHaptic(core.HapticSuccess)
	} else {
		c.cx.PlayHaptic(core.HapticLight)
	}
	c.cx.Announce(outcome)
}

// answers shows the answers, or in their place the one that was given.
func (c *requestCard) answers(answers core.Node) core.Node {
	given := core.NewMemo(c.cx, func() string {
		h, _ := c.App.Control.Held(c.Request.Key)
		return h.Outcome
	}).Get
	return core.Show{When: func() bool { return given() != "" }, Then: func(*core.Scope) core.Node {
		return core.View{TestID: c.TestID + "-outcome", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(buttonHeight)}, Children: []core.Node{
			theme.Icon(lucide.Check, 19, c.colors.Up), Label(given, TypeLabel, c.colors.Muted, 1),
		}}
	}, Else: func(*core.Scope) core.Node { return answers }}
}

func (c *requestCard) button(id string, kind Kind, text func(*core.Scope) string, press func()) core.Node {
	return Equal(c.cx, Button{TestID: c.TestID + "-" + id, Kind: kind, Text: func() string { return text(c.cx) }, Disabled: c.off, OnPress: c.guarded(press)})
}

// open is a button that shows the request in full.
func (c *requestCard) open(text func(*core.Scope) string) core.Node {
	return Equal(c.cx, Button{TestID: c.TestID + "-open", Text: func() string { return text(c.cx) }, OnPress: c.guarded(c.OnOpen)})
}

// Equal gives a child of a row of buttons the same width as its neighbours, or on the narrowest phones a share by its label, so that none wraps.
func Equal(cx *core.Scope, n core.Node) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
		if cx.Env().Window().Width < 360 {
			return core.Style{}
		}
		return core.Style{FlexBasis: core.Pt(0)}
	}, Children: []core.Node{n}}
}

func buttonRow(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: children}
}

// head says who asks and what for in the deck, and what for elsewhere.
func (c *requestCard) head() core.Node {
	cx, colors := c.cx, c.colors
	kind := func() string { return RequestKind(cx, c.Request) }
	fill := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	if c.Place != InDeck {
		title := kind
		if c.Request.Kind == state.ControlAccept {
			title = func() string { return c.Request.Mission.Title }
		}
		kids := []core.Node{theme.IconOf(requestIcon(c.Request.Kind), 19, colors.Waiting), Label(title, TypeLabel.Merge(fill).Merge(core.Style{FontWeight: ui.Semibold}), colors.Text, 2)}
		if !c.Request.Since.IsZero() {
			kids = append(kids, Label(func() string { return c.Request.Since.Local().Format("15:04") }, TypeMeta, colors.Faint, 1))
		}
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(24)}, Children: kids}
	}
	name := Label(c.Name, TypeName.Merge(core.Style{FlexShrink: core.NoShrink}), colors.Text, 1)
	name.StyleFunc = func() core.Style {
		if c.Work != nil && c.Work() != "" {
			return core.Style{Color: colors.Text(), MaxWidth: core.Pct(60)}
		}
		return core.Style{Color: colors.Text(), MaxWidth: core.Pct(100)}
	}
	line := []core.Node{name}
	if c.Work != nil {
		line = append(line, Label(c.Work, TypeWork.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 1))
	}
	kids := []core.Node{base.Button{TestID: c.TestID + "-head", LabelFunc: func() string {
		name := c.Name()
		if c.Work != nil && c.Work() != "" {
			name += ", " + c.Work()
		}
		return name + ", " + kind()
	}, OnPress: func(core.PressEvent) { c.guarded(c.OnOpen)() }, Style: fill.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(Target)}), StyleFunc: Pressed(cx), Children: []core.Node{
		c.Avatar,
		core.View{Style: fill, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 7}, Children: line},
			Label(kind, TypeKind, colors.Waiting, 1),
		}},
	}}}
	if c.Queue != nil {
		kids = append(kids, c.Queue)
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: kids}
}

// box holds a command, a plan or a list of choices.
func (c *requestCard) box(children ...core.Node) core.Node {
	return core.View{TestID: c.TestID + "-text", Style: core.Style{Overflow: core.Hidden}.Merge(Rounded(RadiusBox)), StyleFunc: theme.Filled(c.colors.CommandFill), Children: children}
}

// permission asks to allow a command or another use of a tool. Allow shows only while every line does: a longer command opens first, here or in its conversation.
func (c *requestCard) permission() []core.Node {
	cx, colors := c.cx, c.colors
	p, card := c.Request.Card.Permission, c.Request.Card
	limit := shortLines
	if c.Place == InThread {
		limit = threadLines
	}
	text, mono := permissionText(p)
	long, whole := core.NewSignal(cx, text != ""), core.NewSignal(cx, false)
	style, shown := TypeBody, text
	if mono {
		style, shown = TypeMonoBox, unbroken(text)
	}
	var out []core.Node
	if text != "" {
		full := Label(func() string { return shown }, style, colors.Text, 0)
		// The unseen copy has every line, so a command whose end does not show is never taken for a short one.
		full.OnTextLayout = func(lines []core.TextLine) { long.Set(len(lines) > limit) }
		box := c.box(core.View{Style: core.Style{Padding: core.Symmetric(10, 12)}, Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				n := limit
				if whole.Get() {
					n = 0
				}
				t := Label(func() string { return shown }, style, colors.Text, n)
				t.Label = text
				return t
			}),
			core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(12), Right: core.Pt(12), Top: core.Pt(10), Opacity: core.Alpha(0)}, PointerEvents: core.PointerEventsNone, AccessibilityElementsHidden: func() bool { return true }, Children: []core.Node{full}},
		}})
		if c.Place == InThread {
			// The joiners of the shown text must not reach a shell, so the box copies the command itself.
			menu := core.NewSignal(cx, false)
			box = ui.ContextMenu{TestID: c.TestID + "-copy", Open: menu.Get, OnOpenChange: func(v bool, _ base.Reason) { menu.Set(v) }, Trigger: box, Children: []core.Node{
				ui.MenuItem{Icon: lucide.Copy, TextFunc: func() string { return locales.ActionCopy(cx) }, OnSelect: func() { cx.SetClipboard(text) }},
			}}
		}
		out = append(out, box)
	}
	if d := strings.TrimSpace(p.Description); d != "" && d != text && c.Place == InThread {
		out = append(out, Label(func() string { return d }, TypeBody, colors.Muted, 0))
	}
	if c.Note != nil {
		out = append(out, c.Note)
	}
	decide := func(outcome string, forward bool, d protocol.PermissionDecision) {
		c.answer(outcome, forward, func() bool { return c.App.DecidePermission(card, d, "") })
	}
	cut := core.NewMemo(cx, func() bool { return long.Get() && !whole.Get() }).Get
	row := buttonRow(
		c.button("deny", Secondary, locales.PermissionDeny, func() { decide(locales.PhoneDenied(cx), false, protocol.PermissionDeny) }),
		Equal(cx, core.Show{When: cut, Then: func(cx *core.Scope) core.Node {
			return Button{TestID: c.TestID + "-view", Text: func() string { return locales.PhoneViewFull(cx) }, OnPress: c.guarded(func() {
				if c.Place != InThread {
					c.OnOpen()
					return
				}
				// Allow comes up under the finger.
				c.guard()
				whole.Set(true)
			})}
		}, Else: func(cx *core.Scope) core.Node {
			return Button{TestID: c.TestID + "-allow", Kind: Primary, Text: func() string { return locales.PermissionAllowOnce(cx) }, Disabled: c.off, OnPress: c.guarded(func() { decide(locales.PhoneAllowedOnce(cx), true, protocol.PermissionAllowOnce) })}
		}}),
	)
	if c.Place != InThread {
		return append(out, c.answers(row))
	}
	return append(out, c.answers(core.View{Style: core.Style{Gap: 2, Margin: core.Edges{Bottom: -10}}, Children: []core.Node{
		row,
		core.Show{When: func() bool { return !cut() }, Then: func(cx *core.Scope) core.Node {
			allow := func(answer func() bool) func() {
				return func() { c.answer(locales.PhoneAlwaysAllowed(cx), true, answer) }
			}
			return core.Group(c.always(cx, allow))
		}},
	}}))
}

// always are the buttons that allow a request for the rest of the session. Each names what it covers from then on, and asks again before it does: the command, when the request says what that is, and the whole tool, whatever it runs. An agent that puts the command into the tool's name has no tool to allow beside its command.
func (c *requestCard) always(cx *core.Scope, allow func(func() bool) func()) []core.Node {
	p, card := c.Request.Card.Permission, c.Request.Card
	button := func(id string, text, title, scope func() string, answer func() bool) core.Node {
		sure := core.NewSignal(cx, false)
		return core.Group{
			Button{TestID: id, Kind: Plain, Text: text, Disabled: c.off, OnPress: c.guarded(func() { sure.Set(true) })},
			ui.AlertDialog{TestID: id + "-confirm", Open: sure.Get, OnOpenChange: func(v bool, _ base.Reason) { sure.Set(v) }, TitleFunc: title, DescriptionFunc: scope, Actions: []ui.AlertAction{
				{TestID: id + "-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
				{TestID: id + "-yes", Variant: ui.ButtonPrimary, TextFunc: func() string { return locales.PermissionAllowAlways(cx) }, OnPress: allow(answer)},
			}},
		}
	}
	tool := func() bool { return c.App.DecidePermission(card, protocol.PermissionAllowAlways, "") }
	ask := func() string { return locales.PhoneAlwaysAllowAsk(cx, p.ToolName) }
	scope := func() string { return locales.PhoneAlwaysAllowScope(cx, p.ToolName) }
	if len(p.AlwaysRules) == 0 {
		if p.ToolName == "" {
			return nil
		}
		return []core.Node{button(c.TestID+"-always", func() string { return locales.PhoneAlwaysAllow(cx, p.ToolName) }, ask, scope, tool)}
	}
	command := protocol.PermissionRulesText(p.AlwaysRules)
	only := func() bool { return c.App.AlwaysAllowCard(card) }
	var out []core.Node
	if p.AlwaysRules[0].Exact {
		out = append(out, button(c.TestID+"-always", func() string { return locales.PermissionAllowAlwaysExact(cx) }, func() string { return locales.PhoneAlwaysAllowExactAsk(cx) }, func() string { return locales.PhoneAlwaysAllowExactScope(cx) }, only))
	} else {
		out = append(out, button(c.TestID+"-always", func() string { return locales.PermissionAllowAlwaysCommand(cx, command) }, func() string { return locales.PhoneAlwaysAllowAsk(cx, command) }, func() string { return locales.PhoneAlwaysAllowCommandScope(cx, command) }, only))
	}
	if p.ToolName != "" && !strings.Contains(p.ToolName, " ") {
		out = append(out, button(c.TestID+"-always-tool", func() string { return locales.PermissionAllowAlwaysAny(cx, p.ToolName) }, ask, scope, tool))
	}
	return out
}

// plan asks to approve a plan. In the conversation what is written goes back with it, or along with the approval.
func (c *requestCard) plan() []core.Node {
	cx, card := c.cx, c.Request.Card
	q := card.DraftQuestion()
	approve := c.button("approve", Primary, locales.StudioControlApprovePlan, func() {
		c.answer(locales.PhoneApproved(cx), true, func() bool { return c.App.ApproveCard(card, false) })
	})
	var out []core.Node
	if t := strings.TrimSpace(q.Title); t != "" {
		out = append(out, Label(func() string { return t }, TypeTask, c.colors.Text, 3))
	}
	if c.Place != InThread {
		return append(out, c.answers(buttonRow(c.open(locales.ShellOpen), approve)))
	}
	if q.PlanText != "" {
		out = append(out, c.box(core.View{Style: core.Style{Padding: core.Symmetric(10, 12)}, Children: []core.Node{reading.Text(cx, c.App, ui.TextView{Markdown: q.PlanText, Selectable: true})}}))
	}
	notes := func() string { return c.App.QuestionAnswerOf(q).Notes }
	return append(out, c.answers(core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
		Field{TestID: c.TestID + "-reply-input", Value: notes, OnChange: func(v string) { c.App.SetQuestionNotes(q, v) }, Multiline: true, Disabled: c.off, Placeholder: func() string { return locales.StudioControlReplyPlaceholder(cx) }},
		buttonRow(
			Equal(cx, Button{TestID: c.TestID + "-revise", Text: func() string { return locales.HomeReply(cx) }, Disabled: func() bool { return c.off() || strings.TrimSpace(notes()) == "" }, OnPress: c.guarded(func() {
				c.answer(locales.PhoneAnswered(cx), false, func() bool { return c.App.DenyCard(card) })
			})}),
			approve,
		),
	}}))
}

// accept asks to accept a finished mission.
func (c *requestCard) accept() []core.Node {
	cx, it := c.cx, c.Request.Mission
	var out []core.Node
	if c.Place == InDeck && it.Title != "" && (c.Work == nil || core.Untracked(cx, c.Work) != it.Title) {
		out = append(out, Label(func() string { return it.Title }, TypeTask, c.colors.Text, 3))
	}
	return append(out, c.answers(buttonRow(c.open(locales.ShellOpen), c.button("accept", Primary, locales.PhoneAccept, func() {
		c.answer(locales.PhoneAccepted(cx), true, func() bool {
			studio := c.App.Shell.Studio.GetUntracked()
			if studio == nil {
				return false
			}
			studio.Accept(it)
			return true
		})
	}))))
}

// single is the question's options when one tap answers it: a single question with one choice.
func (c *requestCard) single() []protocol.SessionQuestionOption {
	if qs := c.Request.Card.Question.Questions; len(qs) == 1 && !qs[0].MultiSelect {
		return qs[0].Options
	}
	return nil
}

func (c *requestCard) pick(q protocol.SessionQuestionRequest, label string) {
	c.answer(label, false, func() bool {
		c.App.PickQuestionOption(q, 0, label)
		return c.App.ApproveCard(c.Request.Card, false)
	})
}

// question asks one or more questions. One choice of a single question answers at once; a form or an answer in the user's own words has a send button, which only the conversation has room for.
func (c *requestCard) question() []core.Node {
	cx, colors := c.cx, c.colors
	q := c.Request.Card.DraftQuestion()
	title := func(item protocol.SessionQuestionItem, lines int) core.Node {
		text := item.Question
		if text == "" {
			text = item.Header
		}
		return Label(func() string { return text }, TypeTask, colors.Text, lines)
	}
	options := c.single()
	if c.Place != InThread {
		var out []core.Node
		switch {
		case len(q.Questions) > 0:
			out = append(out, title(q.Questions[0], shortLines))
		case q.Title != "":
			out = append(out, Label(func() string { return q.Title }, TypeTask, colors.Text, shortLines))
		}
		// An option with a description, or one of many, is chosen where all of it can be read.
		if n := len(options); n == 0 || n > deckChoices || slices.ContainsFunc(options, func(o protocol.SessionQuestionOption) bool { return o.Description != "" }) {
			return append(out, c.answers(c.open(locales.PhoneAnswer)))
		}
		var kids []core.Node
		for i, o := range options {
			kids = append(kids, Button{TestID: fmt.Sprintf("%s-option-%d", c.TestID, i), Text: func() string { return o.Label }, Disabled: c.off, OnPress: c.guarded(func() { c.pick(q, o.Label) })})
		}
		if len(kids) == 2 && !slices.ContainsFunc(options, func(o protocol.SessionQuestionOption) bool { return utf8.RuneCountInString(o.Label) > shortChoice }) {
			return append(out, c.answers(buttonRow(Equal(cx, kids[0]), Equal(cx, kids[1]))))
		}
		return append(out, c.answers(core.View{Style: core.Style{Gap: 8}, Children: kids}))
	}

	var asked, form []core.Node
	var open []int
	for i, item := range q.Questions {
		if len(item.Options) == 0 {
			open = append(open, i)
		}
	}
	typed := func(i int) string { return c.App.QuestionAnswerOf(q).Picked[state.QuestionAnswerKey(q.Questions[i])] }
	notes := func() string { return c.App.QuestionAnswerOf(q).Notes }
	// What has no options needs words.
	missing := func() bool {
		return len(q.Questions) == 0 && strings.TrimSpace(notes()) == "" || slices.ContainsFunc(open, func(i int) bool { return strings.TrimSpace(typed(i)) == "" })
	}
	send := c.guarded(func() {
		if !core.Untracked(cx, missing) {
			c.answer(locales.PhoneAnswered(cx), false, func() bool { return c.App.ApproveCard(c.Request.Card, false) })
		}
	})
	field := func(id string, value func() string, write func(string), send func()) core.Node {
		return Field{TestID: c.TestID + id, Value: value, OnChange: write, OnSubmit: send, Multiline: true, Disabled: c.off, Placeholder: func() string { return locales.StudioControlReplyPlaceholder(cx) }}
	}
	for i, item := range q.Questions {
		if len(q.Questions) == 1 {
			// The question stays readable while its answer shows.
			asked = append(asked, title(item, 0))
		} else {
			form = append(form, title(item, 0))
		}
		if len(item.Options) == 0 {
			if len(q.Questions) > 1 {
				form = append(form, field(fmt.Sprintf("-reply-input-%d", i), func() string { return typed(i) }, func(v string) { c.App.SetQuestionAnswer(q, i, v) }, send))
			}
			continue
		}
		key := state.QuestionAnswerKey(item)
		var rows []core.Node
		for j, o := range item.Options {
			on := func() bool {
				return options == nil && containsCommaOption(c.App.QuestionAnswerOf(q).Picked[key], o.Label)
			}
			rows = append(rows, c.choice(fmt.Sprintf("%s-option-%d-%d", c.TestID, i, j), o, on, c.guarded(func() {
				if options != nil {
					c.pick(q, o.Label)
					return
				}
				c.App.PickQuestionOption(q, i, o.Label)
			})), Hairline(cx, 12))
		}
		form = append(form, c.box(rows...))
	}
	if len(q.Questions) == 0 && q.Title != "" {
		asked = append(asked, Label(func() string { return q.Title }, TypeTask, colors.Text, 0))
	}
	label := func() string { return locales.StudioControlReply(cx) }
	reply := func(value func() string, write func(string), off func() bool, send func()) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 8}, Children: []core.Node{
			field("-reply-input", value, write, send),
			SendButton(cx, c.TestID+"-reply-send", label, off, send),
		}}
	}
	wordless := len(q.Questions) > 0 && !slices.ContainsFunc(q.Questions, func(item protocol.SessionQuestionItem) bool { return !item.OptionsOnly })
	off := func() bool { return c.off() || missing() }
	switch {
	case options != nil && wordless:
	case options != nil:
		// None of the options may fit. The words stay apart from the pick, which starts at the first option.
		own := core.NewSignal(cx, "")
		words := func() string { return strings.TrimSpace(own.Get()) }
		form = append(form, reply(own.Get, own.Set, func() bool { return c.off() || words() == "" }, c.guarded(func() {
			if text := core.Untracked(cx, words); text != "" {
				c.pick(q, text)
			}
		})))
	case wordless || len(open) > 0 && len(q.Questions) > 1:
		// Each question has its options or its own field, and the answers go together.
		form = append(form, buttonRow(Equal(cx, Button{TestID: c.TestID + "-reply-send", Kind: Primary, Text: label, Disabled: off, OnPress: send})))
	case len(open) > 0:
		form = append(form, reply(func() string { return typed(0) }, func(v string) { c.App.SetQuestionAnswer(q, 0, v) }, off, send))
	default:
		form = append(form, reply(notes, func(v string) { c.App.SetQuestionNotes(q, v) }, off, send))
	}
	return append(asked, c.answers(core.View{Style: core.Style{Gap: 10}, Children: form}))
}

// choice is an option with its description.
func (c *requestCard) choice(id string, o protocol.SessionQuestionOption, on func() bool, press func()) core.Node {
	colors := c.colors
	text := []core.Node{Label(func() string { return o.Label }, TypeLabel, colors.Text, 0)}
	if o.Description != "" {
		text = append(text, Label(func() string { return o.Description }, TypeMeta, colors.Faint, 0))
	}
	return base.Button{TestID: id, LabelFunc: func() string { return o.Label }, Selected: on, Disabled: c.off, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(buttonHeight), Padding: core.Symmetric(8, 12)}, StyleFunc: Pressed(c.cx), Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 1}, Children: text},
			core.Show{When: on, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }},
		}}
}

// Requests are what the selected workspace asks, for its conversation (InThread) or the foot of one of its tools (InDock): the first one, with its outcome once it is answered, and then for a moment the next conversation that waits. note, which may be nil, is what stands under a permission. open shows req in full: the conversation at the request, or the page of a finished mission.
func Requests(cx *core.Scope, app *state.AppState, place RequestPlace, note func(*core.Scope, state.ControlRequest) core.Node, open func(req state.ControlRequest)) core.Node {
	first := core.NewMemoFunc(cx, func() []state.ControlRequest {
		if all := app.Control.Requests(); len(all) > 0 {
			return all[:1]
		}
		return nil
	}, func(a, b []state.ControlRequest) bool {
		return slices.EqualFunc(a, b, func(a, b state.ControlRequest) bool { return a.Key == b.Key })
	}).Get
	next := core.NewMemoFunc(cx, func() state.ControlRow {
		r, ok := app.Control.Current()
		if !ok {
			return state.ControlRow{}
		}
		n, _ := app.Control.Next(r.Key)
		return n
	}, func(a, b state.ControlRow) bool { return a.Key == b.Key }).Get
	return core.Group{
		core.Each(first, func(r state.ControlRequest) string { return r.Key }, func(cx *core.Scope, req func() state.ControlRequest, _ func() int) core.Node {
			r := core.Untracked(cx, req)
			card := RequestCard{App: app, Request: r, Place: place, OnOpen: func() { open(r) }}
			if note != nil {
				card.Note = note(cx, r)
			}
			return card
		}),
		core.Show{When: func() bool { return len(first()) == 0 && next().Key != "" }, Then: func(cx *core.Scope) core.Node {
			row := core.Untracked(cx, next)
			return Button{TestID: "request-next", Icon: lucide.ArrowRight, Text: func() string { return locales.PhoneNextPerson(cx, RowName(row)) }, OnPress: func() { app.Control.Open(row) }}
		}},
	}
}

// FailedCard says why work stopped and what brings it on.
type FailedCard struct {
	TestID string
	Reason func() string
	// Action goes on with the work. Other stands before it and may be nil.
	Action Button
	Other  *Button
}

func (f FailedCard) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	action := f.Action
	action.Kind = Primary
	kids := []core.Node{Equal(cx, action)}
	if f.Other != nil {
		kids = append([]core.Node{Equal(cx, *f.Other)}, kids...)
	}
	return core.View{TestID: f.TestID, Style: core.Style{Padding: core.All(14), Gap: 12}.Merge(Rounded(RadiusDeck)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
			theme.Icon(lucide.CircleX, 19, colors.Danger), Label(func() string { return locales.PhoneAsksFailed(cx) }, TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}), colors.Text, 1),
		}},
		// The reason wraps in full: what to do about it is often in its last words.
		Label(f.Reason, TypeBody, colors.Danger, 0),
		buttonRow(kids...),
	}}
}
