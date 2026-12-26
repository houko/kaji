package workspace

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// ConsoleLine is one line of the browser's console: a message or error of the page, which entry then has, or an expression the user ran and its result.
type ConsoleLine struct {
	key   string
	Text  string
	level string
	At    float64 // milliseconds since the epoch, as the page counts them
	entry *state.BrowserConsoleEntry
}

// browserConsole is the console of the shown tab. The page says when it changed, and its messages are read only while the console is open.
type browserConsole struct {
	app      *state.AppState
	activeID func() string
	Open     *core.Signal[bool]
	own      *core.Signal[[]ConsoleLine]
	page     *core.Signal[[]ConsoleLine]
	// lines are both in the order they came.
	Lines func() []ConsoleLine
	seq   int
}

// ownConsoleLines is how many lines of the user's own expressions stay.
const ownConsoleLines = 60

func newBrowserConsole(cx *core.Scope, app *state.AppState, activeID func() string) *browserConsole {
	c := &browserConsole{app: app, activeID: activeID, Open: core.NewSignal(cx, false), own: core.NewSignalFunc(cx, []ConsoleLine(nil), nil), page: core.NewSignalFunc(cx, []ConsoleLine(nil), nil)}
	c.Lines = core.NewMemoFunc(cx, func() []ConsoleLine { return MergeConsole(c.own.Get(), c.page.Get()) }, nil).Get
	shown := ""
	cx.Effect(func() {
		id := activeID()
		app.Browser.Console.Get()
		if !c.Open.Get() {
			return
		}
		if id != shown {
			shown = id
			c.page.Set(nil)
		}
		cx.Untrack(func() { c.read(cx, id) })
	})
	return c
}

func (c *browserConsole) read(cx *core.Scope, id string) {
	c.app.Browser.ReadConsole(id, func(entries []state.BrowserConsoleEntry, err error) {
		// Without an answer, as from a page that is still loading, the lines stay until its next message.
		if err != nil || cx.Disposed() || core.Untracked(cx, c.activeID) != id {
			return
		}
		lines := make([]ConsoleLine, len(entries))
		var keyBuf [64]byte
		for i := range entries {
			e := &entries[i]
			b := append(keyBuf[:0], "page-"...)
			b = strconv.AppendInt(b, int64(e.ID), 10)
			b = append(b, '-')
			b = strconv.AppendFloat(b, e.Timestamp, 'f', -1, 64)
			lines[i] = ConsoleLine{key: string(b), Text: state.ConsoleText(*e), level: e.Level, At: e.Timestamp, entry: e}
		}
		c.page.Set(lines)
	})
}

// add appends a line of the user's own.
func (c *browserConsole) add(level, text string) {
	c.seq++
	line := ConsoleLine{key: "own-" + strconv.Itoa(c.seq), Text: text, level: level, At: float64(time.Now().UnixMilli())}
	c.own.Update(func(prev []ConsoleLine) []ConsoleLine {
		start := 0
		if len(prev) >= ownConsoleLines {
			start = len(prev) - ownConsoleLines + 1
		}
		keep := prev[start:]
		next := make([]ConsoleLine, len(keep)+1)
		copy(next, keep)
		next[len(keep)] = line
		return next
	})
}

func (c *browserConsole) Clear() {
	through := 0
	for _, l := range c.page.GetUntracked() {
		through = max(through, l.entry.ID)
	}
	c.own.Set(nil)
	c.page.Set(nil)
	c.app.Browser.ClearConsole(c.activeID(), through)
}

// errors are the page's errors on screen.
func (c *browserConsole) Errors() []state.BrowserConsoleEntry {
	var out []state.BrowserConsoleEntry
	for _, l := range c.page.Get() {
		if l.level == "error" {
			out = append(out, *l.entry)
		}
	}
	return out
}

// ErrorCount is how many errors the shown page has had, known while the console is closed too.
func (c *browserConsole) ErrorCount() int { return c.app.Browser.Console.Get()[c.activeID()].Errors() }

func (c *browserConsole) Quote(entries []state.BrowserConsoleEntry) {
	c.app.Browser.QuoteConsole(c.activeID(), entries)
}

