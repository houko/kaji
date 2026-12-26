package client

import (
	"bytes"
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type packedTimelineRow struct {
	row protocol.TimelineRow
	buf [512]byte
}

type strArena struct {
	buf []byte
	off int
}

type rawJSONStr struct {
	raw     []byte
	escaped bool
}

func (a *strArena) copy(src []byte) string {
	if len(src) == 0 {
		return ""
	}
	if a.off+len(src) <= len(a.buf) {
		dst := a.buf[a.off : a.off+len(src)]
		copy(dst, src)
		a.off += len(src)
		return unsafe.String(&dst[0], len(src))
	}
	return string(src)
}

func (a *strArena) copyJSON(s rawJSONStr) string {
	if len(s.raw) == 0 {
		return ""
	}
	if !s.escaped {
		return a.copy(s.raw)
	}
	var dst []byte
	inArena := a.off+len(s.raw) <= len(a.buf)
	if inArena {
		dst = a.buf[a.off : a.off+len(s.raw)]
	} else {
		dst = make([]byte, len(s.raw))
	}
	w := 0
	src := s.raw
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c != '\\' {
			dst[w] = c
			w++
			continue
		}
		i++
		switch src[i] {
		case '"', '\\', '/':
			dst[w] = src[i]
		case 'b':
			dst[w] = '\b'
		case 'f':
			dst[w] = '\f'
		case 'n':
			dst[w] = '\n'
		case 'r':
			dst[w] = '\r'
		case 't':
			dst[w] = '\t'
		}
		w++
	}
	if inArena {
		a.off += w
	}
	if w == 0 {
		return ""
	}
	return unsafe.String(&dst[0], w)
}

// scanFastJSONString scans a JSON string starting at b[i] == '"', handling both plain strings
// and strings containing basic single-character escapes (\", \\, \/, \b, \f, \n, \r, \t).
// Falls back (ok=false) on \uXXXX escapes, control bytes, or syntax errors.
func scanFastJSONString(b []byte, i int) (rawJSONStr, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return rawJSONStr{}, i, false
	}
	i++
	start := i
	escaped := false
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return rawJSONStr{raw: b[start:i], escaped: escaped}, i + 1, true
		}
		if c == '\\' {
			if i+1 >= len(b) {
				return rawJSONStr{}, i, false
			}
			switch b[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				escaped = true
				i += 2
				continue
			default:
				return rawJSONStr{}, i, false
			}
		}
		if c < 0x20 {
			return rawJSONStr{}, i, false
		}
		i++
	}
	return rawJSONStr{}, i, false
}

func scanFastBool(b []byte, i int) (bool, int, bool) {
	if i+4 <= len(b) && string(b[i:i+4]) == "true" {
		return true, i + 4, true
	}
	if i+5 <= len(b) && string(b[i:i+5]) == "false" {
		return false, i + 5, true
	}
	return false, i, false
}

func parseFastInt64(b []byte, i int) (int64, int, bool) {
	if i >= len(b) {
		return 0, i, false
	}
	neg := false
	if b[i] == '-' {
		neg = true
		i++
		if i >= len(b) {
			return 0, i, false
		}
	}
	start := i
	var u uint64
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		d := uint64(b[i] - '0')
		if u > (1<<63-1)/10 {
			return 0, i, false
		}
		u = u*10 + d
		i++
	}
	if i == start {
		return 0, i, false
	}
	if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
		return 0, i, false
	}
	if neg {
		return -int64(u), i, true
	}
	return int64(u), i, true
}

func parse2Digits(b []byte) (int, bool) {
	d0, d1 := b[0]-'0', b[1]-'0'
	if d0 > 9 || d1 > 9 {
		return 0, false
	}
	return int(d0)*10 + int(d1), true
}

func parse4Digits(b []byte) (int, bool) {
	hi, ok1 := parse2Digits(b[0:2])
	lo, ok2 := parse2Digits(b[2:4])
	if !ok1 || !ok2 {
		return 0, false
	}
	return hi*100 + lo, true
}

// parseFastRFC3339UTC parses "YYYY-MM-DDTHH:MM:SS[.frac]Z" with zero allocations.
func parseFastRFC3339UTC(b []byte) (time.Time, bool) {
	n := len(b)
	if n < 20 || b[4] != '-' || b[7] != '-' || b[10] != 'T' || b[13] != ':' || b[16] != ':' || b[n-1] != 'Z' {
		return time.Time{}, false
	}
	year, ok1 := parse4Digits(b[0:4])
	month, ok2 := parse2Digits(b[5:7])
	day, ok3 := parse2Digits(b[8:10])
	hour, ok4 := parse2Digits(b[11:13])
	min, ok5 := parse2Digits(b[14:16])
	sec, ok6 := parse2Digits(b[17:19])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 ||
		month < 1 || month > 12 || day < 1 || day > 31 ||
		hour > 23 || min > 59 || sec > 59 {
		return time.Time{}, false
	}
	nsec := 0
	if n > 20 {
		if b[19] != '.' || n == 21 {
			return time.Time{}, false
		}
		frac := b[20 : n-1]
		if len(frac) > 9 {
			return time.Time{}, false
		}
		mult := 100000000
		for _, c := range frac {
			if c < '0' || c > '9' {
				return time.Time{}, false
			}
			nsec += int(c-'0') * mult
			mult /= 10
		}
	}
	t := time.Date(year, time.Month(month), day, hour, min, sec, nsec, time.UTC)
	if t.Day() != day || int(t.Month()) != month {
		return time.Time{}, false
	}
	return t, true
}

