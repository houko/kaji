//go:build !js

package sessioncmd

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// matchesTimelineFilter mirrors Paseo's `logs --filter`: tools, text, errors, permissions, or a substring of the item type.
func matchesTimelineFilter(item protocol.TimelineItem, filter string) bool {
	if filter == "" {
		return true
	}
	return matchesNormalizedTimelineFilter(&item, strings.ToLower(strings.TrimSpace(filter)))
}

func matchesNormalizedTimelineFilter(item *protocol.TimelineItem, f string) bool {
	if f == "" {
		return true
	}
	switch f {
	case "tools":
		return item.Type == protocol.TimelineToolCall
	case "text":
		return item.Type == protocol.TimelineUserMessage || item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning
	case "errors":
		return item.Type == protocol.TimelineError || (item.Type == protocol.TimelineNotification && item.Severity == "error")
	case "permissions":
		return item.ToolStatus == protocol.ToolCallWaiting || strings.Contains(strings.ToLower(string(item.Type)), "permission")
	default:
		return strings.Contains(strings.ToLower(string(item.Type)), f)
	}
}

// formatTimelineItem renders one timeline item as transcript text (without a trailing newline). It returns "" for items that have nothing to show.
func formatTimelineItem(item protocol.TimelineItem) string {
	var buf [256]byte
	out := appendTimelineItem(buf[:0], &item)
	if len(out) == 0 {
		return ""
	}
	return string(out)
}

func appendTimelineItem(dst []byte, item *protocol.TimelineItem) []byte {
	text := strings.TrimSpace(item.Text)
	switch item.Type {
	case protocol.TimelineUserMessage:
		dst = append(dst, "[User] "...)
		return append(dst, text...)
	case protocol.TimelineAssistantMessage:
		return append(dst, text...)
	case protocol.TimelineReasoning:
		if text == "" {
			return dst
		}
		dst = append(dst, "[Thought] "...)
		return append(dst, text...)
	case protocol.TimelineToolCall:
		return appendToolCall(dst, item)
	case protocol.TimelineTodo:
		done := 0
		for i := range item.Todos {
			if item.Todos[i].Status == "completed" {
				done++
			}
		}
		dst = append(dst, "[Todo] "...)
		dst = strconv.AppendInt(dst, int64(done), 10)
		dst = append(dst, '/')
		dst = strconv.AppendInt(dst, int64(len(item.Todos)), 10)
		return append(dst, " completed"...)
	case protocol.TimelineError:
		dst = append(dst, "[Error] "...)
		return append(dst, text...)
	case protocol.TimelineNotification:
		sev := item.Severity
		if sev == "" {
			sev = "info"
		}
		dst = append(dst, '[')
		if sev[0] >= 'a' && sev[0] <= 'z' {
			dst = append(dst, sev[0]-('a'-'A'))
			dst = append(dst, sev[1:]...)
		} else {
			dst = append(dst, strings.ToUpper(sev[:1])...)
			dst = append(dst, sev[1:]...)
		}
		dst = append(dst, "] "...)
		return append(dst, text...)
	case protocol.TimelineProviderSwitch:
		dst = append(dst, "[Provider] "...)
		return append(dst, text...)
	case protocol.TimelineModelBackup:
		dst = append(dst, "[Backup model] "...)
		return append(dst, text...)
	case protocol.TimelineUsageResumed:
		dst = append(dst, "[Usage restored] "...)
		return append(dst, text...)
	case protocol.TimelineCompaction:
		dst = append(dst, "[Compaction] "...)
		if c := item.Compaction; c != nil {
			return append(dst, c.Summary(item.Streaming)...)
		}
		return append(dst, text...)
	case protocol.TimelineGoalTurn:
		if g := item.Goal; g != nil {
			dst = append(dst, "[Goal turn "...)
			dst = strconv.AppendInt(dst, int64(g.Turn), 10)
			dst = append(dst, "] "...)
			return append(dst, g.Objective...)
		}
		return dst
	case protocol.TimelineGoalAchieved:
		if g := item.Goal; g != nil {
			dst = append(dst, "[Goal achieved · "...)
			dst = strconv.AppendInt(dst, int64(g.Turns), 10)
			dst = append(dst, " turns · "...)
			dst = append(dst, (time.Duration(g.DurationMs) * time.Millisecond).Round(time.Second).String()...)
			dst = append(dst, "] "...)
			return append(dst, g.Objective...)
		}
		return dst
	default:
		if text == "" {
			return dst
		}
		dst = append(dst, '[')
		dst = append(dst, item.Type...)
		dst = append(dst, "] "...)
		return append(dst, text...)
	}
}

