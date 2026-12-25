package client

import (
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type packedTimelineRow struct {
	row protocol.TimelineRow
	buf [256]byte
}

type strArena struct {
	buf []byte
	off int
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

type rawTimelineItem struct {
	typ               []byte
	id                []byte
	turnID            []byte
	providerMessageID []byte
	text              []byte
	callID            []byte
	toolName          []byte
	toolStatus        []byte
	errorCode         []byte
}

type rawTimelineRow struct {
	present   bool
	sessionID []byte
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
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.id = val
			i = vnext
		case "turnId":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.turnID = val
			i = vnext
		case "providerMessageId":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.providerMessageID = val
			i = vnext
		case "text":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.text = val
			i = vnext
		case "callId":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.callID = val
			i = vnext
		case "toolName":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toolName = val
			i = vnext
		case "toolStatus":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toolStatus = val
			i = vnext
		case "errorCode":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.errorCode = val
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
			val, vnext, vok := scanPlainJSONString(data, i)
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
			if i+4 <= len(data) && string(data[i:i+4]) == "true" {
				row.retired = true
				i += 4
			} else if i+5 <= len(data) && string(data[i:i+5]) == "false" {
				row.retired = false
				i += 5
			} else {
				return i, false
			}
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
// Returns false (resetting *ev) on escaped strings or nested optional objects so the caller falls back to json.Unmarshal.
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
		sessionIDRaw  []byte
		turnIDRaw     []byte
		deltaRaw      []byte
		errRaw        []byte
		reasonRaw     []byte
		subagentIDRaw []byte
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
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			sessionIDRaw = val
			i = vnext
		case "turnId":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			turnIDRaw = val
			i = vnext
		case "delta":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			deltaRaw = val
			i = vnext
		case "error":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			errRaw = val
			i = vnext
		case "reason":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			reasonRaw = val
			i = vnext
		case "subagentId":
			val, vnext, vok := scanPlainJSONString(data, i)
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

	totalStr := len(sessionIDRaw) + len(turnIDRaw) + len(deltaRaw) + len(errRaw) + len(reasonRaw) + len(subagentIDRaw)
	if row.present {
		totalStr += len(row.sessionID) + len(row.item.id) + len(row.item.turnID) +
			len(row.item.providerMessageID) + len(row.item.text) + len(row.item.callID) +
			len(row.item.toolName) + len(row.item.toolStatus) + len(row.item.errorCode)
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
	ev.SessionID = arena.copy(sessionIDRaw)
	ev.TurnID = arena.copy(turnIDRaw)
	ev.Delta = arena.copy(deltaRaw)
	ev.Error = arena.copy(errRaw)
	ev.Reason = arena.copy(reasonRaw)
	ev.SubagentID = arena.copy(subagentIDRaw)
	ev.Timestamp = ts
	if row.present {
		ev.Row.SessionID = arena.copy(row.sessionID)
		ev.Row.Epoch = row.epoch
		ev.Row.Sequence = row.sequence
		ev.Row.Retired = row.retired
		ev.Row.Timestamp = row.timestamp
		ev.Row.Item.Type = internTimelineItemType(row.item.typ)
		ev.Row.Item.ID = arena.copy(row.item.id)
		ev.Row.Item.TurnID = arena.copy(row.item.turnID)
		ev.Row.Item.ProviderMessageID = arena.copy(row.item.providerMessageID)
		ev.Row.Item.Text = arena.copy(row.item.text)
		ev.Row.Item.CallID = arena.copy(row.item.callID)
		ev.Row.Item.ToolName = arena.copy(row.item.toolName)
		ev.Row.Item.ToolStatus = protocol.ToolCallStatus(arena.copy(row.item.toolStatus))
		ev.Row.Item.ErrorCode = arena.copy(row.item.errorCode)
	}
	return true
}
