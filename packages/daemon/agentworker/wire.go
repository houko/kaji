//go:build !js

// Package agentworker runs a session's provider session in a detached process, so a turn outlives the daemon that started it.
//
// The worker (Run) hosts the provider adapter itself and records what it reports as a log of events. The daemon side (Host) starts workers, applies their events to the agent and tells them once a turn's outcome is stored. Everything a worker has not been told to forget stays in its log, so a daemon that connects later receives it from the start.
package agentworker

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireVersion is the version of the messages between a daemon and its workers. A worker of another version is told to exit.
const wireVersion = 3

// Requests the daemon sends.
const (
	methodAttach     = "attach"
	methodStart      = "turn.start"
	methodCancel     = "turn.cancel"
	methodSettle     = "turn.settle"
	methodSteer      = "turn.steer"
	methodAnswer     = "answer"
	methodAck        = "ack"
	methodStop       = "background.stop"
	methodClose      = "session.close"
	methodExit       = "exit"
	methodEvents     = "events" // worker to daemon
	codeShuttingDown = -32001
)

type entryKind uint8

const (
	kindInvalid entryKind = iota
	// Turn events; they stay in the log until the turn is settled.
	kindBegin // the harness started a turn on its own; waits for an answer
	kindReasoning
	kindAssistant
	kindToolStart
	kindToolEnd
	kindTodos
	kindNotice
	kindUsage
	kindObserved
	kindInfo
	kindCommands
	kindDone
	// Prompts; they stay in the log until they are answered. An ask without a turn belongs to work that outlived its turn.
	kindPermission
	kindQuestion
	kindAskCancel
	// Agent-scoped events; they stay in the log until the daemon acknowledges them.
	kindBackground
	kindSubagent
	kindHarness
	// kindReplayed follows everything that happened before a daemon attached.
	kindReplayed
)

var entryKindNames = [...]string{
	kindBegin:      "begin",
	kindReasoning:  "reasoning",
	kindAssistant:  "assistant",
	kindToolStart:  "toolStart",
	kindToolEnd:    "toolUpdate",
	kindTodos:      "todos",
	kindNotice:     "notice",
	kindUsage:      "usage",
	kindObserved:   "usageObserved",
	kindInfo:       "sessionInfo",
	kindCommands:   "commands",
	kindDone:       "done",
	kindPermission: "permission",
	kindQuestion:   "question",
	kindAskCancel:  "askCancel",
	kindBackground: "background",
	kindSubagent:   "subagent",
	kindHarness:    "harness",
	kindReplayed:   "replayed",
}

func (k entryKind) wireString() string {
	if int(k) < len(entryKindNames) {
		return entryKindNames[k]
	}
	return ""
}

func parseEntryKind(s string) entryKind {
	switch s {
	case "begin":
		return kindBegin
	case "reasoning":
		return kindReasoning
	case "assistant":
		return kindAssistant
	case "toolStart":
		return kindToolStart
	case "toolUpdate":
		return kindToolEnd
	case "todos":
		return kindTodos
	case "notice":
		return kindNotice
	case "usage":
		return kindUsage
	case "usageObserved":
		return kindObserved
	case "sessionInfo":
		return kindInfo
	case "commands":
		return kindCommands
	case "done":
		return kindDone
	case "permission":
		return kindPermission
	case "question":
		return kindQuestion
	case "askCancel":
		return kindAskCancel
	case "background":
		return kindBackground
	case "subagent":
		return kindSubagent
	case "harness":
		return kindHarness
	case "replayed":
		return kindReplayed
	default:
		return kindInvalid
	}
}

// entry is one event of a worker's log. Hot streaming text fields live inline (56 bytes total)
// while tool and infrequent payload fields live behind extra *entryExtra.
type entry struct {
	Seq    uint64
	TurnID string
	Text   string
	extra  *entryExtra
	Kind   entryKind
}

