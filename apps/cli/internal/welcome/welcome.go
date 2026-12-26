//go:build !js

// Package welcome draws what kaji shows without a command: who it is, how the daemon and its hosts are, and the commands to go on with.
package welcome

import (
	"fmt"
	"image/color"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

const tagline = "Coding agents on all your computers"

// commands are the few that matter at the start.
var commands = [][2]string{
	{`kaji run "fix the failing test"`, "Give an agent a task"},
	{"kaji ls", "See your sessions"},
	{"kaji status", "Check the daemon"},
	{"kaji control status", "Follow the sessions of all hosts"},
}

// The colors are those of the app icon, and all can be read on a dark and on a light background, because the welcome does not know which it is on.
var (
	azure = color.NRGBA{0x2c, 0x88, 0xf7, 0xff}
	muted = color.NRGBA{0x7d, 0x8b, 0xa3, 0xff}
	green = color.NRGBA{0x1f, 0xa9, 0x71, 0xff}
	amber = color.NRGBA{0xd0, 0x86, 0x1a, 0xff}
)

// Show prints the welcome. It takes at most about as long as budget, whatever state the daemon is in.
func Show() {
	st := collect(budget, Status{Version: server.Version, Daemon: daemonSilent}, ask)
	cmdutil.PrintOutput(st, func() { render(os.Stdout, st, detect(os.Stdout, os.Getenv)) })
}

// row is a line of the status: a label with a value, or only a value.
type row struct {
	label, value, note string
	// command is a value to type.
	command bool
}

func render(w io.Writer, st Status, t terminal) {
	if !t.rich {
		renderPlain(w, st)
		return
	}
	p := t.colors
	paint := func(c color.Color, s string) string {
		return p.apply(ansi.Style{}.ForegroundColor(p.convert(c)), s)
	}
	bold := func(s string) string { return p.apply(ansi.Style{}.Bold(), s) }
	command := func(s string) string { return p.apply(ansi.Style{}.Bold().ForegroundColor(p.convert(azure)), s) }

	headline, rows := describe(st)
	dot, dotColor := "●", color.Color(green)
	switch st.Daemon {
	case daemonStopped:
		dot, dotColor = "○", amber
	case daemonSilent, daemonUnreachable:
		dotColor = amber
	}
	side := []string{
		bold("Kaji") + "  " + paint(muted, st.Version),
		paint(muted, tagline),
		"",
		paint(dotColor, dot) + " " + headline,
	}
	for _, r := range rows {
		value := r.value
		if r.command {
			value = command(value)
		}
		line := "  "
		if r.label != "" {
			line += paint(muted, fmt.Sprintf("%-11s", r.label))
		}
		line += value
		if r.note != "" {
			line += paint(muted, "  "+r.note)
		}
		side = append(side, line)
	}

	// With fewer colors the parts of the mark would run into one blot.
	var mark []string
	if p >= color256 && t.width >= 64 {
		mark = markLines(p)
	}
	const margin = "  "
	lines := []string{""}
	for i := range max(len(mark), len(side)) {
		line := margin
		if len(mark) > 0 {
			if i < len(mark) {
				line += mark[i]
			} else {
				line += strings.Repeat(" ", ansi.StringWidth(mark[0]))
			}
			line += "    "
		}
		if i < len(side) {
			line += side[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, "")
	width := commandWidth()
	for _, c := range commands {
		if t.width < width+36 {
			lines = append(lines, margin+command(c[0]), margin+margin+paint(muted, c[1]))
			continue
		}
		lines = append(lines, margin+command(c[0])+strings.Repeat(" ", width-len(c[0])+3)+c[1])
	}
	lines = append(lines, "", margin+paint(muted, "All commands: kaji --help"), "")
	for _, line := range lines {
		// A line that wraps would tear the mark apart.
		fmt.Fprintln(w, strings.TrimRight(ansi.Truncate(line, t.width, "…"), " "))
	}
}

func renderPlain(w io.Writer, st Status) {
	fmt.Fprintf(w, "Kaji %s\n%s\n\n", st.Version, tagline)
	headline, rows := describe(st)
	fmt.Fprintln(w, headline)
	for _, r := range rows {
		line := "  "
		if r.label != "" {
			line += fmt.Sprintf("%-11s", r.label)
		}
		line += r.value
		if r.note != "" {
			line += "  " + r.note
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintln(w)
	for _, c := range commands {
		fmt.Fprintf(w, "  %-*s   %s\n", commandWidth(), c[0], c[1])
	}
	fmt.Fprintln(w, "\nAll commands: kaji --help")
}

func commandWidth() int {
	width := 0
	for _, c := range commands {
		width = max(width, len(c[0]))
	}
	return width
}

// describe puts the status into words.
func describe(st Status) (headline string, rows []row) {
	at := ""
	if st.Address != "" {
		at = " at " + clean(st.Address)
	}
	switch st.Daemon {
	case daemonStopped:
		return "The daemon is not running", []row{
			{label: "Start it", value: "kaji daemon start", command: true},
			{label: "At login", value: "kaji daemon service install", command: true},
		}
	case daemonSilent:
		return "The daemon" + at + " does not answer", []row{
			{label: "Check it", value: "kaji status", command: true},
		}
	case daemonUnreachable:
		return "The daemon cannot be reached", []row{
			{value: clean(st.Problem)},
			{label: "Check it", value: "kaji status", command: true},
		}
	}
	headline = "Daemon running" + at
	if st.DaemonVersion != "" && st.DaemonVersion != st.Version {
		rows = append(rows, row{label: "Version", value: clean(st.DaemonVersion), note: "not that of this command"})
	}
	if st.Hosts == nil {
		return headline, append(rows, row{label: "Hosts", value: "no answer yet", note: "kaji cluster load asks again"})
	}
	h := st.Hosts
	online := fmt.Sprintf("%d online", h.Online)
	if h.Online != h.Total {
		online = fmt.Sprintf("%d of %d online", h.Online, h.Total)
	}
	next := row{label: "Next host", value: "none has room", note: "kaji cluster load says why"}
	if h.Next != "" {
		next.value, next.note = ansi.Truncate(clean(h.Next), 28, "..."), ""
		var notes []string
		if h.NextOwn && !st.Remote {
			notes = append(notes, "this computer")
		}
		if h.NextCPU != nil {
			notes = append(notes, fmt.Sprintf("CPU %.0f%%", *h.NextCPU))
		}
		next.note = strings.Join(notes, ", ")
	}
	return headline, append(rows,
		row{label: "Hosts", value: online},
		row{label: "Sessions", value: fmt.Sprintf("%d running", h.Running)},
		next,
	)
}

// clean takes control sequences out of text that comes from elsewhere, such as the name of a host.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}
