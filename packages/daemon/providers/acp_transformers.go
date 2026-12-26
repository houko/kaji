//go:build !js

package providers

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ACPToolCall is the merged state of one ACP tool call across its tool_call and tool_call_update notifications.
type ACPToolCall struct {
	ID        string
	Name      string
	Title     string
	Kind      string
	Status    string
	Input     any
	Output    any
	Content   any
	Locations []string
	// MCPServers are the names of the MCP servers the turn configured.
	MCPServers []string
}

// acpVendor translates what an ACP agent sends beyond the protocol.
type acpVendor struct {
	// toolCall rewrites a tool call into the name and detail Kaji shows.
	toolCall func(call ACPToolCall, previous *ACPToolCall) (string, *protocol.ToolCallDetail)
	// notification handles a notification the ACP client does not know and reports whether it did.
	notification func(method string, params json.RawMessage, sink EventSink) bool
}

var acpVendors = map[string]acpVendor{
	"antigravity": {toolCall: AntigravityToolCall},
	"hermes":      {toolCall: HermesToolCall},
	"hoplite":     {notification: HopliteRunPhase},
}

// mergeACPToolCall folds an update into the previous snapshot: fields the update sends replace the old ones.
func mergeACPToolCall(u map[string]any, prev *ACPToolCall) ACPToolCall {
	var c ACPToolCall
	if prev != nil {
		c = *prev
	}
	if v, _ := u["toolCallId"].(string); v != "" {
		c.ID = v
	}
	if v, _ := u["name"].(string); v != "" {
		c.Name = v
	}
	if v, _ := u["title"].(string); v != "" {
		c.Title = v
	}
	if v, _ := u["kind"].(string); v != "" {
		c.Kind = v
	}
	if v, _ := u["status"].(string); v != "" {
		c.Status = v
	}
	if v, ok := u["rawInput"]; ok {
		c.Input = v
	}
	if v, ok := u["rawOutput"]; ok {
		c.Output = v
	}
	if v, ok := u["content"]; ok {
		c.Content = v
	}
	if locs, ok := u["locations"].([]any); ok {
		c.Locations = nil
		for _, l := range locs {
			if m, ok := l.(map[string]any); ok {
				if p, _ := m["path"].(string); p != "" {
					c.Locations = append(c.Locations, p)
				}
			}
		}
	}
	return c
}

// merge takes over the fields an update sends.
func (c *ACPToolCall) merge(u *acpNotificationUpdate, title string, input any, hasInput bool, output any, hasOutput bool) {
	if u.ToolCallID != "" {
		c.ID = u.ToolCallID
	}
	if u.Name != "" {
		c.Name = u.Name
	}
	if title != "" {
		c.Title = title
	}
	if u.Kind != "" {
		c.Kind = u.Kind
	}
	if u.Status != "" {
		c.Status = u.Status
	}
	if hasInput {
		c.Input = input
	}
	if hasOutput {
		c.Output = output
	}
	if len(u.Content) > 0 {
		c.Content = decodeACPJSONValue(u.Content)
	}
	if len(u.Locations) > 0 {
		c.Locations = make([]string, 0, len(u.Locations))
		for _, l := range u.Locations {
			if l.Path != "" {
				c.Locations = append(c.Locations, l.Path)
			}
		}
	}
}

