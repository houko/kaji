//go:build !js

package store

import (
	"bytes"
	"encoding/json"
	"strconv"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const hexDigits = "0123456789abcdef"

// bytesToString returns a read-only string view of b with zero allocation.
// Caller must keep b alive and unmodified for the lifetime of the returned string.
func bytesToString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return unsafe.String(unsafe.SliceData(b), len(b))
}

var timelineJSONPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

func getTimelineJSONBuf() *[]byte {
	bp := timelineJSONPool.Get().(*[]byte)
	*bp = (*bp)[:0]
	return bp
}

func putTimelineJSONBuf(bp *[]byte) {
	if bp == nil {
		return
	}
	if cap(*bp) > 256*1024 {
		return
	}
	*bp = (*bp)[:0]
	timelineJSONPool.Put(bp)
}

type pooledJSONBuf struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var genericJSONEncPool = sync.Pool{
	New: func() any {
		p := &pooledJSONBuf{}
		p.buf.Grow(1024)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

// encodePooledJSON marshals v into a pooled bytes.Buffer without the trailing newline
// added by json.Encoder. Caller must pass a pointer (&x) to avoid interface boxing copies
// and must call putPooledJSON(pb) once the returned slice is no longer used.
func encodePooledJSON(v any) (*pooledJSONBuf, []byte, error) {
	pb := genericJSONEncPool.Get().(*pooledJSONBuf)
	pb.buf.Reset()
	if err := pb.enc.Encode(v); err != nil {
		putPooledJSON(pb)
		return nil, nil, err
	}
	raw := pb.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return pb, raw, nil
}

func putPooledJSON(pb *pooledJSONBuf) {
	if pb == nil {
		return
	}
	if pb.buf.Cap() > 256*1024 {
		return
	}
	pb.buf.Reset()
	genericJSONEncPool.Put(pb)
}

// safeJSONByte reports whether an ASCII byte can be emitted verbatim inside a JSON string
// with Go's default escapeHTML=true rules.
var safeJSONByte = [128]bool{
	' ': true, '!': true, '#': true, '$': true, '%': true, '\'': true,
	'(': true, ')': true, '*': true, '+': true, ',': true, '-': true, '.': true, '/': true,
	'0': true, '1': true, '2': true, '3': true, '4': true, '5': true, '6': true, '7': true, '8': true, '9': true,
	':': true, ';': true, '=': true, '?': true, '@': true,
	'A': true, 'B': true, 'C': true, 'D': true, 'E': true, 'F': true, 'G': true, 'H': true,
	'I': true, 'J': true, 'K': true, 'L': true, 'M': true, 'N': true, 'O': true, 'P': true,
	'Q': true, 'R': true, 'S': true, 'T': true, 'U': true, 'V': true, 'W': true, 'X': true,
	'Y': true, 'Z': true, '[': true, ']': true, '^': true, '_': true, '`': true,
	'a': true, 'b': true, 'c': true, 'd': true, 'e': true, 'f': true, 'g': true, 'h': true,
	'i': true, 'j': true, 'k': true, 'l': true, 'm': true, 'n': true, 'o': true, 'p': true,
	'q': true, 'r': true, 's': true, 't': true, 'u': true, 'v': true, 'w': true, 'x': true,
	'y': true, 'z': true, '{': true, '|': true, '}': true, '~': true, 0x7f: true,
}

func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if safeJSONByte[b] {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xf])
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
			dst = append(dst, "\ufffd"...)
			i += size
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			if r == '\u2028' {
				dst = append(dst, `\u2028`...)
			} else {
				dst = append(dst, `\u2029`...)
			}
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

func appendTimelineItemJSONFast(dst []byte, it *protocol.TimelineItem) ([]byte, bool) {
	if len(it.Attachments) > 0 ||
		(it.Detail != nil && len(it.Detail.RawInput) > 0) ||
		len(it.Todos) > 0 ||
		it.Stall != nil ||
		it.Repeat != nil ||
		it.Limit != nil ||
		it.Retry != nil ||
		it.Handover != nil ||
		it.TurnDiff != nil ||
		it.TurnUsage != nil ||
		len(it.PluginData) > 0 ||
		it.Goal != nil ||
		it.AutoReview != nil ||
		it.Compaction != nil ||
		it.Cancel != nil ||
		it.Restack != nil {
		return dst, false
	}

	dst = append(dst, `{"type":`...)
	dst = appendJSONString(dst, string(it.Type))
	if it.ID != "" {
		dst = append(dst, `,"id":`...)
		dst = appendJSONString(dst, it.ID)
	}
	if it.TurnID != "" {
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONString(dst, it.TurnID)
	}
	if it.ProviderMessageID != "" {
		dst = append(dst, `,"providerMessageId":`...)
		dst = appendJSONString(dst, it.ProviderMessageID)
	}
	if it.Text != "" {
		dst = append(dst, `,"text":`...)
		dst = appendJSONString(dst, it.Text)
	}
	if it.CallID != "" {
		dst = append(dst, `,"callId":`...)
		dst = appendJSONString(dst, it.CallID)
	}
	if it.ToolName != "" {
		dst = append(dst, `,"toolName":`...)
		dst = appendJSONString(dst, it.ToolName)
	}
	if it.ToolStatus != "" {
		dst = append(dst, `,"toolStatus":`...)
		dst = appendJSONString(dst, string(it.ToolStatus))
	}
	if d := it.Detail; d != nil {
		dst = append(dst, `,"detail":{"type":`...)
		dst = appendJSONString(dst, string(d.Type))
		if d.Command != "" {
			dst = append(dst, `,"command":`...)
			dst = appendJSONString(dst, d.Command)
		}
		if d.Cwd != "" {
			dst = append(dst, `,"cwd":`...)
			dst = appendJSONString(dst, d.Cwd)
		}
		if d.ExitCode != nil {
			dst = append(dst, `,"exitCode":`...)
			dst = strconv.AppendInt(dst, int64(*d.ExitCode), 10)
		}
		if d.Output != "" {
			dst = append(dst, `,"output":`...)
			dst = appendJSONString(dst, d.Output)
		}
		if d.FilePath != "" {
			dst = append(dst, `,"filePath":`...)
			dst = appendJSONString(dst, d.FilePath)
		}
		if d.OldString != "" {
			dst = append(dst, `,"oldString":`...)
			dst = appendJSONString(dst, d.OldString)
		}
		if d.NewString != "" {
			dst = append(dst, `,"newString":`...)
			dst = appendJSONString(dst, d.NewString)
		}
		if d.Content != "" {
			dst = append(dst, `,"content":`...)
			dst = appendJSONString(dst, d.Content)
		}
		if d.Query != "" {
			dst = append(dst, `,"query":`...)
			dst = appendJSONString(dst, d.Query)
		}
		if d.URL != "" {
			dst = append(dst, `,"url":`...)
			dst = appendJSONString(dst, d.URL)
		}
		if d.SubAgentID != "" {
			dst = append(dst, `,"subAgentId":`...)
			dst = appendJSONString(dst, d.SubAgentID)
		}
		if d.Description != "" {
			dst = append(dst, `,"description":`...)
			dst = appendJSONString(dst, d.Description)
		}
		dst = append(dst, '}')
	}
	if it.ErrorCode != "" {
		dst = append(dst, `,"errorCode":`...)
		dst = appendJSONString(dst, it.ErrorCode)
	}
	if it.Severity != "" {
		dst = append(dst, `,"severity":`...)
		dst = appendJSONString(dst, it.Severity)
	}
	if it.FromProvider != "" {
		dst = append(dst, `,"fromProvider":`...)
		dst = appendJSONString(dst, it.FromProvider)
	}
	if it.ToProvider != "" {
		dst = append(dst, `,"toProvider":`...)
		dst = appendJSONString(dst, it.ToProvider)
	}
	if it.CheckpointRef != "" {
		dst = append(dst, `,"checkpointRef":`...)
		dst = appendJSONString(dst, it.CheckpointRef)
	}
	if it.EndCheckpointRef != "" {
		dst = append(dst, `,"endCheckpointRef":`...)
		dst = appendJSONString(dst, it.EndCheckpointRef)
	}
	if it.TurnDurationMs != 0 {
		dst = append(dst, `,"turnDurationMs":`...)
		dst = strconv.AppendInt(dst, it.TurnDurationMs, 10)
	}
	if it.TurnModel != "" {
		dst = append(dst, `,"turnModel":`...)
		dst = appendJSONString(dst, it.TurnModel)
	}
	if it.Streaming {
		dst = append(dst, `,"streaming":true`...)
	}
	if it.PluginID != "" {
		dst = append(dst, `,"pluginId":`...)
		dst = appendJSONString(dst, it.PluginID)
	}
	if it.Title != "" {
		dst = append(dst, `,"title":`...)
		dst = appendJSONString(dst, it.Title)
	}
	if it.VisualID != "" {
		dst = append(dst, `,"visualId":`...)
		dst = appendJSONString(dst, it.VisualID)
	}
	if it.VisualHeight != 0 {
		dst = append(dst, `,"visualHeight":`...)
		dst = strconv.AppendInt(dst, int64(it.VisualHeight), 10)
	}
	if it.Interrupted != "" {
		dst = append(dst, `,"interrupted":`...)
		dst = appendJSONString(dst, it.Interrupted)
	}
	dst = append(dst, '}')
	return dst, true
}

// marshalTimelineItemBuf appends the JSON encoding of it to dst using the zero-reflection
// fast path for common TimelineItem shapes, falling back to encoding/json.Marshal for
// complex nested fields.
func marshalTimelineItemBuf(dst []byte, it *protocol.TimelineItem) ([]byte, error) {
	if out, ok := appendTimelineItemJSONFast(dst, it); ok {
		return out, nil
	}
	b, err := json.Marshal(it)
	if err != nil {
		return dst, err
	}
	return append(dst, b...), nil
}

// --- Zero-reflection fast JSON decoder for protocol.TimelineItem ---

func internTimelineItemType(s string) protocol.TimelineItemType {
	switch s {
	case string(protocol.TimelineUserMessage):
		return protocol.TimelineUserMessage
	case string(protocol.TimelineAssistantMessage):
		return protocol.TimelineAssistantMessage
	case string(protocol.TimelineReasoning):
		return protocol.TimelineReasoning
	case string(protocol.TimelineToolCall):
		return protocol.TimelineToolCall
	case string(protocol.TimelineTodo):
		return protocol.TimelineTodo
	case string(protocol.TimelineError):
		return protocol.TimelineError
	case string(protocol.TimelineNotification):
		return protocol.TimelineNotification
	case string(protocol.TimelineCompaction):
		return protocol.TimelineCompaction
	case string(protocol.TimelinePlugin):
		return protocol.TimelinePlugin
	case string(protocol.TimelineProviderSwitch):
		return protocol.TimelineProviderSwitch
	case string(protocol.TimelineUsageResumed):
		return protocol.TimelineUsageResumed
	case string(protocol.TimelineModelBackup):
		return protocol.TimelineModelBackup
	case string(protocol.TimelineVisual):
		return protocol.TimelineVisual
	case string(protocol.TimelineGoalTurn):
		return protocol.TimelineGoalTurn
	case string(protocol.TimelineGoalAchieved):
		return protocol.TimelineGoalAchieved
	case string(protocol.TimelineAutoReview):
		return protocol.TimelineAutoReview
	case string(protocol.TimelinePromptCanceled):
		return protocol.TimelinePromptCanceled
	case string(protocol.TimelineRestack):
		return protocol.TimelineRestack
	case string(protocol.TimelineTurnInterrupted):
		return protocol.TimelineTurnInterrupted
	default:
		return protocol.TimelineItemType(s)
	}
}

func internToolCallStatus(s string) protocol.ToolCallStatus {
	switch s {
	case string(protocol.ToolCallRunning):
		return protocol.ToolCallRunning
	case string(protocol.ToolCallWaiting):
		return protocol.ToolCallWaiting
	case string(protocol.ToolCallCompleted):
		return protocol.ToolCallCompleted
	case string(protocol.ToolCallFailed):
		return protocol.ToolCallFailed
	case string(protocol.ToolCallCanceled):
		return protocol.ToolCallCanceled
	default:
		return protocol.ToolCallStatus(s)
	}
}

func internToolDetailType(s string) protocol.ToolCallDetailType {
	switch s {
	case string(protocol.ToolDetailShell):
		return protocol.ToolDetailShell
	case string(protocol.ToolDetailRead):
		return protocol.ToolDetailRead
	case string(protocol.ToolDetailEdit):
		return protocol.ToolDetailEdit
	case string(protocol.ToolDetailWrite):
		return protocol.ToolDetailWrite
	case string(protocol.ToolDetailSearch):
		return protocol.ToolDetailSearch
	case string(protocol.ToolDetailFetch):
		return protocol.ToolDetailFetch
	case string(protocol.ToolDetailSubAgent):
		return protocol.ToolDetailSubAgent
	case string(protocol.ToolDetailPlainText):
		return protocol.ToolDetailPlainText
	case string(protocol.ToolDetailPlan):
		return protocol.ToolDetailPlan
	case string(protocol.ToolDetailUnknown):
		return protocol.ToolDetailUnknown
	default:
		return protocol.ToolCallDetailType(s)
	}
}

func skipJSONWS(s string, i int) int {
	for i < len(s) {
		c := s[i]
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			break
		}
		i++
	}
	return i
}