type entryExtra struct {
	AskID      string
	Severity   string
	CallID     string
	Tool       string
	Status     protocol.ToolCallStatus
	Detail     *protocol.ToolCallDetail
	Todos      []protocol.TodoItem
	Usage      *protocol.SessionUsage
	Observed   *usage.Observation
	Info       *providers.SessionInfo
	Commands   []protocol.SlashCommand
	Result     *providers.TurnResult
	Err        *wireError
	Permission *protocol.SessionPermissionRequest
	Question   *protocol.SessionQuestionRequest
	Background []providers.BackgroundWorkInput
	Subagent   *providers.SubagentEvent
	Harness    []providers.HarnessProcess
}

type entryHotWire struct {
	Seq    uint64 `json:"seq"`
	Kind   string `json:"kind"`
	TurnID string `json:"turnId,omitempty"`
	Text   string `json:"text,omitempty"`
}

type entryFullWire struct {
	Seq        uint64                             `json:"seq"`
	Kind       string                             `json:"kind"`
	TurnID     string                             `json:"turnId,omitempty"`
	AskID      string                             `json:"askId,omitempty"`
	Text       string                             `json:"text,omitempty"`
	Severity   string                             `json:"severity,omitempty"`
	CallID     string                             `json:"callId,omitempty"`
	Tool       string                             `json:"tool,omitempty"`
	Status     protocol.ToolCallStatus            `json:"status,omitempty"`
	Detail     *protocol.ToolCallDetail           `json:"detail,omitempty"`
	Todos      []protocol.TodoItem                `json:"todos,omitempty"`
	Usage      *protocol.SessionUsage             `json:"usage,omitempty"`
	Observed   *usage.Observation                 `json:"observed,omitempty"`
	Info       *providers.SessionInfo             `json:"info,omitempty"`
	Commands   []protocol.SlashCommand            `json:"commands,omitempty"`
	Result     *providers.TurnResult              `json:"result,omitempty"`
	Err        *wireError                         `json:"err,omitempty"`
	Permission *protocol.SessionPermissionRequest `json:"permission,omitempty"`
	Question   *protocol.SessionQuestionRequest   `json:"question,omitempty"`
	Background []providers.BackgroundWorkInput    `json:"background,omitempty"`
	Subagent   *providers.SubagentEvent           `json:"subagent,omitempty"`
	Harness    []providers.HarnessProcess         `json:"harness,omitempty"`
}

const hexDigits = "0123456789abcdef"

// appendJSONString appends s as a JSON string literal matching encoding/json escaping rules.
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
			dst = append(dst, "\ufffd"...)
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

func hotEntryJSONCap(e *entry) int {
	kind := e.Kind.wireString()
	// Fixed JSON keys + punctuation for seq/kind/turnId/text is ~48 bytes plus headroom for escapes.
	return 64 + len(kind) + len(e.TurnID) + len(e.Text) + len(e.Text)/8
}

func appendHotEntryJSON(buf []byte, e *entry) []byte {
	buf = append(buf, `{"seq":`...)
	buf = strconv.AppendUint(buf, e.Seq, 10)
	buf = append(buf, `,"kind":"`...)
	buf = append(buf, e.Kind.wireString()...)
	buf = append(buf, '"')
	if e.TurnID != "" {
		buf = append(buf, `,"turnId":`...)
		buf = appendJSONString(buf, e.TurnID)
	}
	if e.Text != "" {
		buf = append(buf, `,"text":`...)
		buf = appendJSONString(buf, e.Text)
	}
	return append(buf, '}')
}

