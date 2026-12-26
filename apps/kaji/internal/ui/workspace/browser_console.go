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

// consoleLine is one line of the browser's console: a message or error of the page, which entry then has, or an expression the user ran and its result.
type consoleLine struct {
	key   string
	text  string
	level string
	at    float64 // milliseconds since the epoch, as the page counts them
	entry *state.BrowserConsoleEntry
}

// browserConsole is the console of the shown tab. The page says when it changed, and its messages are read only while the console is open.
type browserConsole struct {
	app      *state.AppState
	activeID func() string
	open     *core.Signal[bool]
	own      *core.Signal[[]consoleLine]
	page     *core.Signal[[]consoleLine]
	// lines are both in the order they came.
	lines func() []consoleLine
	seq   int
}

// ownConsoleLines is how many lines of the user's own expressions stay.
const ownConsoleLines = 60

func newBrowserConsole(cx *core.Scope, app *state.AppState, activeID func() string) *browserConsole {
	c := &browserConsole{app: app, activeID: activeID, open: core.NewSignal(cx, false), own: core.NewSignalFunc(cx, []consoleLine(nil), nil), page: core.NewSignalFunc(cx, []consoleLine(nil), nil)}
	c.lines = core.NewMemoFunc(cx, func() []consoleLine { return mergeConsole(c.own.Get(), c.page.Get()) }, nil).Get
	shown := ""
	cx.Effect(func() {
		id := activeID()
		app.Browser.Console.Get()
		if !c.open.Get() {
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
		lines := make([]consoleLine, len(entries))
		for i, e := range entries {
			lines[i] = consoleLine{key: "page-" + strconv.Itoa(e.ID) + "-" + strconv.FormatFloat(e.Timestamp, 'f', -1, 64), text: state.ConsoleText(e), level: e.Level, at: e.Timestamp, entry: &e}
		}
		c.page.Set(lines)
	})
}

// add appends a line of the user's own.
func (c *browserConsole) add(level, text string) {
	c.seq++
	line := consoleLine{key: "own-" + strconv.Itoa(c.seq), text: text, level: level, at: float64(time.Now().UnixMilli())}
	c.own.Update(func(prev []consoleLine) []consoleLine {
		next := append(slices.Clone(prev), line)
		return next[max(0, len(next)-ownConsoleLines):]
	})
}

func (c *browserConsole) clear() {
	through := 0
	for _, l := range c.page.GetUntracked() {
		through = max(through, l.entry.ID)
	}
	c.own.Set(nil)
	c.page.Set(nil)
	c.app.Browser.ClearConsole(c.activeID(), through)
}

// errors are the page's errors on screen.
func (c *browserConsole) errors() []state.BrowserConsoleEntry {
	var out []state.BrowserConsoleEntry
	for _, l := range c.page.Get() {
		if l.level == "error" {
			out = append(out, *l.entry)
		}
	}
	return out
}

// errorCount is how many errors the shown page has had, known while the console is closed too.
func (c *browserConsole) errorCount() int { return c.app.Browser.Console.Get()[c.activeID()].Errors() }

func (c *browserConsole) quote(entries []state.BrowserConsoleEntry) {
	c.app.Browser.QuoteConsole(c.activeID(), entries)
}

// title names the console and says how many errors the page has.
func (c *browserConsole) title(cx *core.Scope) string {
	if n := c.errorCount(); n > 0 {
		return locales.BrowserConsoleErrors(cx, n)
	}
	return locales.BrowserDevtoolsTitle(cx)
}

// mergeConsole puts the user's own lines among those of the page by their time.
func mergeConsole(own, page []consoleLine) []consoleLine {
	out := append(slices.Clone(own), page...)
	slices.SortStableFunc(out, func(a, b consoleLine) int { return cmp.Compare(a.at, b.at) })
	return out
}

// consoleWords is lines as one text.
func consoleWords(lines []consoleLine) string {
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.text
	}
	return strings.Join(texts, "\n")
}

// list shows the lines, the last one in view as they come, with a button on each one of the page that quotes it to the session.
func (c *browserConsole) list(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	scroll := &core.Ref{}
	cx.Effect(func() {
		c.lines()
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
			core.Show{When: func() bool { return len(c.lines()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return theme.Text(locales.BrowserDevtoolsHint(cx), 11.5, ui.Regular, colors.Muted)
			}},
			core.EachFunc(c.lines, func(l consoleLine) string { return l.key }, func(a, b consoleLine) bool { return a.key == b.key }, func(cx *core.Scope, item func() consoleLine, _ func() int) core.Node {
				line := core.Untracked(cx, item)
				text := core.Text{Content: line.text, Selectable: core.SelectableOn, Style: core.Style{FontSize: 11.5, FontFamily: core.FontMonospace, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Color: tint(line.level)} }}
				if line.entry == nil {
					return text
				}
				return core.View{TestID: "browser-console-" + line.level, Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, JustifyContent: core.JustifySpaceBetween, Gap: 8}, Children: []core.Node{
					text,
					motion.IconButton{TestID: "browser-console-quote", Icon: lucide.TextQuote, Size: 18, LabelFunc: func() string { return locales.BrowserConsoleQuote(cx) }, OnPress: func() { c.quote([]state.BrowserConsoleEntry{*line.entry}) }},
				}}
			}),
		}}},
	}
}