// parseJSONKey parses a simple unescaped JSON object key starting at '"'.
// Returns ok=false if the key contains escapes or invalid syntax (caller falls back to encoding/json).
func parseJSONKey(s string, i int) (key string, next int, ok bool) {
	if i >= len(s) || s[i] != '"' {
		return "", i, false
	}
	i++
	start := i
	for i < len(s) {
		c := s[i]
		if c == '"' {
			return s[start:i], i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return "", i, false
		}
		i++
	}
	return "", i, false
}

func parseHex4(s string, i int) (rune, bool) {
	if i+4 > len(s) {
		return 0, false
	}
	var r rune
	for k := 0; k < 4; k++ {
		c := s[i+k]
		var v rune
		switch {
		case c >= '0' && c <= '9':
			v = rune(c - '0')
		case c >= 'a' && c <= 'f':
			v = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v = rune(c-'A') + 10
		default:
			return 0, false
		}
		r = (r << 4) | v
	}
	return r, true
}

// parseJSONStringValue parses a JSON string or null starting at s[i].
// Unescaped strings return a zero-allocation substring of s.
func parseJSONStringValue(s string, i int) (val string, isNull bool, next int, ok bool) {
	return parseJSONStringValueSlab(s, i, nil)
}

func parseJSONStringValueSlab(s string, i int, slab *detailSlab) (val string, isNull bool, next int, ok bool) {
	if i >= len(s) {
		return "", false, i, false
	}
	if s[i] == 'n' {
		if i+4 <= len(s) && s[i:i+4] == "null" {
			return "", true, i + 4, true
		}
		return "", false, i, false
	}
	if s[i] != '"' {
		return "", false, i, false
	}
	i++
	start := i
	for i < len(s) {
		c := s[i]
		if c == '"' {
			return s[start:i], false, i + 1, true
		}
		if c == '\\' {
			return unescapeJSONStringValueSlab(s, start, i, slab)
		}
		if c < 0x20 || c >= utf8.RuneSelf {
			if c < 0x20 {
				return "", false, i, false
			}
			// Validate UTF-8 on multi-byte sequences so invalid bytes match encoding/json's replacement behavior via fallback.
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				return "", false, i, false
			}
			i += size
			continue
		}
		i++
	}
	return "", false, i, false
}