func (e entry) MarshalJSON() ([]byte, error) {
	if e.extra == nil {
		buf := make([]byte, 0, hotEntryJSONCap(&e))
		return appendHotEntryJSON(buf, &e), nil
	}
	x := e.extra
	return json.Marshal(entryFullWire{
		Seq:        e.Seq,
		Kind:       e.Kind.wireString(),
		TurnID:     e.TurnID,
		AskID:      x.AskID,
		Text:       e.Text,
		Severity:   x.Severity,
		CallID:     x.CallID,
		Tool:       x.Tool,
		Status:     x.Status,
		Detail:     x.Detail,
		Todos:      x.Todos,
		Usage:      x.Usage,
		Observed:   x.Observed,
		Info:       x.Info,
		Commands:   x.Commands,
		Result:     x.Result,
		Err:        x.Err,
		Permission: x.Permission,
		Question:   x.Question,
		Background: x.Background,
		Subagent:   x.Subagent,
		Harness:    x.Harness,
	})
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// readHotJSONString decodes a JSON string starting at b[i] == '"', supporting plain strings
// and common single-character escapes without reflection; returns ok=false on \u escapes or malformed input
// so the caller falls back to encoding/json.
func readHotJSONString(b []byte, i int) (s string, next int, ok bool) {
	if i >= len(b) || b[i] != '"' {
		return "", i, false
	}
	i++
	start := i
	hasEsc := false
	for i < len(b) {
		c := b[i]
		if c == '"' {
			if !hasEsc {
				if start == i {
					return "", i + 1, true
				}
				return string(b[start:i]), i + 1, true
			}
			break
		}
		if c == '\\' {
			hasEsc = true
			if i+1 >= len(b) {
				return "", i, false
			}
			switch b[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i += 2
				continue
			default:
				return "", i, false
			}
		}
		if c < 0x20 || c >= utf8.RuneSelf {
			if c < 0x20 {
				return "", i, false
			}
			r, sz := utf8.DecodeRune(b[i:])
			if r == utf8.RuneError && sz == 1 {
				return "", i, false
			}
			i += sz
			continue
		}
		i++
	}
	if i >= len(b) || b[i] != '"' {
		return "", i, false
	}
	end := i
	out := make([]byte, 0, end-start)
	for j := start; j < end; {
		if b[j] == '\\' {
			switch b[j+1] {
			case '"', '\\', '/':
				out = append(out, b[j+1])
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			}
			j += 2
			continue
		}
		out = append(out, b[j])
		j++
	}
	return unsafe.String(unsafe.SliceData(out), len(out)), end + 1, true
}

// unmarshalEntryHotFast decodes a hot streaming entry JSON object containing only seq/kind/turnId/text
// directly without reflection or allocating entryFullWire. Returns false for any extra field or complex escape.
func (e *entry) unmarshalEntryHotFast(data []byte) bool {
	i := skipJSONWS(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONWS(data, i+1)
	var seq uint64
	var kind entryKind
	var turnID, text string
	if i < len(data) && data[i] == '}' {
		i = skipJSONWS(data, i+1)
		if i != len(data) {
			return false
		}
		*e = entry{}
		return true
	}
	for {
		if i >= len(data) || data[i] != '"' {
			return false
		}
		i++
		kStart := i
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				return false
			}
			i++
		}
		if i >= len(data) {
			return false
		}
		key := unsafe.String(unsafe.SliceData(data[kStart:i]), i-kStart)
		i = skipJSONWS(data, i+1)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONWS(data, i+1)
		switch key {
		case "seq":
			nStart := i
			var val uint64
			for i < len(data) && data[i] >= '0' && data[i] <= '9' {
				d := uint64(data[i] - '0')
				if val > (1<<64-1-d)/10 {
					return false
				}
				val = val*10 + d
				i++
			}
			if i == nStart {
				return false
			}
			if i < len(data) && (data[i] == '.' || data[i] == 'e' || data[i] == 'E') {
				return false
			}
			seq = val
		case "kind":
			if i >= len(data) || data[i] != '"' {
				return false
			}
			i++
			vStart := i
			for i < len(data) && data[i] != '"' {
				if data[i] == '\\' || data[i] < 0x20 {
					return false
				}
				i++
			}
			if i >= len(data) {
				return false
			}
			kind = parseEntryKind(unsafe.String(unsafe.SliceData(data[vStart:i]), i-vStart))
			i++
		case "turnId":
			v, next, ok := readHotJSONString(data, i)
			if !ok {
				return false
			}
			turnID = v
			i = next
		case "text":
			v, next, ok := readHotJSONString(data, i)
			if !ok {
				return false
			}
			text = v
			i = next
		default:
			return false
		}
		i = skipJSONWS(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONWS(data, i+1)
			continue
		}
		if data[i] == '}' {
			i = skipJSONWS(data, i+1)
			if i != len(data) {
				return false
			}
			*e = entry{Seq: seq, Kind: kind, TurnID: turnID, Text: text}
			return true
		}
		return false
	}
}

