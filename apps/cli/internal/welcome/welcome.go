//go:build !js

// Package welcome draws what kaji shows without a command: who it is, how the daemon, its hosts and its providers are, and the commands to go on with.
package welcome

import (
	"fmt"
	"image/color"
	"io"
	"net"
	"os"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const tagline = "Coding agents on all your computers"

// commands are the few that matter at the start, and the one that lists the rest. The first names a provider, because kaji run without one uses the demo agent.
func commands(p *Providers) [][2]string {
	provider := "claude"
	// A longer name would push the explanations out of the window.
	if p != nil && p.Use != "" && len(p.Use) <= 20 {
		provider = p.Use
	}
	return [][2]string{
		{"kaji run --provider " + provider + ` "fix the bug"`, "Give an agent a task"},
		{"kaji ls", "See your sessions"},
		{"kaji attach <session>", "Follow it live"},
		{"kaji control status", "See what needs you"},
		{"kaji --help", "Show all commands"},
	}
}

// The colors are those of the app icon, and all can be read on a dark and on a light background, because the welcome does not know which it is on.
var (
	azure = color.NRGBA{0x2c, 0x88, 0xf7, 0xff}
	muted = color.NRGBA{0x7d, 0x8b, 0xa3, 0xff}
	green = color.NRGBA{0x1f, 0xa9, 0x71, 0xff}
	amber = color.NRGBA{0xd0, 0x86, 0x1a, 0xff}
)

const (
	margin = "  "
	// labelWidth is the column of the labels, with the space after it.
	labelWidth = 11
	meterWidth = 6
	// The logo needs this much room; a smaller window has only the name.
	logoWidth, logoHeight = 40, 20
	// markWidth is from where the mark has room beside the wordmark.
	markWidth = 64
	// tableWidth is from where every host has a line of its own.
	tableWidth = 80
)

// Show prints the welcome. It takes at most about as long as budget, whatever state the daemon is in.
func Show() {
	st := collect(budget, Status{Version: server.Version, Daemon: daemonSilent}, ask)
	cmdutil.PrintOutput(st, func() { render(os.Stdout, st, detect(os.Stdout, os.Getenv)) })
}

// span is text in one style. The zero style is that of the terminal.
type span struct {
	text  string
	color color.Color
	bold  bool
}

func plain(s string) span                  { return span{text: s} }
func note(s string) span                   { return span{text: s, color: muted} }
func command(s string) span                { return span{text: s, color: azure, bold: true} }
func colored(c color.Color, s string) span { return span{text: s, color: c} }

// labeled is a line of the status. The label is empty for a line that goes on with the one above.
func labeled(label string, value ...span) []span {
	return append([]span{note(fmt.Sprintf("%-*s", labelWidth, label))}, value...)
}

func render(w io.Writer, st Status, t terminal) {
	paint := func(spans []span) string {
		var line strings.Builder
		for _, s := range spans {
			style := ansi.Style{}
			if s.bold {
				style = style.Bold()
			}
			if s.color != nil {
				style = style.ForegroundColor(t.colors.convert(s.color))
			}
			if len(style) == 0 {
				line.WriteString(s.text)
			} else {
				line.WriteString(t.colors.apply(style, s.text))
			}
		}
		return line.String()
	}
	var lines []string
	if t.rich {
		lines = append(lines, "")
	}
	for _, line := range header(st, t, paint) {
		lines = append(lines, margin+line)
	}
	lines = append(lines, "")
	choices := commandLines(commands(st.Providers), t)
	// The lines around the status, with the space between the parts and the prompt that follows.
	for _, line := range status(st, t, t.height-len(lines)-len(choices)-3) {
		lines = append(lines, margin+paint(line))
	}
	lines = append(lines, "")
	for _, line := range choices {
		lines = append(lines, margin+paint(line))
	}
	if t.rich {
		lines = append(lines, "")
	}
	for _, line := range lines {
		if t.rich {
			// A line that wraps would tear the logo apart.
			line = ansi.Truncate(line, t.width, "…")
		}
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
}

// header has the logo, where there is room for it, and the version.
func header(st Status, t terminal, paint func([]span) string) []string {
	if !t.rich || t.width < logoWidth || t.height < logoHeight {
		return []string{paint([]span{{text: "Kaji", bold: true}, note(" " + st.Version)}), paint([]span{note(tagline)})}
	}
	side := append(wordmarkLines(t.colors), "", paint([]span{plain(tagline)}), paint([]span{note("Version " + st.Version)}))
	// With fewer colors the parts of the mark would run into one blot.
	if t.colors < color256 || t.width < markWidth {
		return side
	}
	mark := markLines(t.colors)
	// The mark is a line higher, and its first one is nearly empty.
	for i := 1; i < len(mark) && i <= len(side); i++ {
		mark[i] += "    " + side[i-1]
	}
	return mark
}

func commandLines(commands [][2]string, t terminal) [][]span {
	width, words := 0, 0
	for _, c := range commands {
		width, words = max(width, len(c[0])), max(words, len(c[1]))
	}
	var lines [][]span
	for _, c := range commands {
		// A narrow window has no room for the explanations beside the commands.
		if t.rich && t.width < len(margin)+width+3+words {
			lines = append(lines, []span{command(c[0])}, []span{note(margin + c[1])})
			continue
		}
		lines = append(lines, []span{command(c[0]), plain(strings.Repeat(" ", width-len(c[0])+3) + c[1])})
	}
	return lines
}

// status puts the state into words, in about room lines if the terminal is that low.
func status(st Status, t terminal, room int) [][]span {
	sign := func(c color.Color, s string) span {
		if !t.rich {
			return span{}
		}
		return colored(c, s+" ")
	}
	at := ""
	if st.Address != "" {
		at = " " + where(st)
	}
	var lines [][]span
	switch st.Daemon {
	case daemonStopped:
		return append(lines,
			labeled("Daemon", sign(amber, "○"), plain("not running")),
			labeled("Start it", command("kaji daemon start")),
			labeled("At login", command("kaji daemon service install")),
		)
	case daemonSilent:
		return append(lines,
			labeled("Daemon", sign(amber, "●"), plain("does not answer"+at)),
			labeled("Check it", command("kaji status")),
		)
	case daemonUnreachable:
		return append(lines,
			labeled("Daemon", sign(amber, "●"), plain("cannot be reached"+at)),
			labeled("", plain(clean(st.Problem))),
			labeled("Check it", command("kaji status")),
		)
	}
	running := labeled("Daemon", sign(green, "●"), plain("running"+at))
	if st.DaemonVersion != "" && st.DaemonVersion != st.Version {
		running = append(running, colored(amber, ", with version "+clean(st.DaemonVersion)))
	}
	lines = append(lines, running)
	providers := providerLines(st.Providers, t)
	lines = append(lines, hostLines(st, t, room-len(lines)-len(providers))...)
	return append(lines, providers...)
}

// where says how the daemon is reached. A daemon that listens on every address has none to name.
func where(st Status) string {
	address := clean(st.Address)
	if host, port, err := net.SplitHostPort(address); err == nil && !st.Remote {
		if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
			return "on port " + port
		}
	}
	return "at " + address
}

func hostLines(st Status, t terminal, room int) [][]span {
	h := st.Hosts
	if h == nil {
		return [][]span{labeled("Hosts", plain("no answer yet"), note("  kaji cluster load asks again"))}
	}
	online := fmt.Sprintf("%d online", h.Online)
	if h.Online != h.Total {
		online = fmt.Sprintf("%d of %d online", h.Online, h.Total)
	}
	sessions := fmt.Sprintf(", %d sessions running", h.Running)
	if h.Running == 1 {
		sessions = ", 1 session running"
	}
	lines := [][]span{labeled("Hosts", plain(online+sessions))}
	if h.Next == "" {
		lines[0] = append(lines[0], colored(amber, ", none has room"))
	}
	list := h.List
	if t.rich && (t.width < tableWidth || len(list) > room-1) {
		return append(lines, hostFlow(list, t, max(1, room-1))...)
	}
	names := 0
	for _, host := range list {
		names = max(names, ansi.StringWidth(hostName(host)))
	}
	for _, host := range list {
		name := hostName(host)
		line := labeled("", plain(name+strings.Repeat(" ", names-ansi.StringWidth(name)+2)))
		if host.Online {
			line = append(line, cpu(host, t)...)
			line = append(line, plain(fmt.Sprintf("%3d running", host.Running)))
		}
		if words, c := hostNote(host, st.Remote); words != "" {
			gap := "  "
			if !host.Online {
				gap = ""
			}
			line = append(line, colored(c, gap+words))
		}
		lines = append(lines, line)
	}
	return lines
}

// hostFlow names the hosts one after the other in at most room lines, for a window that is too low or too narrow for a table.
func hostFlow(list []Host, t terminal, room int) [][]span {
	width := t.width - len(margin) - labelWidth
	var lines [][]span
	var line []span
	used := 0
	for i, h := range list {
		words, c := hostNote(Host{Reason: h.Reason, Next: h.Next}, false)
		if words == "" {
			words = "no reading"
			if h.CPU != nil {
				words = fmt.Sprintf("CPU %.0f%%", *h.CPU)
			}
		}
		name, comma, reserve := hostName(h)+" ", "", 0
		if i < len(list)-1 {
			comma = ", "
			if len(lines) == room-1 {
				// For the number of those that are left out.
				reserve = 4
			}
		}
		size := ansi.StringWidth(name + words + strings.TrimSpace(comma))
		if used > 0 && used+size+reserve > width {
			if len(lines) == room-1 {
				line = append(line, note(fmt.Sprintf("+%d", len(list)-i)))
				break
			}
			lines, line, used = append(lines, labeled("", line...)), nil, 0
		}
		line = append(line, plain(name), colored(c, words), note(comma))
		used += size + 1
	}
	if len(line) > 0 {
		lines = append(lines, labeled("", line...))
	}
	return lines
}

func hostName(h Host) string { return ansi.Truncate(clean(h.Name), 18, "...") }

// cpu is always equally wide, so that what follows it stays in its column.
func cpu(h Host, t terminal) []span {
	spans := []span{note("CPU ")}
	percent, c := "   -", color.Color(green)
	filled := 0
	if h.CPU != nil {
		percent = fmt.Sprintf("%3.0f%%", *h.CPU)
		filled = min(meterWidth, max(0, int(*h.CPU*meterWidth/100+0.5)))
		if *h.CPU >= 80 {
			c = amber
		}
	}
	if t.rich {
		spans = append(spans, colored(c, strings.Repeat("━", filled)), note(strings.Repeat("─", meterWidth-filled)+" "))
	}
	return append(spans, plain(percent))
}

// hostNote says what is special about a host.
func hostNote(h Host, remote bool) (string, color.Color) {
	var words []string
	c := color.Color(muted)
	switch h.Reason {
	case "":
	case protocol.PlacementOffline:
		words = append(words, "offline")
	case protocol.PlacementNoAnswer:
		words = append(words, "no answer")
	case protocol.PlacementOutdated:
		words = append(words, "needs an update")
	case protocol.PlacementSessions:
		words = append(words, "sessions full")
	case protocol.PlacementCPU:
		words = append(words, "CPU full")
	case protocol.PlacementMemory:
		words = append(words, "memory full")
	case protocol.PlacementDisk:
		words = append(words, "disk full")
	case protocol.PlacementDraining:
		words = append(words, "restarting")
	default:
		words = append(words, "takes no work")
	}
	if h.Reason != "" {
		c = amber
	}
	if h.Next {
		words, c = append(words, "next in line"), green
	}
	if h.Own && !remote {
		words = append(words, "this computer")
	}
	return strings.Join(words, ", "), c
}

func providerLines(p *Providers, t terminal) [][]span {
	if p == nil {
		return [][]span{labeled("Providers", plain("no answer yet"), note("  kaji provider ls asks again"))}
	}
	var lines [][]span
	if len(p.Ready) == 0 {
		lines = append(lines, labeled("Providers", colored(amber, "none ready"), note(" to work, see "), command("kaji provider ls")))
	} else {
		count := fmt.Sprintf("%d ready", len(p.Ready))
		lines = append(lines, labeled("Providers", plain(count), note("  "+fit(p.Ready, t, len(count)+2))))
	}
	if len(p.Failing) > 0 {
		count := fmt.Sprintf("%d failing", len(p.Failing))
		const help = "kaji provider ls"
		lines = append(lines, labeled("", colored(amber, count), note("  "+fit(p.Failing, t, len(count)+len(help)+4)+"  "), command(help)))
	}
	return lines
}

// fit joins as many names as have room beside the taken columns and counts the rest.
func fit(names []string, t terminal, taken int) string {
	room := t.width - len(margin) - labelWidth - taken
	line := ""
	for i, name := range names {
		next := clean(name)
		if i > 0 {
			next = line + ", " + next
		}
		rest := ""
		if n := len(names) - i - 1; n > 0 {
			rest = fmt.Sprintf(" +%d", n)
		}
		if t.rich && i > 0 && ansi.StringWidth(next+rest) > room {
			return fmt.Sprintf("%s +%d", line, len(names)-i)
		}
		line = next
	}
	return line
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