func unescapeJSONStringValueSlab(s string, start, firstEsc int, slab *detailSlab) (val string, isNull bool, next int, ok bool) {
	bp := getTimelineJSONBuf()
	buf := append((*bp)[:0], s[start:firstEsc]...)
	i := firstEsc
	for i < len(s) {
		c := s[i]
		if c == '"' {
			var out string
			if slab != nil && len(buf) <= 4096 {
				out = slab.allocString(buf)
			} else {
				out = string(buf)
			}
			*bp = buf
			putTimelineJSONBuf(bp)
			return out, false, i + 1, true
		}
		if c == '\\' {
			i++
			if i >= len(s) {
				*bp = buf
				putTimelineJSONBuf(bp)
				return "", false, i, false
			}
			switch s[i] {
			case '"', '\\', '/':
				buf = append(buf, s[i])
				i++
			case 'b':
				buf = append(buf, '\b')
				i++
			case 'f':
				buf = append(buf, '\f')
				i++
			case 'n':
				buf = append(buf, '\n')
				i++
			case 'r':
				buf = append(buf, '\r')
				i++
			case 't':
				buf = append(buf, '\t')
				i++
			case 'u':
				r1, ok1 := parseHex4(s, i+1)
				if !ok1 {
					*bp = buf
					putTimelineJSONBuf(bp)
					return "", false, i, false
				}
				i += 5
				if utf16.IsSurrogate(r1) {
					if i+6 <= len(s) && s[i] == '\\' && s[i+1] == 'u' {
						if r2, ok2 := parseHex4(s, i+2); ok2 {
							dec := utf16.DecodeRune(r1, r2)
							if dec != unicode.ReplacementChar {
								buf = utf8.AppendRune(buf, dec)
								i += 6
								continue
							}
						}
					}
					buf = utf8.AppendRune(buf, unicode.ReplacementChar)
					continue
				}
				buf = utf8.AppendRune(buf, r1)
			default:
				*bp = buf
				putTimelineJSONBuf(bp)
				return "", false, i, false
			}
			continue
		}
		if c < 0x20 {
			*bp = buf
			putTimelineJSONBuf(bp)
			return "", false, i, false
		}
		if c >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				*bp = buf
				putTimelineJSONBuf(bp)
				return "", false, i, false
			}
			buf = append(buf, s[i:i+size]...)
			i += size
			continue
		}
		segStart := i
		i++
		for i < len(s) && s[i] >= 0x20 && s[i] < utf8.RuneSelf && s[i] != '"' && s[i] != '\\' {
			i++
		}
		buf = append(buf, s[segStart:i]...)
	}
	*bp = buf
	putTimelineJSONBuf(bp)
	return "", false, i, false
}