func (e *entry) UnmarshalJSON(data []byte) error {
	if e.unmarshalEntryHotFast(data) {
		return nil
	}
	var w entryFullWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	e.Seq = w.Seq
	e.Kind = parseEntryKind(w.Kind)
	e.TurnID = w.TurnID
	e.Text = w.Text
	if w.AskID != "" || w.Severity != "" || w.CallID != "" || w.Tool != "" || w.Status != "" || w.Detail != nil ||
		len(w.Todos) > 0 || w.Usage != nil || w.Observed != nil || w.Info != nil ||
		len(w.Commands) > 0 || w.Result != nil || w.Err != nil || w.Permission != nil ||
		w.Question != nil || len(w.Background) > 0 || w.Subagent != nil || len(w.Harness) > 0 {
		e.extra = &entryExtra{
			AskID:      w.AskID,
			Severity:   w.Severity,
			CallID:     w.CallID,
			Tool:       w.Tool,
			Status:     w.Status,
			Detail:     w.Detail,
			Todos:      w.Todos,
			Usage:      w.Usage,
			Observed:   w.Observed,
			Info:       w.Info,
			Commands:   w.Commands,
			Result:     w.Result,
			Err:        w.Err,
			Permission: w.Permission,
			Question:   w.Question,
			Background: w.Background,
			Subagent:   w.Subagent,
			Harness:    w.Harness,
		}
	} else {
		e.extra = nil
	}
	return nil
}

// entryBatch encodes and decodes a slice of worker log entries over the daemon-worker wire
// in a single buffer pass, avoiding per-element encoding/json reflection and allocations on
// hot streaming text batches while preserving byte-for-byte JSON parity with []entry.
type entryBatch []entry

func (b entryBatch) MarshalJSON() ([]byte, error) {
	if b == nil {
		return []byte("null"), nil
	}
	if len(b) == 0 {
		return []byte("[]"), nil
	}
	est := 2 + len(b)
	for i := range b {
		if b[i].extra == nil {
			est += hotEntryJSONCap(&b[i])
		} else {
			est += 256
		}
	}
	buf := make([]byte, 0, est)
	buf = append(buf, '[')
	for i := range b {
		if i > 0 {
			buf = append(buf, ',')
		}
		if b[i].extra == nil {
			buf = appendHotEntryJSON(buf, &b[i])
			continue
		}
		raw, err := b[i].MarshalJSON()
		if err != nil {
			return nil, err
		}
		buf = append(buf, raw...)
	}
	buf = append(buf, ']')
	return buf, nil
}

