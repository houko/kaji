package browsertools

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Summarize renders a broker response as the text sessions read, following Paseo's browser tool summaries.
func Summarize(resp protocol.BrowserAutomationResponse) string {
	if !resp.OK {
		if resp.Error == nil {
			return withDialogs("Browser command failed.", resp.Dialogs)
		}
		return withDialogs(summarizeError(*resp.Error), resp.Dialogs)
	}
	if resp.Result != nil && resp.Result.Command == protocol.BrowserCmdSnapshot && len(resp.Dialogs) > 0 {
		var b strings.Builder
		writeSnapshotSummary(&b, resp.Result, 32+len(resp.Dialogs)*32)
		writeDialogs(&b, resp.Dialogs)
		return b.String()
	}
	return withDialogs(summarizeSuccess(resp.Result), resp.Dialogs)
}

// SummarizeHosts renders browser_list_hosts output.
func SummarizeHosts(hosts []protocol.BrowserHostTarget) string {
	if len(hosts) == 0 {
		return "No browser hosts are connected."
	}
	var b strings.Builder
	b.Grow(24 + len(hosts)*48)
	b.WriteString("Connected browser hosts")
	for _, h := range hosts {
		b.WriteByte('\n')
		writeHost(&b, h)
	}
	return b.String()
}