func parseJSONInt64Value(s string, i int) (val int64, isNull bool, next int, ok bool) {
	if i >= len(s) {
		return 0, false, i, false
	}
	if s[i] == 'n' {
		if i+4 <= len(s) && s[i:i+4] == "null" {
			return 0, true, i + 4, true
		}
		return 0, false, i, false
	}
	start := i
	if s[i] == '-' {
		i++
		if i >= len(s) {
			return 0, false, start, false
		}
	}
	if s[i] == '0' {
		i++
		if i < len(s) && s[i] >= '0' && s[i] <= '9' {
			return 0, false, start, false
		}
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return 0, false, start, false
	}
	if i < len(s) && (s[i] == '.' || s[i] == 'e' || s[i] == 'E') {
		return 0, false, start, false
	}
	v, err := strconv.ParseInt(s[start:i], 10, 64)
	if err != nil {
		return 0, false, start, false
	}
	return v, false, i, true
}

func parseJSONBoolValue(s string, i int) (val bool, isNull bool, next int, ok bool) {
	if i+4 <= len(s) && s[i:i+4] == "true" {
		return true, false, i + 4, true
	}
	if i+5 <= len(s) && s[i:i+5] == "false" {
		return false, false, i + 5, true
	}
	if i+4 <= len(s) && s[i:i+4] == "null" {
		return false, true, i + 4, true
	}
	return false, false, i, false
}