// readHotJSONStringIntoSlab decodes a JSON string starting at data[i] == '"' into *slab,
// avoiding a separate heap allocation per string. When intern != nil and the decoded string
// matches *intern, it returns *intern without writing to *slab.
func readHotJSONStringIntoSlab(data []byte, i int, slab *[]byte, intern *string) (s string, next int, ok bool) {
	if i >= len(data) || data[i] != '"' {
		return "", i, false
	}
	i++
	start := i
	hasEsc := false
	for i < len(data) {
		c := data[i]
		if c == '"' {
			if !hasEsc {
				if start == i {
					return "", i + 1, true
				}
				raw := data[start:i]
				if intern != nil && *intern != "" && len(*intern) == len(raw) && string(raw) == *intern {
					return *intern, i + 1, true
				}
				off := len(*slab)
				*slab = append(*slab, raw...)
				v := unsafe.String(unsafe.SliceData((*slab)[off:]), len(raw))
				if intern != nil {
					*intern = v
				}
				return v, i + 1, true
			}
			break
		}
		if c == '\\' {
			hasEsc = true
			if i+1 >= len(data) {
				return "", i, false
			}
			switch data[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i += 2
				continue
			default:
				return "", i, false
			}
		}
		if c < 0x20 || c >= utf8.RuneSelf {
			if c < 0x20 {
				return "", i, false
			}
			r, sz := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && sz == 1 {
				return "", i, false
			}
			i += sz
			continue
		}
		i++
	}
	if i >= len(data) || data[i] != '"' {
		return "", i, false
	}
	end := i
	off := len(*slab)
	chunk := start
	for j := start; j < end; {
		if data[j] == '\\' {
			if chunk < j {
				*slab = append(*slab, data[chunk:j]...)
			}
			switch data[j+1] {
			case '"', '\\', '/':
				*slab = append(*slab, data[j+1])
			case 'b':
				*slab = append(*slab, '\b')
			case 'f':
				*slab = append(*slab, '\f')
			case 'n':
				*slab = append(*slab, '\n')
			case 'r':
				*slab = append(*slab, '\r')
			case 't':
				*slab = append(*slab, '\t')
			}
			j += 2
			chunk = j
			continue
		}
		j++
	}
	if chunk < end {
		*slab = append(*slab, data[chunk:end]...)
	}
	n := len(*slab) - off
	if n == 0 {
		return "", end + 1, true
	}
	v := unsafe.String(unsafe.SliceData((*slab)[off:]), n)
	if intern != nil {
		if *intern != "" && *intern == v {
			*slab = (*slab)[:off]
			return *intern, end + 1, true
		}
		*intern = v
	}
	return v, end + 1, true
}

func unmarshalHotEntryAt(data []byte, i int, slab *[]byte, lastTurnID *string) (entry, int, bool) {
	if i >= len(data) || data[i] != '{' {
		return entry{}, i, false
	}
	i = skipJSONWS(data, i+1)
	if i < len(data) && data[i] == '}' {
		return entry{}, i + 1, true
	}
	var seq uint64
	var kind entryKind
	var turnID, text string
	for {
		if i >= len(data) || data[i] != '"' {
			return entry{}, i, false
		}
		i++
		kStart := i
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				return entry{}, i, false
			}
			i++
		}
		if i >= len(data) {
			return entry{}, i, false
		}
		key := unsafe.String(unsafe.SliceData(data[kStart:i]), i-kStart)
		i = skipJSONWS(data, i+1)
		if i >= len(data) || data[i] != ':' {
			return entry{}, i, false
		}
		i = skipJSONWS(data, i+1)
		switch key {
		case "seq":
			nStart := i
			var val uint64
			for i < len(data) && data[i] >= '0' && data[i] <= '9' {
				d := uint64(data[i] - '0')
				if val > (1<<64-1-d)/10 {
					return entry{}, i, false
				}
				val = val*10 + d
				i++
			}
			if i == nStart {
				return entry{}, i, false
			}
			if i < len(data) && (data[i] == '.' || data[i] == 'e' || data[i] == 'E') {
				return entry{}, i, false
			}
			seq = val
		case "kind":
			if i >= len(data) || data[i] != '"' {
				return entry{}, i, false
			}
			i++
			vStart := i
			for i < len(data) && data[i] != '"' {
				if data[i] == '\\' || data[i] < 0x20 {
					return entry{}, i, false
				}
				i++
			}
			if i >= len(data) {
				return entry{}, i, false
			}
			kind = parseEntryKind(unsafe.String(unsafe.SliceData(data[vStart:i]), i-vStart))
			i++
		case "turnId":
			v, next, ok := readHotJSONStringIntoSlab(data, i, slab, lastTurnID)
			if !ok {
				return entry{}, i, false
			}
			turnID = v
			i = next
		case "text":
			v, next, ok := readHotJSONStringIntoSlab(data, i, slab, nil)
			if !ok {
				return entry{}, i, false
			}
			text = v
			i = next
		default:
			return entry{}, i, false
		}
		i = skipJSONWS(data, i)
		if i >= len(data) {
			return entry{}, i, false
		}
		if data[i] == ',' {
			i = skipJSONWS(data, i+1)
			continue
		}
		if data[i] == '}' {
			return entry{Seq: seq, Kind: kind, TurnID: turnID, Text: text}, i + 1, true
		}
		return entry{}, i, false
	}
}