func appendToolCall(dst []byte, item *protocol.TimelineItem) []byte {
	name := item.ToolName
	if name == "" {
		name = "tool"
	}
	status := string(item.ToolStatus)
	if status == "" {
		status = string(protocol.ToolCallRunning)
	}
	dst = append(dst, "[Tool: "...)
	dst = append(dst, name...)
	dst = append(dst, "] "...)
	dst = append(dst, status...)
	if d := item.Detail; d != nil {
		target := cmdutil.FirstNonEmpty(d.Command, d.FilePath, d.Query, d.URL, d.Description)
		if target != "" {
			dst = append(dst, ' ')
			dst = append(dst, cmdutil.OneLine(target, 120)...)
		}
	}
	return dst
}

const hexDigits = "0123456789abcdef"

// appendJSONString appends s as an encoding/json-compatible JSON string (including HTML escaping).
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b >= 0x20 && b != '"' && b != '\\' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0x0f])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, `\ufffd`...)
			i += size
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[r&0x0f])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return append(dst, '"')
}

func appendJSONStrField(dst []byte, key, val string) []byte {
	if val == "" {
		return dst
	}
	dst = append(dst, ',')
	dst = append(dst, key...)
	return appendJSONString(dst, val)
}

func appendToolCallDetailJSON(dst []byte, d *protocol.ToolCallDetail) []byte {
	dst = append(dst, `{"type":`...)
	dst = appendJSONString(dst, string(d.Type))
	dst = appendJSONStrField(dst, `"command":`, d.Command)
	dst = appendJSONStrField(dst, `"cwd":`, d.Cwd)
	if d.ExitCode != nil {
		dst = append(dst, `,"exitCode":`...)
		dst = strconv.AppendInt(dst, int64(*d.ExitCode), 10)
	}
	dst = appendJSONStrField(dst, `"output":`, d.Output)
	dst = appendJSONStrField(dst, `"filePath":`, d.FilePath)
	dst = appendJSONStrField(dst, `"oldString":`, d.OldString)
	dst = appendJSONStrField(dst, `"newString":`, d.NewString)
	dst = appendJSONStrField(dst, `"content":`, d.Content)
	dst = appendJSONStrField(dst, `"query":`, d.Query)
	dst = appendJSONStrField(dst, `"url":`, d.URL)
	dst = appendJSONStrField(dst, `"subAgentId":`, d.SubAgentID)
	dst = appendJSONStrField(dst, `"description":`, d.Description)
	return append(dst, '}')
}