func parseToolCallDetailFast(s string, i int, d *protocol.ToolCallDetail, slab *detailSlab) (int, bool) {
	if i >= len(s) || s[i] != '{' {
		return i, false
	}
	i = skipJSONWS(s, i+1)
	if i < len(s) && s[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := parseJSONKey(s, i)
		if !ok {
			return i, false
		}
		i = skipJSONWS(s, next)
		if i >= len(s) || s[i] != ':' {
			return i, false
		}
		i = skipJSONWS(s, i+1)
		switch key {
		case "type":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.Type = internToolDetailType(v)
			}
			i = n
		case "command":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.Command = v
			}
			i = n
		case "cwd":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.Cwd = v
			}
			i = n
		case "exitCode":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return i, false
			}
			if isNull {
				d.ExitCode = nil
			} else {
				iv := int(v)
				if int64(iv) != v {
					return i, false
				}
				if slab != nil {
					d.ExitCode = slab.allocInt(iv)
				} else {
					d.ExitCode = &iv
				}
			}
			i = n
		case "output":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.Output = v
			}
			i = n
		case "filePath":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.FilePath = v
			}
			i = n
		case "oldString":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.OldString = v
			}
			i = n
		case "newString":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.NewString = v
			}
			i = n
		case "content":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.Content = v
			}
			i = n
		case "query":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.Query = v
			}
			i = n
		case "url":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.URL = v
			}
			i = n
		case "subAgentId":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.SubAgentID = v
			}
			i = n
		case "description":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return i, false
			}
			if !isNull {
				d.Description = v
			}
			i = n
		case "rawInput":
			if i+4 <= len(s) && s[i:i+4] == "null" {
				d.RawInput = nil
				i += 4
			} else {
				return i, false
			}
		default:
			return i, false
		}
		i = skipJSONWS(s, i)
		if i >= len(s) {
			return i, false
		}
		if s[i] == ',' {
			i = skipJSONWS(s, i+1)
			continue
		}
		if s[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
}