func (b *entryBatch) unmarshalFast(data []byte) bool {
	i := skipJSONWS(data, 0)
	if i >= len(data) {
		return false
	}
	if data[i] == 'n' && i+4 <= len(data) && string(data[i:i+4]) == "null" {
		if skipJSONWS(data, i+4) == len(data) {
			*b = nil
			return true
		}
		return false
	}
	if data[i] != '[' {
		return false
	}
	i = skipJSONWS(data, i+1)
	if i < len(data) && data[i] == ']' {
		if skipJSONWS(data, i+1) == len(data) {
			*b = entryBatch{}
			return true
		}
		return false
	}
	// Estimate slice capacity and pre-size the string slab so decoded texts never reallocate.
	// Each hot entry is at least ~45 bytes of JSON framing, and text payloads are well below half the wire bytes.
	estCap := min(max(len(data)/96, 8), 256)
	out := make([]entry, 0, estCap)
	slabCap := max(len(data)*3/5, 64)
	slab := make([]byte, 0, slabCap)
	var lastTurnID string
	for {
		e, next, ok := unmarshalHotEntryAt(data, i, &slab, &lastTurnID)
		if !ok {
			return false
		}
		out = append(out, e)
		i = skipJSONWS(data, next)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONWS(data, i+1)
			continue
		}
		if data[i] == ']' {
			if skipJSONWS(data, i+1) != len(data) {
				return false
			}
			*b = out
			return true
		}
		return false
	}
}

func (b *entryBatch) UnmarshalJSON(data []byte) error {
	if b.unmarshalFast(data) {
		return nil
	}
	var out []entry
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	*b = out
	return nil
}

func (e *entry) callID() string {
	if e.extra == nil {
		return ""
	}
	return e.extra.CallID
}

func (e *entry) tool() string {
	if e.extra == nil {
		return ""
	}
	return e.extra.Tool
}

func (e *entry) askID() string {
	if e.extra == nil {
		return ""
	}
	return e.extra.AskID
}

func (e *entry) severity() string {
	if e.extra == nil {
		return ""
	}
	return e.extra.Severity
}

func (e *entry) status() protocol.ToolCallStatus {
	if e.extra == nil {
		return ""
	}
	return e.extra.Status
}

func (e *entry) detail() *protocol.ToolCallDetail {
	if e.extra == nil {
		return nil
	}
	return e.extra.Detail
}

func (e *entry) todos() []protocol.TodoItem {
	if e.extra == nil {
		return nil
	}
	return e.extra.Todos
}

func (e *entry) usageVal() *protocol.SessionUsage {
	if e.extra == nil {
		return nil
	}
	return e.extra.Usage
}

func (e *entry) observed() *usage.Observation {
	if e.extra == nil {
		return nil
	}
	return e.extra.Observed
}

func (e *entry) info() *providers.SessionInfo {
	if e.extra == nil {
		return nil
	}
	return e.extra.Info
}

func (e *entry) commands() []protocol.SlashCommand {
	if e.extra == nil {
		return nil
	}
	return e.extra.Commands
}