// StructuredResult is the structured tool content: the response without screenshot bytes, which travel as image content instead.
func StructuredResult(resp protocol.BrowserAutomationResponse) protocol.BrowserAutomationResponse {
	if resp.Result != nil && resp.Result.Command == protocol.BrowserCmdScreenshot {
		r := *resp.Result
		r.DataBase64 = ""
		resp.Result = &r
	}
	return resp
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func writeInt(b *strings.Builder, v int) {
	var buf [20]byte
	b.Write(strconv.AppendInt(buf[:0], int64(v), 10))
}

func summarizeSuccess(r *protocol.BrowserAutomationResult) string {
	if r == nil {
		return "Browser command complete."
	}
	switch r.Command {
	case protocol.BrowserCmdSelect:
		return "Selected " + r.Value + " in browser element " + r.Ref + "."
	case protocol.BrowserCmdHover:
		return "Hovered browser element " + r.Ref + "."
	case protocol.BrowserCmdDrag:
		return "Dragged browser element " + r.SourceRef + " to " + r.TargetRef + "."
	case protocol.BrowserCmdScroll:
		var b strings.Builder
		b.Grow(48 + len(r.Ref))
		if r.Ref != "" {
			b.WriteString("Scrolled browser element ")
			b.WriteString(r.Ref)
			b.WriteString(" by ")
		} else {
			b.WriteString("Scrolled browser by ")
		}
		writeNum(&b, r.DeltaX)
		b.WriteString(", ")
		writeNum(&b, r.DeltaY)
		b.WriteByte('.')
		return b.String()
	case protocol.BrowserCmdResize:
		var b strings.Builder
		b.Grow(48)
		b.WriteString("Resized browser viewport to ")
		writeInt(&b, r.Width)
		b.WriteByte('x')
		writeInt(&b, r.Height)
		b.WriteByte('.')
		return b.String()
	case protocol.BrowserCmdCloseTab:
		return "Closed browser tab " + r.BrowserID + "."
	case protocol.BrowserCmdClick:
		return "Clicked browser element " + r.Ref + "."
	case protocol.BrowserCmdFill:
		return "Filled browser element " + r.Ref + "."
	case protocol.BrowserCmdEvaluate:
		if r.Truncated {
			var b strings.Builder
			b.Grow(len("Browser evaluate returned:\n") + len(r.ResultJSON) + len("\nResult was truncated."))
			b.WriteString("Browser evaluate returned:\n")
			b.WriteString(r.ResultJSON)
			b.WriteString("\nResult was truncated.")
			return b.String()
		}
		return "Browser evaluate returned:\n" + r.ResultJSON
	case protocol.BrowserCmdLogs:
		c, n := len(r.Console), len(r.Network)
		var b strings.Builder
		if c+n == 0 {
			b.Grow(64)
			writeLogsHeader(&b, c, n)
			return b.String()
		}
		// Estimate exact buffer size so logs JSON renders in a single allocation.
		est := 128 + c*96 + n*144
		for i := range r.Console {
			est += len(r.Console[i].Message) + len(r.Console[i].Source)
		}
		for i := range r.Network {
			est += len(r.Network[i].URL) + len(r.Network[i].Type)
		}
		b.Grow(est)
		writeLogsHeader(&b, c, n)
		b.WriteByte('\n')
		writeLogsJSON(&b, r.Console, r.Network)
		return b.String()
	case protocol.BrowserCmdType:
		if r.Ref != "" {
			return "Typed into browser element " + r.Ref + "."
		}
		return "Typed into the focused browser element."
	case protocol.BrowserCmdKeypress:
		if r.Ref != "" {
			return "Pressed " + r.Key + " on browser element " + r.Ref + "."
		}
		return "Pressed " + r.Key + " in the browser."
	case protocol.BrowserCmdNavigate:
		return "Navigated browser to " + r.URL + "."
	case protocol.BrowserCmdBack, protocol.BrowserCmdForward, protocol.BrowserCmdReload:
		return "Browser " + r.Command + " complete."
	case protocol.BrowserCmdScreenshot:
		var b strings.Builder
		b.Grow(48)
		b.WriteString("Captured browser screenshot (")
		writeInt(&b, r.Width)
		b.WriteByte('x')
		writeInt(&b, r.Height)
		b.WriteString(").")
		return b.String()
	case protocol.BrowserCmdUpload:
		n := len(r.FilePaths)
		var b strings.Builder
		b.Grow(48 + len(r.Ref))
		b.WriteString("Uploaded ")
		writeInt(&b, n)
		b.WriteByte(' ')
		b.WriteString(plural(n, "file", "files"))
		b.WriteString(" to browser element ")
		b.WriteString(r.Ref)
		b.WriteByte('.')
		return b.String()
	case protocol.BrowserCmdListTabs:
		n := len(r.Tabs)
		if n == 0 {
			return "No Kaji browser tabs are open. Call browser_new_tab to create one."
		}
		est := 88
		for i := range r.Tabs {
			t := &r.Tabs[i]
			hostLen := 0
			if t.BrowserHost != nil {
				hostLen = len(t.BrowserHost.Label)
			}
			est += 48 + len(t.BrowserID) + max(len(t.Title), len("Untitled")) + len(t.URL) + hostLen
		}
		var b strings.Builder
		b.Grow(est)
		b.WriteString("Found ")
		writeInt(&b, n)
		b.WriteString(" Kaji browser ")
		b.WriteString(plural(n, "tab", "tabs"))
		b.WriteString(". Use these browserId values for tab-scoped browser tools.")
		for i := range r.Tabs {
			t := &r.Tabs[i]
			b.WriteString("\n- browserId=")
			b.WriteString(t.BrowserID)
			if t.IsActive {
				b.WriteString(" active")
			}
			title := t.Title
			if title == "" {
				title = "Untitled"
			}
			b.WriteString(" title=")
			writeJSONString(&b, title)
			b.WriteString(" url=")
			b.WriteString(t.URL)
			b.WriteString(" host=")
			host := ""
			if t.BrowserHost != nil {
				host = t.BrowserHost.Label
			}
			writeJSONString(&b, host)
		}
		return b.String()
	case protocol.BrowserCmdNewTab:
		host := ""
		if r.BrowserHost != nil {
			host = r.BrowserHost.Label
		}
		return "Created browser tab browserId=" + r.BrowserID + " url=" + r.URL + " on " + host + ". Use this browserId for tab-scoped browser tools."
	case protocol.BrowserCmdSnapshot:
		var b strings.Builder
		writeSnapshotSummary(&b, r, 0)
		return b.String()
	case protocol.BrowserCmdWait:
		return "Browser wait matched " + r.Matched + "."
	}
	return "Browser " + r.Command + " complete."
}

func writeLogsHeader(b *strings.Builder, c, n int) {
	b.WriteString("Read ")
	writeInt(b, c)
	b.WriteString(" console ")
	b.WriteString(plural(c, "log", "logs"))
	b.WriteString(" and ")
	writeInt(b, n)
	b.WriteString(" network ")
	b.WriteString(plural(n, "entry", "entries"))
	b.WriteByte('.')
}

// writeLogsJSON writes indented JSON matching json.MarshalIndent(logsSummaryPayload{Console, Network}, "", "  ") byte-for-byte.
func writeLogsJSON(b *strings.Builder, console []protocol.BrowserConsoleLogEntry, network []protocol.BrowserNetworkLogEntry) {
	b.WriteString("{\n  \"console\": ")
	if console == nil {
		b.WriteString("null")
	} else if len(console) == 0 {
		b.WriteString("[]")
	} else {
		b.WriteString("[\n")
		for i := range console {
			e := &console[i]
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString("    {\n      \"level\": ")
			writeJSONString(b, e.Level)
			b.WriteString(",\n      \"message\": ")
			writeJSONString(b, e.Message)
			if e.Source != "" {
				b.WriteString(",\n      \"source\": ")
				writeJSONString(b, e.Source)
			}
			if e.Line != 0 {
				b.WriteString(",\n      \"line\": ")
				writeInt(b, e.Line)
			}
			b.WriteString(",\n      \"timestamp\": ")
			writeJSONFloat(b, e.Timestamp)
			b.WriteString("\n    }")
		}
		b.WriteString("\n  ]")
	}
	b.WriteString(",\n  \"network\": ")
	if network == nil {
		b.WriteString("null")
	} else if len(network) == 0 {
		b.WriteString("[]")
	} else {
		b.WriteString("[\n")
		for i := range network {
			e := &network[i]
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString("    {\n      \"url\": ")
			writeJSONString(b, e.URL)
			if e.Method != "" {
				b.WriteString(",\n      \"method\": ")
				writeJSONString(b, e.Method)
			}
			if e.Status != 0 {
				b.WriteString(",\n      \"status\": ")
				writeInt(b, e.Status)
			}
			if e.Type != "" {
				b.WriteString(",\n      \"type\": ")
				writeJSONString(b, e.Type)
			}
			b.WriteString(",\n      \"startTime\": ")
			writeJSONFloat(b, e.StartTime)
			b.WriteString(",\n      \"duration\": ")
			writeJSONFloat(b, e.Duration)
			if e.TransferSize != 0 {
				b.WriteString(",\n      \"transferSize\": ")
				writeJSONFloat(b, e.TransferSize)
			}
			b.WriteString("\n    }")
		}
		b.WriteString("\n  ]")
	}
	b.WriteString("\n}")
}

func writeJSONFloat(b *strings.Builder, f float64) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		b.WriteString("null")
		return
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		fmtByte = 'e'
	}
	var buf [32]byte
	out := strconv.AppendFloat(buf[:0], f, fmtByte, -1, 64)
	if fmtByte == 'e' {
		// Match encoding/json: strip leading zero in negative two-digit exponent (e.g. e-07 -> e-7).
		n := len(out)
		if n >= 4 && out[n-4] == 'e' && out[n-3] == '-' && out[n-2] == '0' {
			out[n-2] = out[n-1]
			out = out[:n-1]
		}
	}
	b.Write(out)
}