// detailSlab amortizes *protocol.ToolCallDetail, *int (ExitCode), and unescaped string
// allocations across rows scanned in a page. Byte chunks are append-only and never pooled
// or mutated once sliced into strings.
type detailSlab struct {
	chunk    []protocol.ToolCallDetail
	idx      int
	intChunk []int
	intIdx   int
	strChunk []byte
	strOff   int
}

func (sl *detailSlab) alloc() *protocol.ToolCallDetail {
	if sl.idx >= len(sl.chunk) {
		sl.chunk = make([]protocol.ToolCallDetail, 32)
		sl.idx = 0
	}
	d := &sl.chunk[sl.idx]
	sl.idx++
	return d
}

func (sl *detailSlab) allocInt(v int) *int {
	if sl.intIdx >= len(sl.intChunk) {
		sl.intChunk = make([]int, 32)
		sl.intIdx = 0
	}
	p := &sl.intChunk[sl.intIdx]
	*p = v
	sl.intIdx++
	return p
}

func (sl *detailSlab) allocString(b []byte) string {
	n := len(b)
	if n == 0 {
		return ""
	}
	if len(sl.strChunk)-sl.strOff < n {
		chunkSize := 8 * 1024
		if n > chunkSize {
			chunkSize = n
		}
		sl.strChunk = make([]byte, chunkSize)
		sl.strOff = 0
	}
	off := sl.strOff
	copy(sl.strChunk[off:off+n], b)
	sl.strOff = off + n
	return unsafe.String(&sl.strChunk[off], n)
}