func (e *entry) result() *providers.TurnResult {
	if e.extra == nil {
		return nil
	}
	return e.extra.Result
}

func (e *entry) wireErr() *wireError {
	if e.extra == nil {
		return nil
	}
	return e.extra.Err
}

func (e *entry) permission() *protocol.SessionPermissionRequest {
	if e.extra == nil {
		return nil
	}
	return e.extra.Permission
}

func (e *entry) question() *protocol.SessionQuestionRequest {
	if e.extra == nil {
		return nil
	}
	return e.extra.Question
}

func (e *entry) background() []providers.BackgroundWorkInput {
	if e.extra == nil {
		return nil
	}
	return e.extra.Background
}

func (e *entry) subagent() *providers.SubagentEvent {
	if e.extra == nil {
		return nil
	}
	return e.extra.Subagent
}

func (e *entry) harness() []providers.HarnessProcess {
	if e.extra == nil {
		return nil
	}
	return e.extra.Harness
}

// sessionScoped reports whether the entry leaves the log on acknowledgment rather than with a turn or an answer.
func (e entry) sessionScoped() bool {
	switch e.Kind {
	case kindBackground, kindSubagent, kindHarness, kindReplayed:
		return true
	case kindAskCancel:
		return e.TurnID == ""
	}
	return false
}

// attachState describes a worker to the daemon that connects to it.
type attachState struct {
	Wire  int    `json:"wire"`
	Build string `json:"build"`
	PID   int    `json:"pid"`
	// Turns are the turns not settled yet, oldest first.
	Turns      []turnState                     `json:"turns,omitempty"`
	Background []providers.BackgroundWorkInput `json:"background,omitempty"`
	Subagents  []string                        `json:"subagents,omitempty"`
	Harness    []providers.HarnessProcess      `json:"harness,omitempty"`
	// IdleSince is when the last turn ended; zero while one runs, before the first one and from workers that do not say.
	IdleSince time.Time `json:"idleSince,omitzero"`
}

type turnState struct {
	ID         string `json:"id"`
	ProfileID  string `json:"profileId,omitempty"`
	Autonomous bool   `json:"autonomous,omitempty"`
}

type startParams struct {
	providers.Adapter
	Request      wireRequest `json:"request"`
	Compact      bool        `json:"compact,omitempty"`
	Instructions string      `json:"instructions,omitempty"`
}

type steerParams struct {
	TurnID string `json:"turnId"`
	Text   string `json:"text"`
}

type turnParams struct {
	TurnID string `json:"turnId"`
}

type ackParams struct {
	Seq uint64 `json:"seq"`
}

type stopParams struct {
	ItemID string `json:"itemId"`
}

// answerParams answers a permission request, a question or an autonomous turn's begin (AskID is then the turn's ID).
type answerParams struct {
	AskID      string                              `json:"askId"`
	Accepted   bool                                `json:"accepted,omitempty"`
	Permission *protocol.PermissionResponseRequest `json:"permission,omitempty"`
	Question   *protocol.QuestionAnswerRequest     `json:"question,omitempty"`
	Err        *wireError                          `json:"err,omitempty"`
}