func writeSnapshotSummary(b *strings.Builder, r *protocol.BrowserAutomationResult, extraCap int) {
	nodes, refs := 0, 0
	if r.Stats != nil {
		nodes, refs = r.Stats.NodeCount, r.Stats.RefCount
	}
	title := r.Title
	if title == "" {
		title = "Untitled"
	}
	b.Grow(len(r.Snapshot) + len(title) + len(r.URL) + 80 + extraCap)
	b.WriteString("Snapshot captured ")
	writeInt(b, nodes)
	b.WriteByte(' ')
	b.WriteString(plural(nodes, "node", "nodes"))
	b.WriteString(" with ")
	writeInt(b, refs)
	b.WriteByte(' ')
	b.WriteString(plural(refs, "ref", "refs"))
	b.WriteString(".\nTitle: ")
	b.WriteString(title)
	b.WriteString("\nURL: ")
	b.WriteString(r.URL)
	b.WriteString("\n\n")
	b.WriteString(r.Snapshot)
}

func summarizeError(e protocol.BrowserAutomationError) string {
	switch e.Code {
	case protocol.BrowserErrDisabled:
		return "Browser tools are disabled. Enable browser tools on the host, then try again."
	case protocol.BrowserErrStaleRef:
		return "That browser element reference is stale. Take a new browser snapshot and try again."
	case protocol.BrowserErrHostAmbiguous:
		var b strings.Builder
		b.Grow(len(e.Message) + len(e.BrowserHosts)*48)
		b.WriteString(e.Message)
		for _, h := range e.BrowserHosts {
			b.WriteByte('\n')
			writeHost(&b, h)
		}
		return b.String()
	}
	return e.Message
}