// acpToolDetail is what a call shows for an agent without a vendor translation. The title is free text, often the command or the path itself, so the tool's name and kind come first where the call has something to show for them.
func acpToolDetail(call ACPToolCall) *protocol.ToolCallDetail {
	input, _ := call.Input.(map[string]any)
	names := []string{call.Name, call.Kind, call.Title}
	if call.Kind == "edit" {
		// The title may still tell writing a whole file from editing one.
		names = []string{call.Name, call.Title, call.Kind}
	}
	var detail *protocol.ToolCallDetail
	for _, name := range names {
		d := normalizeToolDetail(name, input)
		switch d.Type {
		case protocol.ToolDetailUnknown:
			continue
		case protocol.ToolDetailShell:
			if d.Command == "" {
				continue
			}
		case protocol.ToolDetailRead, protocol.ToolDetailEdit, protocol.ToolDetailWrite:
			if d.FilePath == "" && len(call.Locations) > 0 {
				d.FilePath = call.Locations[0]
			}
			if d.FilePath == "" {
				continue
			}
		default:
			if len(input) == 0 {
				continue
			}
		}
		detail = d
		break
	}
	if detail == nil {
		detail = normalizeToolDetail(call.Title, input)
	}
	switch out := call.Output.(type) {
	case string:
		detail.Output = out
	case map[string]any:
		detail.Output = firstString(out, "output")
	}
	if detail.Output == "" {
		detail.Output = acpContentOutput(call.Content)
	}
	if parts := acpEditParts(call.Content); len(parts) > 0 && detail.OldString == "" && detail.NewString == "" && detail.Content == "" {
		if detail.Type == protocol.ToolDetailUnknown {
			detail.Type = protocol.ToolDetailEdit
		}
		if detail.FilePath == "" {
			detail.FilePath = parts[0].file
		}
		detail.OldString, detail.NewString = joinEditParts(parts)
	}
	return detail
}

// acpContentOutput joins the text blocks of a call's content.
func acpContentOutput(content any) string {
	var parts []string
	blocks, _ := content.([]any)
	for _, b := range blocks {
		m, _ := b.(map[string]any)
		if c, _ := m["content"].(map[string]any); c != nil {
			if text := firstString(c, "text"); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func inputMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func stringOf(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// AntigravityToolCall maps agy's native tools (run_command, write_file, search_web, reads) to Kaji rows and names MCP calls "server.tool". Ported from Paseo plugins/antigravity-provider/server/tool-calls.ts.
func AntigravityToolCall(call ACPToolCall, _ *ACPToolCall) (string, *protocol.ToolCallDetail) {
	name := call.Name
	if name == "" {
		name = call.Title
	}
	if strings.HasPrefix(name, "mcp_") {
		return antigravityMCPCall(call, name)
	}
	in := inputMap(call.Input)
	switch name {
	case "run_command":
		cmd, ok := in["CommandLine"].(string)
		if !ok {
			break
		}
		d := &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: cmd, RawInput: in}
		if out := inputMap(call.Output); out != nil {
			d.Output, _ = out["output"].(string)
			if code, ok := out["exit_code"].(float64); ok {
				c := int(code)
				d.ExitCode = &c
			}
		}
		return "", d
	case "write_file":
		path, ok := in["Path"].(string)
		if !ok {
			break
		}
		content, _ := in["Content"].(string)
		return "", &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: path, Content: content, RawInput: in}
	case "search_web":
		if q, ok := in["query"].(string); ok {
			return "", &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: q, RawInput: in}
		}
	}
	if call.Kind != "read" {
		return "", nil
	}
	path := ""
	if len(call.Locations) > 0 {
		path = call.Locations[0]
	} else if p, ok := in["Path"].(string); ok {
		path = p
	}
	if path == "" {
		return "", nil
	}
	return "", &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: path, RawInput: in}
}

// antigravityMCPCall resolves "mcp_<server>_<tool>": the wire uses the same separator inside names and between server and tool, so a server is only named when exactly one configured server matches.
func antigravityMCPCall(call ACPToolCall, wireName string) (string, *protocol.ToolCallDetail) {
	qualified := wireName[len("mcp_"):]
	var matched string
	ambiguous := false
	for _, s := range call.MCPServers {
		if s == "" || s == matched {
			continue
		}
		if len(qualified) > len(s) && qualified[len(s)] == '_' && strings.HasPrefix(qualified, s) {
			if matched == "" {
				matched = s
			} else {
				ambiguous = true
				break
			}
		}
	}
	if !ambiguous && matched != "kaji" && len(qualified) > len("kaji") && qualified[len("kaji")] == '_' && strings.HasPrefix(qualified, "kaji") {
		if matched == "" {
			matched = "kaji"
		} else {
			ambiguous = true
		}
	}

	name := wireName
	if matched != "" && !ambiguous {
		name = matched + "." + qualified[len(matched)+1:]
	}
	in := inputMap(call.Input)
	if in != nil {
		if _, hasSummary := in["toolSummary"]; hasSummary {
			if len(in) == 1 {
				in = nil
			} else {
				args := make(map[string]any, len(in)-1)
				for k, v := range in {
					if k != "toolSummary" {
						args[k] = v
					}
				}
				in = args
			}
		}
	}
	return name, &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: in, Output: stringOf(call.Output)}
}