func internToolName(s string) string {
	switch s {
	case "Read":
		return "Read"
	case "Edit":
		return "Edit"
	case "Write":
		return "Write"
	case "Bash":
		return "Bash"
	case "Glob":
		return "Glob"
	case "Grep":
		return "Grep"
	case "Search":
		return "Search"
	case "WebFetch":
		return "WebFetch"
	case "WebSearch":
		return "WebSearch"
	case "Task":
		return "Task"
	case "TodoWrite":
		return "TodoWrite"
	default:
		return s
	}
}

func unmarshalTimelineItemFast(data string, dst *protocol.TimelineItem, slab *detailSlab) error {
	if parseTimelineItemFast(data, dst, slab) {
		return nil
	}
	*dst = protocol.TimelineItem{}
	return json.Unmarshal(stringBytes(data), dst)
}

func parseTimelineItemFast(s string, dst *protocol.TimelineItem, slab *detailSlab) bool {
	i := skipJSONWS(s, 0)
	if i >= len(s) || s[i] != '{' {
		return false
	}
	i = skipJSONWS(s, i+1)
	if i < len(s) && s[i] == '}' {
		return skipJSONWS(s, i+1) == len(s)
	}
	for {
		key, next, ok := parseJSONKey(s, i)
		if !ok {
			return false
		}
		i = skipJSONWS(s, next)
		if i >= len(s) || s[i] != ':' {
			return false
		}
		i = skipJSONWS(s, i+1)
		switch key {
		case "type":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Type = internTimelineItemType(v)
			}
			i = n
		case "id":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ID = v
			}
			i = n
		case "turnId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.TurnID = v
			}
			i = n
		case "providerMessageId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ProviderMessageID = v
			}
			i = n
		case "text":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return false
			}
			if !isNull {
				dst.Text = v
			}
			i = n
		case "callId":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return false
			}
			if !isNull {
				dst.CallID = v
			}
			i = n
		case "toolName":
			v, isNull, n, ok := parseJSONStringValueSlab(s, i, slab)
			if !ok {
				return false
			}
			if !isNull {
				dst.ToolName = internToolName(v)
			}
			i = n
		case "toolStatus":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ToolStatus = internToolCallStatus(v)
			}
			i = n
		case "detail":
			if i+4 <= len(s) && s[i:i+4] == "null" {
				dst.Detail = nil
				i += 4
			} else {
				var d *protocol.ToolCallDetail
				if dst.Detail != nil {
					d = dst.Detail
				} else if slab != nil {
					d = slab.alloc()
				} else {
					d = new(protocol.ToolCallDetail)
				}
				n, ok := parseToolCallDetailFast(s, i, d, slab)
				if !ok {
					return false
				}
				dst.Detail = d
				i = n
			}
		case "errorCode":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ErrorCode = v
			}
			i = n
		case "severity":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Severity = v
			}
			i = n
		case "fromProvider":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.FromProvider = v
			}
			i = n
		case "toProvider":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ToProvider = v
			}
			i = n
		case "checkpointRef":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.CheckpointRef = v
			}
			i = n
		case "endCheckpointRef":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.EndCheckpointRef = v
			}
			i = n
		case "turnDurationMs":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.TurnDurationMs = v
			}
			i = n
		case "turnModel":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.TurnModel = v
			}
			i = n
		case "streaming":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Streaming = v
			}
			i = n
		case "pluginId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.PluginID = v
			}
			i = n
		case "title":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Title = v
			}
			i = n
		case "visualId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.VisualID = v
			}
			i = n
		case "visualHeight":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				iv := int(v)
				if int64(iv) != v {
					return false
				}
				dst.VisualHeight = iv
			}
			i = n
		case "interrupted":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Interrupted = v
			}
			i = n
		default:
			return false
		}
		i = skipJSONWS(s, i)
		if i >= len(s) {
			return false
		}
		if s[i] == ',' {
			i = skipJSONWS(s, i+1)
			continue
		}
		if s[i] == '}' {
			return skipJSONWS(s, i+1) == len(s)
		}
		return false
	}
}