// appendTimelineItemJSON encodes common TimelineItem values directly into dst matching json.Marshal byte-for-byte.
// Returns (dst, false) when exotic nested fields are present so the caller falls back to encoding/json.
func appendTimelineItemJSON(dst []byte, item *protocol.TimelineItem, stripCheckpoints bool) ([]byte, bool) {
	if len(item.Attachments) > 0 || len(item.Todos) > 0 || item.Stall != nil || item.Repeat != nil || item.Limit != nil || item.Retry != nil || item.Handover != nil ||
		(!stripCheckpoints && item.TurnDiff != nil) || item.TurnUsage != nil || len(item.PluginData) > 0 ||
		item.Goal != nil || item.AutoReview != nil || item.Compaction != nil || item.Cancel != nil || item.Restack != nil ||
		(item.Detail != nil && len(item.Detail.RawInput) > 0) {
		return dst, false
	}
	dst = append(dst, `{"type":`...)
	dst = appendJSONString(dst, string(item.Type))
	dst = appendJSONStrField(dst, `"id":`, item.ID)
	dst = appendJSONStrField(dst, `"turnId":`, item.TurnID)
	dst = appendJSONStrField(dst, `"providerMessageId":`, item.ProviderMessageID)
	dst = appendJSONStrField(dst, `"text":`, item.Text)
	dst = appendJSONStrField(dst, `"callId":`, item.CallID)
	dst = appendJSONStrField(dst, `"toolName":`, item.ToolName)
	dst = appendJSONStrField(dst, `"toolStatus":`, string(item.ToolStatus))
	if item.Detail != nil {
		dst = append(dst, `,"detail":`...)
		dst = appendToolCallDetailJSON(dst, item.Detail)
	}
	dst = appendJSONStrField(dst, `"errorCode":`, item.ErrorCode)
	dst = appendJSONStrField(dst, `"severity":`, item.Severity)
	dst = appendJSONStrField(dst, `"fromProvider":`, item.FromProvider)
	dst = appendJSONStrField(dst, `"toProvider":`, item.ToProvider)
	if !stripCheckpoints {
		dst = appendJSONStrField(dst, `"checkpointRef":`, item.CheckpointRef)
		dst = appendJSONStrField(dst, `"endCheckpointRef":`, item.EndCheckpointRef)
	}
	if item.TurnDurationMs != 0 {
		dst = append(dst, `,"turnDurationMs":`...)
		dst = strconv.AppendInt(dst, item.TurnDurationMs, 10)
	}
	dst = appendJSONStrField(dst, `"turnModel":`, item.TurnModel)
	if item.Streaming {
		dst = append(dst, `,"streaming":true`...)
	}
	dst = appendJSONStrField(dst, `"pluginId":`, item.PluginID)
	dst = appendJSONStrField(dst, `"title":`, item.Title)
	dst = appendJSONStrField(dst, `"visualId":`, item.VisualID)
	if item.VisualHeight != 0 {
		dst = append(dst, `,"visualHeight":`...)
		dst = strconv.AppendInt(dst, int64(item.VisualHeight), 10)
	}
	dst = appendJSONStrField(dst, `"interrupted":`, item.Interrupted)
	return append(dst, '}'), true
}

type renderedDigest struct {
	h1 uint64
	h2 uint64
	n  int
}

func digestBytes(b []byte) renderedDigest {
	var h1 uint64 = 0xcbf29ce484222325 ^ uint64(len(b))
	var h2 uint64 = 0x517cc1b727220a95 ^ (uint64(len(b)) << 32)
	i := 0
	for ; i+8 <= len(b); i += 8 {
		w := binary.LittleEndian.Uint64(b[i:])
		h1 = (h1 ^ w) * 0xbf58476d1ce4e5b9
		h2 = (h2 ^ (w >> 32) ^ (w << 32)) * 0x94d049bb133111eb
	}
	for ; i < len(b); i++ {
		c := uint64(b[i])
		h1 = (h1 ^ c) * 0x100000001b3
		h2 = (h2 ^ c) * 0x9e3779b97f4a7c15
	}
	return renderedDigest{h1: h1, h2: h2, n: len(b)}
}

// timelineWriter streams live session events as a transcript (or NDJSON) without duplicating streamed text. Assistant and reasoning deltas are written as they arrive; the final update of an already streamed row is skipped, tool calls print once per status change, and another row that arrives again, as a prompt does with its checkpoint when its turn ends, prints only when its text changed.
type timelineWriter struct {
	w             io.Writer
	filter        string
	jsonLines     bool
	includeEvents bool

	openSeq    int64 // sequence of the text row currently streaming, 0 when none
	streamed   map[int64]bool
	stored     map[int64]int // bytes of text the history held for a row
	toolStatus map[int64]protocol.ToolCallStatus
	printed    map[int64]renderedDigest

	buf     []byte
	jsonBuf bytes.Buffer
	jsonEnc *json.Encoder
}

func newTimelineWriter(w io.Writer, filter string, jsonLines, includeEvents bool) *timelineWriter {
	return &timelineWriter{
		w:             w,
		filter:        strings.ToLower(strings.TrimSpace(filter)),
		jsonLines:     jsonLines,
		includeEvents: includeEvents,
	}
}