// HermesToolCall recovers the command of a Hermes terminal call: Hermes titles it with a summary and sends the command only as "$ <command>" text in the call's first update, which the completed update replaces with the result. Ported from Paseo plugins/hermes-provider/server/terminal-command.ts.
func HermesToolCall(call ACPToolCall, previous *ACPToolCall) (string, *protocol.ToolCallDetail) {
	if call.Kind != "execute" {
		return "", nil
	}
	in := inputMap(call.Input)
	if cmd, ok := in["command"].(string); ok {
		return "", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: cmd, Output: stringOf(call.Output), RawInput: in}
	}
	cmd, ok := hermesStartCommand(call.Content)
	if !ok && previous != nil {
		cmd, ok = hermesPreviousCommand(previous)
	}
	if !ok {
		return "", nil
	}
	d := &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: cmd, Output: stringOf(call.Output)}
	if d.Output == "" {
		if text, ok := contentText(call.Content); ok && !strings.HasPrefix(text, "$ ") {
			d.Output = text
		}
	}
	return "", d
}

func hermesPreviousCommand(previous *ACPToolCall) (string, bool) {
	if cmd, ok := inputMap(previous.Input)["command"].(string); ok {
		return cmd, true
	}
	return hermesStartCommand(previous.Content)
}

// hermesStartCommand reads a content list of exactly one text block starting with "$ ".
func hermesStartCommand(content any) (string, bool) {
	text, ok := contentText(content)
	if !ok || !strings.HasPrefix(text, "$ ") {
		return "", false
	}
	return strings.TrimPrefix(text, "$ "), true
}

func contentText(content any) (string, bool) {
	list, ok := content.([]any)
	if !ok || len(list) != 1 {
		return "", false
	}
	block := inputMap(list[0])
	if block["type"] != "content" {
		return "", false
	}
	inner := inputMap(block["content"])
	if inner["type"] != "text" {
		return "", false
	}
	text, ok := inner["text"].(string)
	return text, ok
}

// hopliteRuns remembers which Hoplite runs already have a provisioning row.
var hopliteRuns sync.Map

// HopliteRunPhase shows Hoplite's cloud workspace provisioning (`_hoplite/run_phase`) as one tool row per run; a null phase ends it. Ported from Paseo plugins/hoplite-provider/server/run-phase.ts.
func HopliteRunPhase(method string, params json.RawMessage, sink EventSink) bool {
	if method != "_hoplite/run_phase" {
		return false
	}
	var p struct {
		RunID string  `json:"runId"`
		Phase *string `json:"phase"`
		Label *string `json:"label"`
	}
	if json.Unmarshal(params, &p) != nil || p.RunID == "" {
		return false
	}
	id := "hoplite-run-phase:" + p.RunID
	label := "Workspace ready"
	status := protocol.ToolCallCompleted
	if p.Phase != nil {
		status = protocol.ToolCallRunning
		label = *p.Phase
		if p.Label != nil {
			label = *p.Label
		}
	}
	detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Description: label}
	if _, started := hopliteRuns.LoadOrStore(id, true); !started {
		sink.OnToolCallStart(id, "Hoplite workspace", detail)
	}
	sink.OnToolCallUpdate(id, status, detail)
	if status == protocol.ToolCallCompleted {
		hopliteRuns.Delete(id)
	}
	return true
}