func internStreamEventType(b []byte) protocol.SessionStreamEventType {
	switch string(b) {
	case string(protocol.StreamTimeline):
		return protocol.StreamTimeline
	case string(protocol.StreamThreadStarted):
		return protocol.StreamThreadStarted
	case string(protocol.StreamTurnStarted):
		return protocol.StreamTurnStarted
	case string(protocol.StreamTurnCompleted):
		return protocol.StreamTurnCompleted
	case string(protocol.StreamTurnFailed):
		return protocol.StreamTurnFailed
	case string(protocol.StreamTurnCanceled):
		return protocol.StreamTurnCanceled
	default:
		return protocol.SessionStreamEventType(b)
	}
}

func internTimelineItemType(b []byte) protocol.TimelineItemType {
	switch string(b) {
	case string(protocol.TimelineAssistantMessage):
		return protocol.TimelineAssistantMessage
	case string(protocol.TimelineUserMessage):
		return protocol.TimelineUserMessage
	case string(protocol.TimelineReasoning):
		return protocol.TimelineReasoning
	case string(protocol.TimelineToolCall):
		return protocol.TimelineToolCall
	default:
		return protocol.TimelineItemType(b)
	}
}

func internToolCallStatus(b []byte) (protocol.ToolCallStatus, bool) {
	switch string(b) {
	case string(protocol.ToolCallRunning):
		return protocol.ToolCallRunning, true
	case string(protocol.ToolCallWaiting):
		return protocol.ToolCallWaiting, true
	case string(protocol.ToolCallCompleted):
		return protocol.ToolCallCompleted, true
	case string(protocol.ToolCallFailed):
		return protocol.ToolCallFailed, true
	case string(protocol.ToolCallCanceled):
		return protocol.ToolCallCanceled, true
	default:
		return "", false
	}
}

func internSeverity(b []byte) (string, bool) {
	switch string(b) {
	case "info":
		return "info", true
	case "warning":
		return "warning", true
	case "error":
		return "error", true
	default:
		return "", false
	}
}

func internInterrupted(b []byte) (string, bool) {
	switch string(b) {
	case protocol.TurnInterruptedStopped:
		return protocol.TurnInterruptedStopped, true
	case protocol.TurnInterruptedDaemonExit:
		return protocol.TurnInterruptedDaemonExit, true
	default:
		return "", false
	}
}

type rawTimelineItem struct {
	typ               []byte
	id                rawJSONStr
	turnID            rawJSONStr
	providerMessageID rawJSONStr
	text              rawJSONStr
	callID            rawJSONStr
	toolName          rawJSONStr
	toolStatus        rawJSONStr
	errorCode         rawJSONStr
	severity          rawJSONStr
	fromProvider      rawJSONStr
	toProvider        rawJSONStr
	checkpointRef     rawJSONStr
	endCheckpointRef  rawJSONStr
	turnDurationMs    int64
	turnModel         rawJSONStr
	streaming         bool
	pluginID          rawJSONStr
	title             rawJSONStr
	visualID          rawJSONStr
	visualHeight      int
	interrupted       rawJSONStr
}

type rawTimelineRow struct {
	present   bool
	sessionID rawJSONStr
	epoch     int
	sequence  int64
	retired   bool
	timestamp time.Time
	item      rawTimelineItem
}