func (t *timelineWriter) ensureMaps(hint int) {
	if t.streamed == nil {
		capStream := max(8, hint/2)
		t.streamed = make(map[int64]bool, capStream)
		t.stored = make(map[int64]int)
	}
	if t.toolStatus == nil {
		capTools := max(8, hint/4)
		t.toolStatus = make(map[int64]protocol.ToolCallStatus, capTools)
	}
	if t.printed == nil {
		capPrinted := max(8, hint/4)
		t.printed = make(map[int64]renderedDigest, capPrinted)
	}
	if t.buf == nil {
		t.buf = make([]byte, 0, 512)
	}
}

// closeChain ends an open streaming text line.
func (t *timelineWriter) closeChain() {
	if t.openSeq != 0 {
		if !t.jsonLines {
			_, _ = io.WriteString(t.w, "\n")
		}
		t.openSeq = 0
	}
}

func (t *timelineWriter) marshalJSONIntoBuf(item *protocol.TimelineItem, stripCheckpoints bool) []byte {
	if out, ok := appendTimelineItemJSON(t.buf[:0], item, stripCheckpoints); ok {
		t.buf = out
		return out
	}
	if t.jsonEnc == nil {
		t.jsonEnc = json.NewEncoder(&t.jsonBuf)
	}
	t.jsonBuf.Reset()
	if stripCheckpoints {
		cp := *item
		cp.CheckpointRef, cp.EndCheckpointRef, cp.TurnDiff = "", "", nil
		_ = t.jsonEnc.Encode(&cp)
	} else {
		_ = t.jsonEnc.Encode(item)
	}
	b := t.jsonBuf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b
}

// renderIntoBuf formats item into t.buf (without trailing newline) for deduplication (checkpoints stripped in JSON mode).
func (t *timelineWriter) renderIntoBuf(item *protocol.TimelineItem) []byte {
	if !t.jsonLines {
		t.buf = appendTimelineItem(t.buf[:0], item)
		return t.buf
	}
	return t.marshalJSONIntoBuf(item, true)
}

func (t *timelineWriter) writeLineBytes(b []byte) {
	if len(b) == 0 {
		return
	}
	// If b is t.buf, append '\n' in-place and write once.
	if len(t.buf) == len(b) && cap(t.buf) > 0 && &t.buf[0] == &b[0] {
		t.buf = append(t.buf, '\n')
		_, _ = t.w.Write(t.buf)
		t.buf = t.buf[:len(b)]
		return
	}
	t.buf = append(t.buf[:0], b...)
	t.buf = append(t.buf, '\n')
	_, _ = t.w.Write(t.buf)
}

func (t *timelineWriter) emitItem(item *protocol.TimelineItem) {
	if t.jsonLines {
		b := t.marshalJSONIntoBuf(item, false)
		t.writeLineBytes(b)
		return
	}
	t.buf = appendTimelineItem(t.buf[:0], item)
	t.writeLineBytes(t.buf)
}

func (t *timelineWriter) emitRendered(item *protocol.TimelineItem, rendered []byte) {
	if !t.jsonLines {
		t.writeLineBytes(rendered)
		return
	}
	if item.CheckpointRef == "" && item.EndCheckpointRef == "" && item.TurnDiff == nil {
		t.writeLineBytes(rendered)
		return
	}
	t.emitItem(item)
}

// rememberRows records persisted rows as already seen without printing them, so later stream updates of older rows are not reprinted.
func (t *timelineWriter) rememberRows(rows []protocol.TimelineRow) {
	t.ensureMaps(len(rows))
	for i := range rows {
		r := &rows[i]
		if r.Item.Type == protocol.TimelineAssistantMessage || r.Item.Type == protocol.TimelineReasoning {
			t.streamed[r.Sequence], t.stored[r.Sequence] = true, len(r.Item.Text)
		}
		if r.Item.Type == protocol.TimelineToolCall {
			t.toolStatus[r.Sequence] = r.Item.ToolStatus
		}
		t.printed[r.Sequence] = digestBytes(t.renderIntoBuf(&r.Item))
	}
}