// wireRequest is the part of a providers.TurnRequest that is data; the callbacks become log entries.
type wireRequest struct {
	SessionID      string                              `json:"sessionId"`
	TurnID         string                              `json:"turnId"`
	Cwd            string                              `json:"cwd"`
	ExtraDirs      []string                            `json:"extraDirs,omitempty"`
	Prompt         string                              `json:"prompt"`
	Attachments    []protocol.SessionAttachment        `json:"attachments,omitempty"`
	Model          string                              `json:"model,omitempty"`
	Mode           string                              `json:"mode,omitempty"`
	ThinkingOption string                              `json:"thinkingOption,omitempty"`
	SystemPrompt   string                              `json:"systemPrompt,omitempty"`
	McpServers     map[string]protocol.McpServerConfig `json:"mcpServers,omitempty"`
	Env            map[string]string                   `json:"env,omitempty"`
	Resume         *protocol.SessionPersistenceHandle  `json:"resume,omitempty"`
	Options        map[string]any                      `json:"options,omitempty"`
	Launch         providers.LaunchOverride            `json:"launch"`
	LaunchEnv      map[string]string                   `json:"launchEnv,omitempty"`
	Wrap           []string                            `json:"wrap,omitempty"`
	// Steer marks a turn whose caller may send it messages while it runs.
	Steer bool `json:"steer,omitempty"`
	// NoQuestions marks a turn without anyone to answer questions.
	NoQuestions bool `json:"noQuestions,omitempty"`
}

func requestToWire(r providers.TurnRequest) wireRequest {
	return wireRequest{
		SessionID: r.SessionID, TurnID: r.TurnID, Cwd: r.Cwd, ExtraDirs: r.ExtraDirs, Prompt: r.Prompt, Attachments: r.Attachments,
		Model: r.Model, Mode: r.Mode, ThinkingOption: r.ThinkingOption, SystemPrompt: r.SystemPrompt,
		McpServers: r.McpServers, Env: r.Env, Resume: r.Resume, Options: r.Options, Launch: r.Launch,
		LaunchEnv: r.LaunchEnv, Wrap: r.Wrap, Steer: r.SteerCh != nil, NoQuestions: r.AskQuestion == nil,
	}
}

func (r wireRequest) request() providers.TurnRequest {
	return providers.TurnRequest{
		SessionID: r.SessionID, TurnID: r.TurnID, Cwd: r.Cwd, ExtraDirs: r.ExtraDirs, Prompt: r.Prompt, Attachments: r.Attachments,
		Model: r.Model, Mode: r.Mode, ThinkingOption: r.ThinkingOption, SystemPrompt: r.SystemPrompt,
		McpServers: r.McpServers, Env: r.Env, Resume: r.Resume, Options: r.Options, Launch: r.Launch,
		LaunchEnv: r.LaunchEnv, Wrap: r.Wrap,
	}
}

// wireError keeps the kinds of error the session manager tells apart.
type wireError struct {
	Kind    string    `json:"kind,omitempty"`
	Message string    `json:"message"`
	ResetAt time.Time `json:"resetAt,omitzero"`
}

func errorToWire(err error) *wireError {
	if err == nil {
		return nil
	}
	w := &wireError{Message: err.Error()}
	var limit *providers.UsageLimitError
	var full *providers.ContextWindowExceededError
	var lost *providers.SessionLostError
	switch {
	case errors.Is(err, context.Canceled):
		w.Kind = "canceled"
	case errors.As(err, &limit):
		w.Kind, w.Message, w.ResetAt = "usageLimit", limit.Message, limit.ResetAt
	case errors.As(err, &full):
		w.Kind, w.Message = "contextWindow", full.Message
	case errors.As(err, &lost):
		w.Kind, w.Message = "sessionLost", lost.Message
	case errors.Is(err, providers.ErrCompactionUnsupported):
		w.Kind = "compactionUnsupported"
	}
	return w
}

func (w *wireError) error() error {
	if w == nil {
		return nil
	}
	switch w.Kind {
	case "canceled":
		return context.Canceled
	case "usageLimit":
		return &providers.UsageLimitError{Message: w.Message, ResetAt: w.ResetAt}
	case "contextWindow":
		return &providers.ContextWindowExceededError{Message: w.Message}
	case "sessionLost":
		return &providers.SessionLostError{Message: w.Message}
	case "compactionUnsupported":
		return providers.ErrCompactionUnsupported
	}
	return errors.New(w.Message)
}

func decode[T any](raw json.RawMessage) (T, error) {
	var v T
	err := json.Unmarshal(raw, &v)
	return v, err
}