func scanFastTimelineItem(data []byte, i int, item *rawTimelineItem) (int, bool) {
	if i >= len(data) || data[i] != '{' {
		return i, false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return i, false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return i, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "type":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.typ = val
			i = vnext
		case "id":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.id = val
			i = vnext
		case "turnId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.turnID = val
			i = vnext
		case "providerMessageId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.providerMessageID = val
			i = vnext
		case "text":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.text = val
			i = vnext
		case "callId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.callID = val
			i = vnext
		case "toolName":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toolName = val
			i = vnext
		case "toolStatus":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toolStatus = val
			i = vnext
		case "errorCode":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.errorCode = val
			i = vnext
		case "severity":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.severity = val
			i = vnext
		case "fromProvider":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.fromProvider = val
			i = vnext
		case "toProvider":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toProvider = val
			i = vnext
		case "checkpointRef":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.checkpointRef = val
			i = vnext
		case "endCheckpointRef":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.endCheckpointRef = val
			i = vnext
		case "turnDurationMs":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			item.turnDurationMs = v
			i = vnext
		case "turnModel":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.turnModel = val
			i = vnext
		case "streaming":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return i, false
			}
			item.streaming = v
			i = vnext
		case "pluginId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.pluginID = val
			i = vnext
		case "title":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.title = val
			i = vnext
		case "visualId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.visualID = val
			i = vnext
		case "visualHeight":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			item.visualHeight = int(v)
			i = vnext
		case "interrupted":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.interrupted = val
			i = vnext
		default:
			// Complex nested fields (detail, attachments, todos, stall, limit, etc.) fall back to encoding/json.
			return i, false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return i, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
}

func scanFastTimelineRow(data []byte, i int, row *rawTimelineRow) (int, bool) {
	if i+4 <= len(data) && string(data[i:i+4]) == "null" {
		*row = rawTimelineRow{}
		return i + 4, true
	}
	if i >= len(data) || data[i] != '{' {
		return i, false
	}
	*row = rawTimelineRow{present: true}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return i, false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return i, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "sessionId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			row.sessionID = val
			i = vnext
		case "epoch":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			row.epoch = int(v)
			i = vnext
		case "sequence":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			row.sequence = v
			i = vnext
		case "retired":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return i, false
			}
			row.retired = v
			i = vnext
		case "timestamp":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			t, tok := parseFastRFC3339UTC(val)
			if !tok {
				return i, false
			}
			row.timestamp = t
			i = vnext
		case "item":
			vnext, vok := scanFastTimelineItem(data, i, &row.item)
			if !vok {
				return i, false
			}
			i = vnext
		default:
			return i, false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return i, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
}