// writeHistory prints already persisted rows, remembering which ones were complete so later stream updates do not repeat them.
func (t *timelineWriter) writeHistory(rows []protocol.TimelineRow) {
	t.ensureMaps(len(rows))
	for i := range rows {
		r := &rows[i]
		isText := r.Item.Type == protocol.TimelineAssistantMessage || r.Item.Type == protocol.TimelineReasoning
		if isText {
			t.streamed[r.Sequence], t.stored[r.Sequence] = true, len(r.Item.Text)
			if matchesNormalizedTimelineFilter(&r.Item, t.filter) {
				t.emitItem(&r.Item)
			}
			continue
		}
		if r.Item.Type == protocol.TimelineToolCall {
			t.toolStatus[r.Sequence] = r.Item.ToolStatus
			if matchesNormalizedTimelineFilter(&r.Item, t.filter) {
				t.emitItem(&r.Item)
			}
			continue
		}
		rendered := t.renderIntoBuf(&r.Item)
		t.printed[r.Sequence] = digestBytes(rendered)
		if matchesNormalizedTimelineFilter(&r.Item, t.filter) {
			t.emitRendered(&r.Item, rendered)
		}
	}
}

func (t *timelineWriter) handle(ev protocol.SessionStreamEvent) {
	switch ev.Type {
	case protocol.StreamTimeline:
		// A retired row takes back a message that did not reach its turn; it is printed again when it is sent.
		if ev.Row != nil && !ev.Row.Retired {
			t.handleRow(ev.Row, ev.Delta)
		}
	case protocol.StreamTurnCompleted, protocol.StreamTurnCanceled:
		t.closeChain()
	case protocol.StreamTurnFailed:
		t.closeChain()
		if t.includeEvents && !t.jsonLines {
			fmt.Fprintf(t.w, "[Turn Failed] %s\n", ev.Error)
		}
	case protocol.StreamPermissionRequested:
		if t.includeEvents && ev.Permission != nil && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Permission Required] %s (%s)\n", ev.Permission.ToolName, ev.Permission.ID)
			if d := cmdutil.FirstNonEmpty(ev.Permission.Description, ev.Permission.Command, ev.Permission.FilePath); d != "" {
				fmt.Fprintf(t.w, "  %s\n", cmdutil.OneLine(d, 200))
			}
		}
	case protocol.StreamPermissionResolved:
		if t.includeEvents && ev.Permission != nil && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Permission %s]\n", cmdutil.OrDash(ev.Permission.Decision))
		}
	case protocol.StreamAttentionRequired:
		if t.includeEvents && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Attention Required: %s]\n", ev.Reason)
		}
	}
}

func (t *timelineWriter) handleRow(row *protocol.TimelineRow, delta string) {
	t.ensureMaps(8)
	item := &row.Item
	if !matchesNormalizedTimelineFilter(item, t.filter) {
		t.closeChain()
		return
	}
	isText := item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning
	if isText && delta != "" {
		// Text that arrived while the history was read is in the history too. A row whose text was cut for its length does not end with the delta and has no offset to compare.
		if known := t.stored[row.Sequence]; known > len(item.Text)-len(delta) && strings.HasSuffix(item.Text, delta) {
			if known >= len(item.Text) {
				return
			}
			delta = item.Text[known:]
		}
		if t.openSeq != row.Sequence {
			t.closeChain()
			t.openSeq = row.Sequence
			if !t.jsonLines && item.Type == protocol.TimelineReasoning && !t.streamed[row.Sequence] {
				_, _ = io.WriteString(t.w, "[Thought] ")
			}
		}
		t.streamed[row.Sequence] = true
		if t.jsonLines {
			frag := *item
			frag.Text = delta
			t.emitItem(&frag)
			return
		}
		_, _ = io.WriteString(t.w, delta)
		return
	}
	if isText && t.streamed[row.Sequence] {
		// Final snapshot of a row whose text was already streamed.
		if t.openSeq == row.Sequence {
			t.closeChain()
		}
		return
	}
	t.closeChain()
	if item.Type == protocol.TimelineToolCall {
		if prev, seen := t.toolStatus[row.Sequence]; seen && prev == item.ToolStatus {
			return
		}
		t.toolStatus[row.Sequence] = item.ToolStatus
		t.emitItem(item)
		return
	}
	rendered := t.renderIntoBuf(item)
	dig := digestBytes(rendered)
	if prev, seen := t.printed[row.Sequence]; seen && prev == dig {
		return
	}
	t.printed[row.Sequence] = dig
	if isText {
		t.streamed[row.Sequence] = true
	}
	t.emitRendered(item, rendered)
}