// title names the console and says how many errors the page has.
func (c *browserConsole) Title(cx *core.Scope) string {
	if n := c.ErrorCount(); n > 0 {
		return locales.BrowserConsoleErrors(cx, n)
	}
	return locales.BrowserDevtoolsTitle(cx)
}

func consoleLinesSorted(s []ConsoleLine) bool {
	for i := 1; i < len(s); i++ {
		if cmp.Compare(s[i-1].At, s[i].At) > 0 {
			return false
		}
	}
	return true
}

// MergeConsole puts the user's own lines among those of the page by their time.
func MergeConsole(own, page []ConsoleLine) []ConsoleLine {
	if len(own) == 0 {
		if len(page) <= 1 || consoleLinesSorted(page) {
			return page
		}
		out := slices.Clone(page)
		slices.SortStableFunc(out, func(a, b ConsoleLine) int { return cmp.Compare(a.At, b.At) })
		return out
	}
	if len(page) == 0 {
		if len(own) <= 1 || consoleLinesSorted(own) {
			return own
		}
		out := slices.Clone(own)
		slices.SortStableFunc(out, func(a, b ConsoleLine) int { return cmp.Compare(a.At, b.At) })
		return out
	}
	out := make([]ConsoleLine, 0, len(own)+len(page))
	if consoleLinesSorted(own) && consoleLinesSorted(page) {
		i, j := 0, 0
		for i < len(own) && j < len(page) {
			if cmp.Compare(own[i].At, page[j].At) <= 0 {
				out = append(out, own[i])
				i++
			} else {
				out = append(out, page[j])
				j++
			}
		}
		out = append(out, own[i:]...)
		out = append(out, page[j:]...)
		return out
	}
	out = append(out, own...)
	out = append(out, page...)
	slices.SortStableFunc(out, func(a, b ConsoleLine) int { return cmp.Compare(a.At, b.At) })
	return out
}

// ConsoleWords is lines as one text.
func ConsoleWords(lines []ConsoleLine) string {
	if len(lines) == 0 {
		return ""
	}
	if len(lines) == 1 {
		return lines[0].Text
	}
	total := len(lines) - 1
	for i := range lines {
		total += len(lines[i].Text)
	}
	var b strings.Builder
	b.Grow(total)
	for i := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(lines[i].Text)
	}
	return b.String()
}

// List shows the lines, the last one in view as they come, with a button on each one of the page that quotes it to the session.
func (c *browserConsole) List(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	scroll := &core.Ref{}
	cx.Effect(func() {
		c.Lines()
		cx.Post(func() { scroll.ScrollToEnd(false) })
	})
	tint := func(level string) core.Color {
		switch level {
		case "error":
			return colors.Danger()
		case "warn":
			return theme.TextWarning(cx.Dark())
		case "debug":
			return colors.Muted()
		}
		return colors.Text()
	}
	return core.Scroll{
		Ref:   scroll,
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Symmetric(6, 10)},
		Children: []core.Node{core.View{Style: core.Style{Gap: 3}, Children: []core.Node{
			core.Show{When: func() bool { return len(c.Lines()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return theme.Text(locales.BrowserDevtoolsHint(cx), 11.5, ui.Regular, colors.Muted)
			}},
			core.EachFunc(c.Lines, func(l ConsoleLine) string { return l.key }, func(a, b ConsoleLine) bool { return a.key == b.key }, func(cx *core.Scope, item func() ConsoleLine, _ func() int) core.Node {
				line := core.Untracked(cx, item)
				text := core.Text{Content: line.Text, Selectable: core.SelectableOn, Style: core.Style{FontSize: 11.5, FontFamily: core.FontMonospace, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Color: tint(line.level)} }}
				if line.entry == nil {
					return text
				}
				return core.View{TestID: "browser-console-" + line.level, Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, JustifyContent: core.JustifySpaceBetween, Gap: 8}, Children: []core.Node{
					text,
					motion.IconButton{TestID: "browser-console-quote", Icon: lucide.TextQuote, Size: 18, LabelFunc: func() string { return locales.BrowserConsoleQuote(cx) }, OnPress: func() { c.Quote([]state.BrowserConsoleEntry{*line.entry}) }},
				}}
			}),
		}}},
	}
}