// parseFastStreamEvent decodes common SessionStreamEvent JSON payloads without reflection,
// packing all string copies together with TimelineRow into a single heap allocation on the common path.
// Returns false (resetting *ev) on \uXXXX escapes or nested optional objects so the caller falls back to json.Unmarshal.
func parseFastStreamEvent(data []byte, ev *protocol.SessionStreamEvent) bool {
	*ev = protocol.SessionStreamEvent{}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	var (
		typRaw        []byte
		sessionIDRaw  rawJSONStr
		turnIDRaw     rawJSONStr
		deltaRaw      rawJSONStr
		errRaw        rawJSONStr
		reasonRaw     rawJSONStr
		subagentIDRaw rawJSONStr
		ts            time.Time
		row           rawTimelineRow
	)
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "type":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			typRaw = val
			i = vnext
		case "sessionId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			sessionIDRaw = val
			i = vnext
		case "turnId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			turnIDRaw = val
			i = vnext
		case "delta":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			deltaRaw = val
			i = vnext
		case "error":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			errRaw = val
			i = vnext
		case "reason":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			reasonRaw = val
			i = vnext
		case "subagentId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			subagentIDRaw = val
			i = vnext
		case "timestamp":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			t, tok := parseFastRFC3339UTC(val)
			if !tok {
				return false
			}
			ts = t
			i = vnext
		case "row":
			vnext, vok := scanFastTimelineRow(data, i, &row)
			if !vok {
				return false
			}
			i = vnext
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			break
		}
		return false
	}

	var (
		toolStatusInterned  protocol.ToolCallStatus
		hasToolStatusIntern bool
		severityInterned    string
		hasSeverityIntern   bool
		interruptInterned   string
		hasInterruptIntern  bool
		sameRowSessionID    bool
		sameRowTurnID       bool
	)
	totalStr := len(sessionIDRaw.raw) + len(turnIDRaw.raw) + len(deltaRaw.raw) + len(errRaw.raw) + len(reasonRaw.raw) + len(subagentIDRaw.raw)
	if row.present {
		sameRowSessionID = !sessionIDRaw.escaped && !row.sessionID.escaped && len(row.sessionID.raw) > 0 && bytes.Equal(row.sessionID.raw, sessionIDRaw.raw)
		sameRowTurnID = !turnIDRaw.escaped && !row.item.turnID.escaped && len(row.item.turnID.raw) > 0 && bytes.Equal(row.item.turnID.raw, turnIDRaw.raw)
		if !sameRowSessionID {
			totalStr += len(row.sessionID.raw)
		}
		if !sameRowTurnID {
			totalStr += len(row.item.turnID.raw)
		}
		totalStr += len(row.item.id.raw) +
			len(row.item.providerMessageID.raw) + len(row.item.text.raw) + len(row.item.callID.raw) +
			len(row.item.toolName.raw) + len(row.item.errorCode.raw) +
			len(row.item.fromProvider.raw) + len(row.item.toProvider.raw) +
			len(row.item.checkpointRef.raw) + len(row.item.endCheckpointRef.raw) +
			len(row.item.turnModel.raw) + len(row.item.pluginID.raw) +
			len(row.item.title.raw) + len(row.item.visualID.raw)
		if len(row.item.toolStatus.raw) > 0 {
			if !row.item.toolStatus.escaped {
				toolStatusInterned, hasToolStatusIntern = internToolCallStatus(row.item.toolStatus.raw)
			}
			if !hasToolStatusIntern {
				totalStr += len(row.item.toolStatus.raw)
			}
		}
		if len(row.item.severity.raw) > 0 {
			if !row.item.severity.escaped {
				severityInterned, hasSeverityIntern = internSeverity(row.item.severity.raw)
			}
			if !hasSeverityIntern {
				totalStr += len(row.item.severity.raw)
			}
		}
		if len(row.item.interrupted.raw) > 0 {
			if !row.item.interrupted.escaped {
				interruptInterned, hasInterruptIntern = internInterrupted(row.item.interrupted.raw)
			}
			if !hasInterruptIntern {
				totalStr += len(row.item.interrupted.raw)
			}
		}
	}

	var arena strArena
	if row.present {
		if totalStr <= len(packedTimelineRow{}.buf) {
			p := new(packedTimelineRow)
			arena.buf = p.buf[:]
			ev.Row = &p.row
		} else {
			ev.Row = new(protocol.TimelineRow)
			arena.buf = make([]byte, totalStr)
		}
	} else if totalStr > 0 {
		arena.buf = make([]byte, totalStr)
	}

	ev.Type = internStreamEventType(typRaw)
	ev.SessionID = arena.copyJSON(sessionIDRaw)
	ev.TurnID = arena.copyJSON(turnIDRaw)
	ev.Delta = arena.copyJSON(deltaRaw)
	ev.Error = arena.copyJSON(errRaw)
	ev.Reason = arena.copyJSON(reasonRaw)
	ev.SubagentID = arena.copyJSON(subagentIDRaw)
	ev.Timestamp = ts
	if row.present {
		if sameRowSessionID {
			ev.Row.SessionID = ev.SessionID
		} else {
			ev.Row.SessionID = arena.copyJSON(row.sessionID)
		}
		ev.Row.Epoch = row.epoch
		ev.Row.Sequence = row.sequence
		ev.Row.Retired = row.retired
		ev.Row.Timestamp = row.timestamp
		ev.Row.Item.Type = internTimelineItemType(row.item.typ)
		ev.Row.Item.ID = arena.copyJSON(row.item.id)
		if sameRowTurnID {
			ev.Row.Item.TurnID = ev.TurnID
		} else {
			ev.Row.Item.TurnID = arena.copyJSON(row.item.turnID)
		}
		ev.Row.Item.ProviderMessageID = arena.copyJSON(row.item.providerMessageID)
		ev.Row.Item.Text = arena.copyJSON(row.item.text)
		ev.Row.Item.CallID = arena.copyJSON(row.item.callID)
		ev.Row.Item.ToolName = arena.copyJSON(row.item.toolName)
		if hasToolStatusIntern {
			ev.Row.Item.ToolStatus = toolStatusInterned
		} else {
			ev.Row.Item.ToolStatus = protocol.ToolCallStatus(arena.copyJSON(row.item.toolStatus))
		}
		ev.Row.Item.ErrorCode = arena.copyJSON(row.item.errorCode)
		if hasSeverityIntern {
			ev.Row.Item.Severity = severityInterned
		} else {
			ev.Row.Item.Severity = arena.copyJSON(row.item.severity)
		}
		ev.Row.Item.FromProvider = arena.copyJSON(row.item.fromProvider)
		ev.Row.Item.ToProvider = arena.copyJSON(row.item.toProvider)
		ev.Row.Item.CheckpointRef = arena.copyJSON(row.item.checkpointRef)
		ev.Row.Item.EndCheckpointRef = arena.copyJSON(row.item.endCheckpointRef)
		ev.Row.Item.TurnDurationMs = row.item.turnDurationMs
		ev.Row.Item.TurnModel = arena.copyJSON(row.item.turnModel)
		ev.Row.Item.Streaming = row.item.streaming
		ev.Row.Item.PluginID = arena.copyJSON(row.item.pluginID)
		ev.Row.Item.Title = arena.copyJSON(row.item.title)
		ev.Row.Item.VisualID = arena.copyJSON(row.item.visualID)
		ev.Row.Item.VisualHeight = row.item.visualHeight
		if hasInterruptIntern {
			ev.Row.Item.Interrupted = interruptInterned
		} else {
			ev.Row.Item.Interrupted = arena.copyJSON(row.item.interrupted)
		}
	}
	return true
}