func withDialogs(summary string, dialogs []protocol.BrowserDialogEvent) string {
	if len(dialogs) == 0 {
		return summary
	}
	var b strings.Builder
	b.Grow(len(summary) + 32 + len(dialogs)*32)
	b.WriteString(summary)
	writeDialogs(&b, dialogs)
	return b.String()
}

func writeDialogs(b *strings.Builder, dialogs []protocol.BrowserDialogEvent) {
	b.WriteString("\nHandled browser ")
	if len(dialogs) > 1 {
		b.WriteString("dialogs: ")
	} else {
		b.WriteString("dialog: ")
	}
	for i := range dialogs {
		if i > 0 {
			b.WriteString("; ")
		}
		d := &dialogs[i]
		b.WriteString(d.Action)
		b.WriteByte(' ')
		b.WriteString(d.Type)
		b.WriteByte(' ')
		writeJSONString(b, d.Message)
	}
	b.WriteByte('.')
}

func writeHost(b *strings.Builder, h protocol.BrowserHostTarget) {
	b.WriteString("- ")
	b.WriteString(h.Label)
	b.WriteString(" (")
	b.WriteString(h.BrowserHostID)
	b.WriteByte(')')
	if !h.CanOpenTabs {
		b.WriteString(" (cannot open tabs)")
	}
}

const lowerHex = "0123456789abcdef"

// writeJSONString writes s as a JSON string matching encoding/json.Marshal (with HTML escaping) without intermediate allocations.
func writeJSONString(b *strings.Builder, s string) {
	first := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= utf8.RuneSelf || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			first = i
			break
		}
	}
	if first < 0 {
		b.WriteByte('"')
		b.WriteString(s)
		b.WriteByte('"')
		return
	}
	// Check for Go-version-sensitive edge cases (\b, \f, invalid UTF-8) from first onward before writing into b.
	for i := first; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c == '\b' || c == '\f' {
				encoded, _ := json.Marshal(s)
				b.Write(encoded)
				return
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			encoded, _ := json.Marshal(s)
			b.Write(encoded)
			return
		}
		i += size
	}
	b.WriteByte('"')
	start := 0
	for i := first; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
				i++
				continue
			}
			if start < i {
				b.WriteString(s[start:i])
			}
			switch c {
			case '\\', '"':
				b.WriteByte('\\')
				b.WriteByte(c)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			default:
				b.WriteString(`\u00`)
				b.WriteByte(lowerHex[c>>4])
				b.WriteByte(lowerHex[c&0x0f])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				b.WriteString(s[start:i])
			}
			b.WriteString(`\u202`)
			b.WriteByte(lowerHex[r&0x0f])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		b.WriteString(s[start:])
	}
	b.WriteByte('"')
}

func writeNum(b *strings.Builder, f float64) {
	var buf [32]byte
	raw := strconv.AppendFloat(buf[:0], f, 'f', 3, 64)
	end := len(raw)
	for end > 0 && raw[end-1] == '0' {
		end--
	}
	if end > 0 && raw[end-1] == '.' {
		end--
	}
	b.Write(raw[:end])
}

func num(f float64) string {
	var b strings.Builder
	writeNum(&b, f)
	return b.String()
}
