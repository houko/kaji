package browsertools

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type logsSummaryPayload struct {
	Console []protocol.BrowserConsoleLogEntry `json:"console"`
	Network []protocol.BrowserNetworkLogEntry `json:"network"`
}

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
		return "Resized browser viewport to " + strconv.Itoa(r.Width) + "x" + strconv.Itoa(r.Height) + "."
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
		b.Grow(64)
		b.WriteString("Read ")
		b.WriteString(strconv.Itoa(c))
		b.WriteString(" console ")
		b.WriteString(plural(c, "log", "logs"))
		b.WriteString(" and ")
		b.WriteString(strconv.Itoa(n))
		b.WriteString(" network ")
		b.WriteString(plural(n, "entry", "entries"))
		b.WriteByte('.')
		if c+n == 0 {
			return b.String()
		}
		body, _ := json.MarshalIndent(logsSummaryPayload{Console: r.Console, Network: r.Network}, "", "  ")
		b.Grow(1 + len(body))
		b.WriteByte('\n')
		b.Write(body)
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
		return "Captured browser screenshot (" + strconv.Itoa(r.Width) + "x" + strconv.Itoa(r.Height) + ")."
	case protocol.BrowserCmdUpload:
		n := len(r.FilePaths)
		return "Uploaded " + strconv.Itoa(n) + " " + plural(n, "file", "files") + " to browser element " + r.Ref + "."
	case protocol.BrowserCmdListTabs:
		n := len(r.Tabs)
		if n == 0 {
			return "No Kaji browser tabs are open. Call browser_new_tab to create one."
		}
		var b strings.Builder
		b.Grow(80 + n*96)
		b.WriteString("Found ")
		b.WriteString(strconv.Itoa(n))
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
	b.WriteString(strconv.Itoa(nodes))
	b.WriteByte(' ')
	b.WriteString(plural(nodes, "node", "nodes"))
	b.WriteString(" with ")
	b.WriteString(strconv.Itoa(refs))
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

func writeJSONString(b *strings.Builder, s string) {
	// Fast path: printable ASCII without JSON or HTML-escaped characters matches json.Marshal exactly.
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			clean = false
			break
		}
	}
	if clean {
		b.WriteByte('"')
		b.WriteString(s)
		b.WriteByte('"')
		return
	}
	encoded, _ := json.Marshal(s)
	b.Write(encoded)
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
