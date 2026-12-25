package browsertools

import (
	"encoding/json"
	"fmt"
	"strings"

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
	return withDialogs(summarizeSuccess(resp.Result), resp.Dialogs)
}

// SummarizeHosts renders browser_list_hosts output.
func SummarizeHosts(hosts []protocol.BrowserHostTarget) string {
	if len(hosts) == 0 {
		return "No browser hosts are connected."
	}
	lines := []string{"Connected browser hosts"}
	for _, h := range hosts {
		lines = append(lines, formatHost(h))
	}
	return strings.Join(lines, "\n")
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

func summarizeSuccess(r *protocol.BrowserAutomationResult) string {
	if r == nil {
		return "Browser command complete."
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	switch r.Command {
	case protocol.BrowserCmdSelect:
		return fmt.Sprintf("Selected %s in browser element %s.", r.Value, r.Ref)
	case protocol.BrowserCmdHover:
		return fmt.Sprintf("Hovered browser element %s.", r.Ref)
	case protocol.BrowserCmdDrag:
		return fmt.Sprintf("Dragged browser element %s to %s.", r.SourceRef, r.TargetRef)
	case protocol.BrowserCmdScroll:
		if r.Ref != "" {
			return fmt.Sprintf("Scrolled browser element %s by %s, %s.", r.Ref, num(r.DeltaX), num(r.DeltaY))
		}
		return fmt.Sprintf("Scrolled browser by %s, %s.", num(r.DeltaX), num(r.DeltaY))
	case protocol.BrowserCmdResize:
		return fmt.Sprintf("Resized browser viewport to %dx%d.", r.Width, r.Height)
	case protocol.BrowserCmdCloseTab:
		return fmt.Sprintf("Closed browser tab %s.", r.BrowserID)
	case protocol.BrowserCmdClick:
		return fmt.Sprintf("Clicked browser element %s.", r.Ref)
	case protocol.BrowserCmdFill:
		return fmt.Sprintf("Filled browser element %s.", r.Ref)
	case protocol.BrowserCmdEvaluate:
		lines := []string{"Browser evaluate returned:", r.ResultJSON}
		if r.Truncated {
			lines = append(lines, "Result was truncated.")
		}
		return strings.Join(lines, "\n")
	case protocol.BrowserCmdLogs:
		c, n := len(r.Console), len(r.Network)
		text := fmt.Sprintf("Read %d console %s and %d network %s.", c, plural(c, "log", "logs"), n, plural(n, "entry", "entries"))
		if c+n == 0 {
			return text
		}
		body, _ := json.MarshalIndent(map[string]any{"console": r.Console, "network": r.Network}, "", "  ")
		return text + "\n" + string(body)
	case protocol.BrowserCmdType:
		if r.Ref != "" {
			return fmt.Sprintf("Typed into browser element %s.", r.Ref)
		}
		return "Typed into the focused browser element."
	case protocol.BrowserCmdKeypress:
		if r.Ref != "" {
			return fmt.Sprintf("Pressed %s on browser element %s.", r.Key, r.Ref)
		}
		return fmt.Sprintf("Pressed %s in the browser.", r.Key)
	case protocol.BrowserCmdNavigate:
		return fmt.Sprintf("Navigated browser to %s.", r.URL)
	case protocol.BrowserCmdBack, protocol.BrowserCmdForward, protocol.BrowserCmdReload:
		return fmt.Sprintf("Browser %s complete.", r.Command)
	case protocol.BrowserCmdScreenshot:
		return fmt.Sprintf("Captured browser screenshot (%dx%d).", r.Width, r.Height)
	case protocol.BrowserCmdUpload:
		n := len(r.FilePaths)
		return fmt.Sprintf("Uploaded %d %s to browser element %s.", n, plural(n, "file", "files"), r.Ref)
	case protocol.BrowserCmdListTabs:
		n := len(r.Tabs)
		if n == 0 {
			return "No Kaji browser tabs are open. Call browser_new_tab to create one."
		}
		lines := []string{fmt.Sprintf("Found %d Kaji browser %s. Use these browserId values for tab-scoped browser tools.", n, plural(n, "tab", "tabs"))}
		for _, t := range r.Tabs {
			active := ""
			if t.IsActive {
				active = " active"
			}
			title := t.Title
			if title == "" {
				title = "Untitled"
			}
			host := ""
			if t.BrowserHost != nil {
				host = t.BrowserHost.Label
			}
			lines = append(lines, fmt.Sprintf("- browserId=%s%s title=%s url=%s host=%s", t.BrowserID, active, quote(title), t.URL, quote(host)))
		}
		return strings.Join(lines, "\n")
	case protocol.BrowserCmdNewTab:
		host := ""
		if r.BrowserHost != nil {
			host = r.BrowserHost.Label
		}
		return fmt.Sprintf("Created browser tab browserId=%s url=%s on %s. Use this browserId for tab-scoped browser tools.", r.BrowserID, r.URL, host)
	case protocol.BrowserCmdSnapshot:
		nodes, refs := 0, 0
		if r.Stats != nil {
			nodes, refs = r.Stats.NodeCount, r.Stats.RefCount
		}
		title := r.Title
		if title == "" {
			title = "Untitled"
		}
		return strings.Join([]string{
			fmt.Sprintf("Snapshot captured %d %s with %d %s.", nodes, plural(nodes, "node", "nodes"), refs, plural(refs, "ref", "refs")),
			"Title: " + title,
			"URL: " + r.URL,
			"",
			r.Snapshot,
		}, "\n")
	case protocol.BrowserCmdWait:
		return fmt.Sprintf("Browser wait matched %s.", r.Matched)
	}
	return fmt.Sprintf("Browser %s complete.", r.Command)
}

func summarizeError(e protocol.BrowserAutomationError) string {
	switch e.Code {
	case protocol.BrowserErrDisabled:
		return "Browser tools are disabled. Enable browser tools on the host, then try again."
	case protocol.BrowserErrStaleRef:
		return "That browser element reference is stale. Take a new browser snapshot and try again."
	case protocol.BrowserErrHostAmbiguous:
		lines := []string{e.Message}
		for _, h := range e.BrowserHosts {
			lines = append(lines, formatHost(h))
		}
		return strings.Join(lines, "\n")
	}
	return e.Message
}

func withDialogs(summary string, dialogs []protocol.BrowserDialogEvent) string {
	if len(dialogs) == 0 {
		return summary
	}
	parts := make([]string, 0, len(dialogs))
	for _, d := range dialogs {
		parts = append(parts, fmt.Sprintf("%s %s %s", d.Action, d.Type, quote(d.Message)))
	}
	noun := "dialog"
	if len(dialogs) > 1 {
		noun = "dialogs"
	}
	return fmt.Sprintf("%s\nHandled browser %s: %s.", summary, noun, strings.Join(parts, "; "))
}

func formatHost(h protocol.BrowserHostTarget) string {
	capability := ""
	if !h.CanOpenTabs {
		capability = " (cannot open tabs)"
	}
	return fmt.Sprintf("- %s (%s)%s", h.Label, h.BrowserHostID, capability)
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func num(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.3f", f), "0"), ".")
}
