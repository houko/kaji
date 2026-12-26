package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Options configures a Kaji daemon WebSocket client connection.
type Options struct {
	URL        string
	ClientID   string
	ClientType protocol.ClientType
	AuthToken  string
	AppVersion string
	// BroadcastDelivery keeps the daemon's legacy delivery, where every session timeline and session event reaches this socket without subscriptions. One-shot CLI commands that follow a session they are about to create use it so no early delta is missed.
	BroadcastDelivery bool
	ClientName        string // optional display name reported in hello clientInfo
	Platform          string // optional platform reported in hello clientInfo
	// Dialer, when set, replaces the WebSocket dial (used for routed sessions through another daemon and for Tailscale hosts).
	Dialer func(ctx context.Context) (relay.Transport, error)
}

// EventHandlers receives asynchronous server push events.
type EventHandlers struct {
	OnServerInfo      func(protocol.ServerInfoPayload)
	OnProjectUpdate   func(protocol.Project)
	OnWorkspaceUpdate func(protocol.Workspace)
	OnLabelUpdate     func(protocol.WorkspaceLabel)
	OnSessionUpdate   func(protocol.SessionSnapshot)
	OnSessionDeleted  func(sessionID string)
	OnStreamEvent     func(protocol.SessionStreamEvent)
	OnTerminalUpdate  func(protocol.TerminalInfo)
	OnScriptUpdate    func(protocol.ScriptStatus)
	OnScheduleUpdate  func(protocol.Schedule)
	OnCheckoutStatus  func(cwd string, status protocol.CheckoutStatus)
	OnWorkflowUpdate  func(protocol.WorkflowRun)
	OnBrowserCommand  func(protocol.BrowserCommand)
	OnFileUpdate      func(protocol.FileUpdatePayload)
	OnDisconnect      func(err error)
	// OnCreationUpdate receives workspace.create.update / session.create.update milestones for keyed creations this client subscribed to.
	OnCreationUpdate func(protocol.CreationSnapshot)
	// OnPlacementUpdate says what a placed workspace creation of this client waits for.
	OnPlacementUpdate func(protocol.PlacementUpdate)
	// OnSessionAttention and OnTerminalAttention hear attention events; ShouldNotify marks the one client picked to show a notification.
	OnSessionAttention  func(protocol.SessionAttentionEvent)
	OnTerminalAttention func(protocol.TerminalAttentionEvent)
	// OnWorkspaceSetupProgress receives workspace_setup_progress snapshots of worktree setup runs.
	OnWorkspaceSetupProgress func(protocol.WorkspaceSetupProgress)
	// OnEvent receives every push event that has no dedicated handler above.
	OnEvent func(protocol.SessionMessage)
	// Plugin runtime events
	OnPluginNotification func(protocol.PluginNotification)
	OnPluginRPCEvent     func(protocol.PluginRPCEventPayload)
	OnPluginRPCClosed    func(protocol.PluginRPCClosedPayload)
	OnPluginsChanged     func([]protocol.PluginManifest)

	// OnBrowserAutomation receives browser_* tool commands for a client registered as a browser host.
	OnBrowserAutomation func(protocol.BrowserAutomationRequest)
	// OnUsageUpdate receives one provider's usage snapshot after a running session observed newer account usage.
	OnUsageUpdate func(protocol.UsageSnapshot)
	// Orca Bots push events.
	OnBotChanged            func(protocol.BotChangedEvent)
	OnBotItemChanged        func(protocol.BotItem)
	OnBotGroupChanged       func(protocol.BotGroupChangedEvent)
	OnBotGroupMessage       func(protocol.BotGroupMessage)
	OnBotSuggestionChanged  func(protocol.BotSuggestion)
	OnKilnProgress          func(protocol.KilnProgressEvent)
	OnGoogleWorkConnectDone func(protocol.GoogleWorkConnectDoneEvent)
}

type pendingRPC struct {
	ch chan protocol.SessionMessage
	// onReply, when set, takes the reply on the read loop, ahead of the frames that follow it.
	onReply func(protocol.SessionMessage)
}

func (p *pendingRPC) deliver(sm protocol.SessionMessage) {
	if p.onReply != nil {
		p.onReply(sm)
	}
	p.ch <- sm
}

type pooledClientEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var encodeBufPool = sync.Pool{
	New: func() any {
		pe := &pooledClientEncoder{}
		pe.buf.Grow(512)
		pe.enc = json.NewEncoder(&pe.buf)
		return pe
	},
}

// noCopyRaw captures raw JSON bytes by sub-slicing the input buffer without allocating a copy.
// Safe on readLoop frames where transport.Read returns a freshly owned slice per message.
type noCopyRaw []byte

func (r *noCopyRaw) UnmarshalJSON(b []byte) error {
	*r = b
	return nil
}

type incomingSessionEnvelope struct {
	Type    protocol.EnvelopeType `json:"type"`
	Payload struct {
		Type           string    `json:"type"`
		RequestID      string    `json:"requestId"`
		SubscriptionID string    `json:"subscriptionId"`
		Subscribe      bool      `json:"subscribe"`
		Error          string    `json:"error"`
		Code           string    `json:"code"`
		Data           noCopyRaw `json:"data"`
	} `json:"payload"`
}

func skipJSONSpaces(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

// scanPlainJSONString scans a JSON string without escape sequences starting at b[i] == '"'.
// Returns the unquoted slice, the index after the closing quote, and ok=false if escapes or syntax errors appear.
func scanPlainJSONString(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, i, false
	}
	i++
	start := i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return b[start:i], i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return nil, i, false
		}
		i++
	}
	return nil, i, false
}

// skipJSONValue advances past one balanced JSON value (object, array, string, number, bool, null) starting at b[i].
func skipJSONValue(b []byte, i int) (int, bool) {
	i = skipJSONSpaces(b, i)
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		i++
		for i < len(b) {
			c := b[i]
			if c == '"' {
				return i + 1, true
			}
			if c == '\\' {
				i += 2
				continue
			}
			if c < 0x20 {
				return i, false
			}
			i++
		}
		return i, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(b) {
			c := b[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return i, false
	case 't':
		if i+4 <= len(b) && b[i+1] == 'r' && b[i+2] == 'u' && b[i+3] == 'e' {
			return i + 4, true
		}
		return i, false
	case 'f':
		if i+5 <= len(b) && b[i+1] == 'a' && b[i+2] == 'l' && b[i+3] == 's' && b[i+4] == 'e' {
			return i + 5, true
		}
		return i, false
	case 'n':
		if i+4 <= len(b) && b[i+1] == 'u' && b[i+2] == 'l' && b[i+3] == 'l' {
			return i + 4, true
		}
		return i, false
	default:
		// JSON number.
		start := i
		for i < len(b) {
			c := b[i]
			if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
				i++
				continue
			}
			break
		}
		if i == start {
			return i, false
		}
		return i, true
	}
}

func parseRPCRequestID(b []byte) (uint64, bool) {
	if len(b) < 5 || b[0] != 'r' || b[1] != 'p' || b[2] != 'c' || b[3] != '-' {
		return 0, false
	}
	var v uint64
	for _, c := range b[4:] {
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'z':
			d = uint64(c-'a') + 10
		default:
			return 0, false
		}
		if v > (^uint64(0)-d)/36 {
			return 0, false
		}
		v = v*36 + d
	}
	return v, true
}

func internSessionMsgType(b []byte) string {
	switch string(b) {
	case protocol.MsgSessionStreamEvent:
		return protocol.MsgSessionStreamEvent
	case protocol.MsgSessionUpdateEvent:
		return protocol.MsgSessionUpdateEvent
	case protocol.MsgSessionDeletedEvent:
		return protocol.MsgSessionDeletedEvent
	case protocol.MsgFetchTimelineResp:
		return protocol.MsgFetchTimelineResp
	case protocol.MsgRPCError:
		return protocol.MsgRPCError
	case protocol.MsgProjectUpdateEvent:
		return protocol.MsgProjectUpdateEvent
	case protocol.MsgWorkspaceUpdateEvent:
		return protocol.MsgWorkspaceUpdateEvent
	case protocol.MsgLabelUpdateEvent:
		return protocol.MsgLabelUpdateEvent
	case protocol.MsgTerminalUpdateEvent:
		return protocol.MsgTerminalUpdateEvent
	case protocol.MsgScriptUpdateEvent:
		return protocol.MsgScriptUpdateEvent
	case protocol.MsgScheduleUpdateEvent:
		return protocol.MsgScheduleUpdateEvent
	case protocol.MsgCheckoutStatusEvent:
		return protocol.MsgCheckoutStatusEvent
	case protocol.MsgCheckoutDiffUpdateEvent:
		return protocol.MsgCheckoutDiffUpdateEvent
	case protocol.MsgWorkflowUpdateEvent:
		return protocol.MsgWorkflowUpdateEvent
	case protocol.MsgSessionAttentionEvent:
		return protocol.MsgSessionAttentionEvent
	case protocol.MsgTerminalAttentionEvent:
		return protocol.MsgTerminalAttentionEvent
	case protocol.MsgFileUpdateEvent:
		return protocol.MsgFileUpdateEvent
	case protocol.MsgHubRouteFrame:
		return protocol.MsgHubRouteFrame
	case protocol.MsgHubRouteClosed:
		return protocol.MsgHubRouteClosed
	case protocol.MsgUsageUpdateEvent:
		return protocol.MsgUsageUpdateEvent
	case protocol.MsgWorkspaceSetupProgressEvent:
		return protocol.MsgWorkspaceSetupProgressEvent
	case protocol.MsgWorkspaceCreateUpdate:
		return protocol.MsgWorkspaceCreateUpdate
	case protocol.MsgSessionCreateUpdate:
		return protocol.MsgSessionCreateUpdate
	case protocol.MsgPlacementUpdate:
		return protocol.MsgPlacementUpdate
	default:
		return string(b)
	}
}

// parseIncomingSessionEnvelope decodes {"type":"session","payload":{...}} directly from data with zero allocations
// on the common hot path (no escaped envelope keys/header strings). Returns ok=false to fall back to encoding/json.
func parseIncomingSessionEnvelope(data []byte) (sm protocol.SessionMessage, rpcID uint64, hasRPCID bool, isSession bool, ok bool) {
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return sm, 0, false, false, false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		i = skipJSONSpaces(data, i+1)
		return sm, 0, false, false, i == len(data)
	}
	var envType []byte
	var hasPayload bool
	for {
		key, next, valid := scanPlainJSONString(data, i)
		if !valid {
			return sm, 0, false, false, false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return sm, 0, false, false, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "type":
			val, vnext, vvalid := scanPlainJSONString(data, i)
			if !vvalid {
				return sm, 0, false, false, false
			}
			envType = val
			i = vnext
		case "payload":
			if i >= len(data) || data[i] != '{' {
				return sm, 0, false, false, false
			}
			hasPayload = true
			i = skipJSONSpaces(data, i+1)
			if i < len(data) && data[i] == '}' {
				i++
				break
			}
			for {
				pk, pnext, pvalid := scanPlainJSONString(data, i)
				if !pvalid {
					return sm, 0, false, false, false
				}
				i = skipJSONSpaces(data, pnext)
				if i >= len(data) || data[i] != ':' {
					return sm, 0, false, false, false
				}
				i = skipJSONSpaces(data, i+1)
				switch string(pk) {
				case "type":
					pv, pvnext, pvvalid := scanPlainJSONString(data, i)
					if !pvvalid {
						return sm, 0, false, false, false
					}
					sm.Type = internSessionMsgType(pv)
					i = pvnext
				case "requestId":
					pv, pvnext, pvvalid := scanPlainJSONString(data, i)
					if !pvvalid {
						return sm, 0, false, false, false
					}
					if id, parsed := parseRPCRequestID(pv); parsed {
						rpcID = id
						hasRPCID = true
					} else if len(pv) > 0 {
						sm.RequestID = string(pv)
					}
					i = pvnext
				case "subscriptionId":
					pv, pvnext, pvvalid := scanPlainJSONString(data, i)
					if !pvvalid {
						return sm, 0, false, false, false
					}
					if len(pv) > 0 {
						sm.SubscriptionID = string(pv)
					}
					i = pvnext
				case "subscribe":
					if i+4 <= len(data) && string(data[i:i+4]) == "true" {
						sm.Subscribe = true
						i += 4
					} else if i+5 <= len(data) && string(data[i:i+5]) == "false" {
						sm.Subscribe = false
						i += 5
					} else {
						return sm, 0, false, false, false
					}
				case "error":
					pv, pvnext, pvvalid := scanPlainJSONString(data, i)
					if !pvvalid {
						return sm, 0, false, false, false
					}
					if len(pv) > 0 {
						sm.Error = string(pv)
					}
					i = pvnext
				case "code":
					pv, pvnext, pvvalid := scanPlainJSONString(data, i)
					if !pvvalid {
						return sm, 0, false, false, false
					}
					if len(pv) > 0 {
						sm.Code = string(pv)
					}
					i = pvnext
				case "data":
					start := i
					end, vvalid := skipJSONValue(data, i)
					if !vvalid {
						return sm, 0, false, false, false
					}
					sm.Data = json.RawMessage(data[start:end])
					i = end
				default:
					end, vvalid := skipJSONValue(data, i)
					if !vvalid {
						return sm, 0, false, false, false
					}
					i = end
				}
				i = skipJSONSpaces(data, i)
				if i >= len(data) {
					return sm, 0, false, false, false
				}
				if data[i] == ',' {
					i = skipJSONSpaces(data, i+1)
					continue
				}
				if data[i] == '}' {
					i++
					break
				}
				return sm, 0, false, false, false
			}
		default:
			end, vvalid := skipJSONValue(data, i)
			if !vvalid {
				return sm, 0, false, false, false
			}
			i = end
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return sm, 0, false, false, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			i = skipJSONSpaces(data, i+1)
			if i != len(data) {
				return sm, 0, false, false, false
			}
			if string(envType) != string(protocol.EnvelopeSession) {
				return sm, 0, false, false, true
			}
			return sm, rpcID, hasRPCID, hasPayload, true
		}
		return sm, 0, false, false, false
	}
}

const jsonHexDigits = "0123456789abcdef"

// jsonSafeASCIITable marks ASCII bytes that require no JSON or HTML escaping.
var jsonSafeASCIITable = func() [256]bool {
	var t [256]bool
	for c := 0x20; c < 0x80; c++ {
		t[c] = true
	}
	t['"'] = false
	t['\\'] = false
	t['<'] = false
	t['>'] = false
	t['&'] = false
	return t
}()

func (pe *pooledClientEncoder) writeJSONBytesAsString(b []byte) error {
	return pe.writeJSONString(unsafe.String(unsafe.SliceData(b), len(b)))
}

func (pe *pooledClientEncoder) writeJSONString(s string) error {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if jsonSafeASCIITable[c] {
			continue
		}
		if c >= 0x80 {
			return pe.writeJSONStringFallback(s)
		}
		return pe.writeJSONStringEscapedASCII(s, i)
	}
	pe.buf.WriteByte('"')
	pe.buf.WriteString(s)
	pe.buf.WriteByte('"')
	return nil
}

func (pe *pooledClientEncoder) writeJSONStringFallback(s string) error {
	if err := pe.enc.Encode(s); err != nil {
		return err
	}
	b := pe.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		pe.buf.Truncate(len(b) - 1)
	}
	return nil
}

func (pe *pooledClientEncoder) writeJSONStringEscapedASCII(s string, firstSpecial int) error {
	baseLen := pe.buf.Len()
	pe.buf.Grow(len(s) + 16)
	pe.buf.WriteByte('"')
	pe.buf.WriteString(s[:firstSpecial])
	mark := firstSpecial
	for i := firstSpecial; i < len(s); i++ {
		c := s[i]
		if jsonSafeASCIITable[c] {
			continue
		}
		if c >= 0x80 {
			pe.buf.Truncate(baseLen)
			return pe.writeJSONStringFallback(s)
		}
		if mark < i {
			pe.buf.WriteString(s[mark:i])
		}
		switch c {
		case '"':
			pe.buf.WriteString(`\"`)
		case '\\':
			pe.buf.WriteString(`\\`)
		case '\n':
			pe.buf.WriteString(`\n`)
		case '\r':
			pe.buf.WriteString(`\r`)
		case '\t':
			pe.buf.WriteString(`\t`)
		case '\b':
			pe.buf.WriteString(`\b`)
		case '\f':
			pe.buf.WriteString(`\f`)
		case '<':
			pe.buf.WriteString(`\u003c`)
		case '>':
			pe.buf.WriteString(`\u003e`)
		case '&':
			pe.buf.WriteString(`\u0026`)
		default:
			var esc [6]byte
			esc[0] = '\\'
			esc[1] = 'u'
			esc[2] = '0'
			esc[3] = '0'
			esc[4] = jsonHexDigits[c>>4]
			esc[5] = jsonHexDigits[c&0x0f]
			pe.buf.Write(esc[:])
		}
		mark = i + 1
	}
	if mark < len(s) {
		pe.buf.WriteString(s[mark:])
	}
	pe.buf.WriteByte('"')
	return nil
}

func (pe *pooledClientEncoder) writeCompactValue(v any) error {
	switch tv := v.(type) {
	case json.RawMessage:
		if len(tv) == 0 {
			pe.buf.WriteString("null")
		} else {
			pe.buf.Write(tv)
		}
		return nil
	case protocol.RemoteDesktopInput:
		return pe.writeRemoteDesktopInput(tv)
	case protocol.FetchTimelineRequest:
		if tv.Cursor == nil {
			return pe.writeFetchTimelineReq(tv)
		}
	case map[string]string:
		return pe.writeStringMap(tv)
	case map[string]bool:
		return pe.writeBoolMap(tv)
	case map[string]any:
		if len(tv) <= 16 {
			return pe.writeAnyMap(tv)
		}
	case string:
		return pe.writeJSONString(tv)
	case bool:
		if tv {
			pe.buf.WriteString("true")
		} else {
			pe.buf.WriteString("false")
		}
		return nil
	case int:
		var nb [24]byte
		pe.buf.Write(strconv.AppendInt(nb[:0], int64(tv), 10))
		return nil
	case int64:
		var nb [24]byte
		pe.buf.Write(strconv.AppendInt(nb[:0], tv, 10))
		return nil
	case uint64:
		var nb [24]byte
		pe.buf.Write(strconv.AppendUint(nb[:0], tv, 10))
		return nil
	}
	if err := pe.enc.Encode(v); err != nil {
		return err
	}
	// json.Encoder.Encode always appends a trailing newline.
	b := pe.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		pe.buf.Truncate(len(b) - 1)
	}
	return nil
}

func (pe *pooledClientEncoder) writeRemoteDesktopInput(in protocol.RemoteDesktopInput) error {
	var nb [32]byte
	pe.buf.WriteString(`{"streamId":`)
	pe.buf.Write(strconv.AppendUint(nb[:0], uint64(in.StreamID), 10))
	pe.buf.WriteString(`,"kind":`)
	if err := pe.writeJSONString(in.Kind); err != nil {
		return err
	}
	if in.X != 0 {
		pe.buf.WriteString(`,"x":`)
		pe.buf.Write(strconv.AppendFloat(nb[:0], in.X, 'g', -1, 64))
	}
	if in.Y != 0 {
		pe.buf.WriteString(`,"y":`)
		pe.buf.Write(strconv.AppendFloat(nb[:0], in.Y, 'g', -1, 64))
	}
	if in.Button != "" {
		pe.buf.WriteString(`,"button":`)
		if err := pe.writeJSONString(in.Button); err != nil {
			return err
		}
	}
	if in.Clicks != 0 {
		pe.buf.WriteString(`,"clicks":`)
		pe.buf.Write(strconv.AppendInt(nb[:0], int64(in.Clicks), 10))
	}
	if in.DX != 0 {
		pe.buf.WriteString(`,"dx":`)
		pe.buf.Write(strconv.AppendInt(nb[:0], int64(in.DX), 10))
	}
	if in.DY != 0 {
		pe.buf.WriteString(`,"dy":`)
		pe.buf.Write(strconv.AppendInt(nb[:0], int64(in.DY), 10))
	}
	if in.Key != "" {
		pe.buf.WriteString(`,"key":`)
		if err := pe.writeJSONString(in.Key); err != nil {
			return err
		}
	}
	if in.Down {
		pe.buf.WriteString(`,"down":true`)
	}
	if in.Up {
		pe.buf.WriteString(`,"up":true`)
	}
	if len(in.Modifiers) > 0 {
		pe.buf.WriteString(`,"modifiers":[`)
		for i, mod := range in.Modifiers {
			if i > 0 {
				pe.buf.WriteByte(',')
			}
			if err := pe.writeJSONString(mod); err != nil {
				return err
			}
		}
		pe.buf.WriteByte(']')
	}
	if in.Text != "" {
		pe.buf.WriteString(`,"text":`)
		if err := pe.writeJSONString(in.Text); err != nil {
			return err
		}
	}
	pe.buf.WriteByte('}')
	return nil
}

func (pe *pooledClientEncoder) writeFetchTimelineReq(r protocol.FetchTimelineRequest) error {
	var nb [24]byte
	pe.buf.WriteString(`{"sessionId":`)
	if err := pe.writeJSONString(r.SessionID); err != nil {
		return err
	}
	if r.AfterSequence != 0 {
		pe.buf.WriteString(`,"afterSequence":`)
		pe.buf.Write(strconv.AppendInt(nb[:0], r.AfterSequence, 10))
	}
	if r.Limit != 0 {
		pe.buf.WriteString(`,"limit":`)
		pe.buf.Write(strconv.AppendInt(nb[:0], int64(r.Limit), 10))
	}
	if r.IncludeRetired {
		pe.buf.WriteString(`,"includeRetired":true`)
	}
	if r.Direction != "" {
		pe.buf.WriteString(`,"direction":`)
		if err := pe.writeJSONString(string(r.Direction)); err != nil {
			return err
		}
	}
	if r.WholeTurns {
		pe.buf.WriteString(`,"wholeTurns":true`)
	}
	pe.buf.WriteByte('}')
	return nil
}

func (pe *pooledClientEncoder) writeStringMap(m map[string]string) error {
	if m == nil {
		pe.buf.WriteString("null")
		return nil
	}
	if len(m) == 0 {
		pe.buf.WriteString("{}")
		return nil
	}
	var stackKeys [16]string
	var keys []string
	if len(m) <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]string, 0, len(m))
	}
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pe.buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			pe.buf.WriteByte(',')
		}
		if err := pe.writeJSONString(k); err != nil {
			return err
		}
		pe.buf.WriteByte(':')
		if err := pe.writeJSONString(m[k]); err != nil {
			return err
		}
	}
	pe.buf.WriteByte('}')
	return nil
}

func (pe *pooledClientEncoder) writeBoolMap(m map[string]bool) error {
	if m == nil {
		pe.buf.WriteString("null")
		return nil
	}
	if len(m) == 0 {
		pe.buf.WriteString("{}")
		return nil
	}
	var stackKeys [16]string
	var keys []string
	if len(m) <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]string, 0, len(m))
	}
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pe.buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			pe.buf.WriteByte(',')
		}
		if err := pe.writeJSONString(k); err != nil {
			return err
		}
		if m[k] {
			pe.buf.WriteString(":true")
		} else {
			pe.buf.WriteString(":false")
		}
	}
	pe.buf.WriteByte('}')
	return nil
}

func (pe *pooledClientEncoder) writeAnyMap(m map[string]any) error {
	if m == nil {
		pe.buf.WriteString("null")
		return nil
	}
	if len(m) == 0 {
		pe.buf.WriteString("{}")
		return nil
	}
	var stackKeys [16]string
	keys := stackKeys[:0]
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pe.buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			pe.buf.WriteByte(',')
		}
		if err := pe.writeJSONString(k); err != nil {
			return err
		}
		pe.buf.WriteByte(':')
		val := m[k]
		if val == nil {
			pe.buf.WriteString("null")
		} else if err := pe.writeCompactValue(val); err != nil {
			return err
		}
	}
	pe.buf.WriteByte('}')
	return nil
}

func (pe *pooledClientEncoder) finishData(data any) ([]byte, error) {
	if data != nil {
		pe.buf.WriteString(`,"data":`)
		if err := pe.writeCompactValue(data); err != nil {
			return nil, err
		}
	}
	pe.buf.WriteString(`}}`)
	out := make([]byte, pe.buf.Len())
	copy(out, pe.buf.Bytes())
	return out, nil
}

// encodeSessionFrame encodes Envelope{Type: "session", Payload: SessionMessage{Type, RequestID, Data}}
// in a single pass, avoiding the 3x marshal + 2x RawMessage re-scan/copy overhead.
func encodeSessionFrame(msgType, reqID string, data any) ([]byte, error) {
	pe := encodeBufPool.Get().(*pooledClientEncoder)
	pe.buf.Reset()
	pe.buf.WriteString(`{"type":"session","payload":{"type":`)
	if err := pe.writeJSONString(msgType); err != nil {
		if pe.buf.Cap() <= 64<<10 {
			encodeBufPool.Put(pe)
		}
		return nil, err
	}
	if reqID != "" {
		pe.buf.WriteString(`,"requestId":`)
		if err := pe.writeJSONString(reqID); err != nil {
			if pe.buf.Cap() <= 64<<10 {
				encodeBufPool.Put(pe)
			}
			return nil, err
		}
	}
	out, err := pe.finishData(data)
	if pe.buf.Cap() <= 64<<10 {
		encodeBufPool.Put(pe)
	}
	return out, err
}

// encodeSessionFrameID encodes a correlated RPC request frame using a numeric rpc-<base36> ID without string allocation.
func encodeSessionFrameID(msgType string, reqID uint64, data any) ([]byte, error) {
	pe := encodeBufPool.Get().(*pooledClientEncoder)
	pe.buf.Reset()
	pe.buf.WriteString(`{"type":"session","payload":{"type":`)
	if err := pe.writeJSONString(msgType); err != nil {
		if pe.buf.Cap() <= 64<<10 {
			encodeBufPool.Put(pe)
		}
		return nil, err
	}
	var idBuf [24]byte
	idBytes := strconv.AppendUint(append(idBuf[:0], `,"requestId":"rpc-`...), reqID, 36)
	idBytes = append(idBytes, '"')
	pe.buf.Write(idBytes)
	out, err := pe.finishData(data)
	if pe.buf.Cap() <= 64<<10 {
		encodeBufPool.Put(pe)
	}
	return out, err
}

type pendingFileStream struct {
	ch chan protocol.FileTransferFrame
}

type transportHolder struct {
	tr   relay.Transport
	live *liveness
}

// Client is the Go SDK and UI driver for speaking the Kaji/Paseo WebSocket protocol.
type Client struct {
	opts     Options
	handlers EventHandlers

	mu              sync.RWMutex
	transport       relay.Transport
	activeTransport atomic.Pointer[transportHolder]
	info            protocol.ServerInfoPayload
	connected       bool
	connectedAtomic atomic.Bool
	closed          bool
	lost            bool // the read loop ended, so nothing would ever answer a request
	lostAtomic      atomic.Bool
	cancel          context.CancelFunc
	pendingMu       sync.Mutex
	pending         map[uint64]*pendingRPC
	rpcTimers       []*time.Timer
	nextReqID       atomic.Uint64
	termSlots       map[uint8]*TerminalConn
	fileStreams     map[uint32]*pendingFileStream
	rdStreams       map[uint32]*RemoteDesktopStream
	nextStreamID    atomic.Uint32
	writeMu         sync.Mutex
	owned           map[string]*ownedSubscription
	diffSubs        checkoutDiffSubscriptions
	routes          map[string]*RouteTransport
	dictations      map[string]*DictationStream
	spaceScans      map[string]func(protocol.WorkspaceSpaceProgress)

	pingInterval, silenceLimit time.Duration

	// idleRPCs belongs to one client, because a test in a synctest bubble must not get a channel that was made in another one.
	idleRPCs sync.Pool
}

func New(opts Options, handlers EventHandlers) *Client {
	if opts.ClientID == "" {
		opts.ClientID = "kaji-" + uuid.NewString()[:8]
	}
	if opts.ClientType == "" {
		opts.ClientType = protocol.ClientDesktop
	}
	if opts.AppVersion == "" {
		opts.AppVersion = "0.1.0"
	}
	return &Client{
		opts:         opts,
		handlers:     handlers,
		pending:      make(map[uint64]*pendingRPC),
		termSlots:    make(map[uint8]*TerminalConn),
		fileStreams:  make(map[uint32]*pendingFileStream),
		pingInterval: pingInterval,
		silenceLimit: silenceLimit,
	}
}

// Connect dials the daemon WebSocket (or uses Options.Dialer), sends hello, and waits for status.server_info.
func (c *Client) Connect(ctx context.Context) error {
	var transport relay.Transport
	var err error
	if c.opts.Dialer != nil {
		transport, err = c.opts.Dialer(ctx)
	} else {
		transport, err = DialTransport(ctx, c.opts.URL)
	}
	if err != nil {
		return err
	}

	runCtx, drop := context.WithCancelCause(context.Background())
	cancel := func() { drop(nil) }
	live := &liveness{}
	c.mu.Lock()
	c.transport = transport
	c.activeTransport.Store(&transportHolder{tr: transport, live: live})
	c.cancel = cancel
	c.closed = false
	c.lost = false
	c.lostAtomic.Store(false)
	c.mu.Unlock()

	hello, err := json.Marshal(protocol.Envelope{
		Type:               protocol.EnvelopeHello,
		ClientID:           c.opts.ClientID,
		ClientType:         c.opts.ClientType,
		ProtocolVersion:    protocol.ProtocolVersion,
		MinProtocolVersion: protocol.MinProtocolVersion,
		AppVersion:         c.opts.AppVersion,
		AuthToken:          c.opts.AuthToken,
		ClientInfo:         c.helloClientInfo(),
		Capabilities: &protocol.ClientCapabilities{
			OwnedSubscriptions: !c.opts.BroadcastDelivery,
			BinaryTerminal:     true,
			BinaryFileTransfer: true,
			Voice:              true,
		},
	})
	if err != nil {
		_ = transport.Close(websocket.StatusInternalError, "marshal hello")
		cancel()
		return err
	}
	if err := c.writeRaw(ctx, websocket.MessageText, hello); err != nil {
		_ = transport.Close(websocket.StatusInternalError, "write hello")
		cancel()
		return err
	}

	infoCh := make(chan protocol.ServerInfoPayload, 1)
	errCh := make(chan error, 1)

	go c.readLoop(runCtx, transport, live, infoCh, errCh)
	go c.pingLoop(runCtx, live)

	select {
	case info := <-infoCh:
		version, err := protocol.NegotiateProtocol(protocol.SupportedProtocols(), info.Protocols())
		if err != nil {
			cancel()
			_ = transport.Close(websocket.StatusPolicyViolation, protocol.HelloProtocolMismatch)
			var mismatch *protocol.ProtocolMismatchError
			if errors.As(err, &mismatch) {
				mismatch.DaemonVersion = info.Version
			}
			return err
		}
		info.SessionProtocol = version
		c.mu.Lock()
		c.info = info
		c.connected = true
		c.connectedAtomic.Store(true)
		c.mu.Unlock()
		go c.watchSilence(runCtx, transport, live, drop)
		if c.handlers.OnServerInfo != nil {
			c.handlers.OnServerInfo(info)
		}
		if err := c.restoreSubscriptions(ctx); err != nil {
			c.mu.Lock()
			c.connected = false
			c.connectedAtomic.Store(false)
			c.mu.Unlock()
			cancel()
			_ = transport.Close(websocket.StatusInternalError, "restore subscriptions")
			return fmt.Errorf("restore subscriptions: %w", err)
		}
		return nil
	case err := <-errCh:
		cancel()
		// A refusal ends the read loop but not the connection, and the app tries again every few seconds.
		_ = transport.Close(websocket.StatusNormalClosure, "connect failed")
		return err
	case <-ctx.Done():
		cancel()
		_ = transport.Close(websocket.StatusGoingAway, "connect canceled")
		return ctx.Err()
	}
}

func (c *Client) ServerInfo() protocol.ServerInfoPayload {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.info
}

func (c *Client) Connected() bool {
	return c.connectedAtomic.Load()
}

func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.connected = false
	c.connectedAtomic.Store(false)
	c.lostAtomic.Store(true)
	c.activeTransport.Store(nil)
	transport := c.transport
	cancel := c.cancel
	terms := make([]*TerminalConn, 0, len(c.termSlots))
	for _, tc := range c.termSlots {
		terms = append(terms, tc)
	}
	c.termSlots = make(map[uint8]*TerminalConn)
	c.pendingMu.Lock()
	for id, p := range c.pending {
		close(p.ch)
		delete(c.pending, id)
	}
	for _, t := range c.rpcTimers {
		t.Stop()
	}
	c.rpcTimers = nil
	c.pendingMu.Unlock()
	for id, fs := range c.fileStreams {
		close(fs.ch)
		delete(c.fileStreams, id)
	}
	c.endAllRemoteDesktopLocked("")
	routes := c.takeRoutesLocked()
	c.mu.Unlock()
	failRoutes(routes, errors.New("parent connection closed"))

	for _, tc := range terms {
		tc.closeLocal()
	}
	if cancel != nil {
		cancel()
	}
	if transport != nil {
		return transport.Close(websocket.StatusNormalClosure, "client closed")
	}
	return nil
}

// minWriteTime is how long a started write may take when its request is given less time than that.
const minWriteTime = 15 * time.Second

// writeRaw sends one frame. The WebSocket library closes the socket when the context of a running write ends, and every request shares that socket, so a request that is cancelled or out of time is dropped before its write starts, and a started write runs to its end.
func (c *Client) writeRaw(ctx context.Context, msgType websocket.MessageType, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if ctx.Done() == nil {
		return c.writeLocked(ctx, msgType, data)
	}
	wctx := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		if least := time.Now().Add(minWriteTime); deadline.Before(least) {
			deadline = least
		}
		var cancel context.CancelFunc
		wctx, cancel = context.WithDeadline(wctx, deadline)
		defer cancel()
	}
	return c.writeLocked(wctx, msgType, data)
}

// writeLocked writes to the socket, which closes when ctx ends first. The caller holds writeMu.
func (c *Client) writeLocked(ctx context.Context, msgType websocket.MessageType, data []byte) error {
	h := c.activeTransport.Load()
	// A write to a connection the other side just dropped can still succeed locally.
	if h == nil || c.lostAtomic.Load() {
		return errors.New("not connected")
	}
	h.live.wrote(len(data))
	return h.tr.Write(ctx, msgType, data)
}

func (c *Client) pingLoop(ctx context.Context, live *liveness) {
	ticker := time.NewTicker(c.pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			timestamp := time.Now().UnixMilli()
			var pingBuf [64]byte
			b := append(pingBuf[:0], `{"type":"ping","timestamp":`...)
			b = strconv.AppendInt(b, timestamp, 10)
			b = append(b, '}')
			// A ping that cannot be written in time closes the dead connection, so it does not go through writeRaw. It gets as long as any other write, because an upload on a slow link leaves it waiting for room.
			c.writeMu.Lock()
			live.pinged(timestamp)
			wctx, cancel := context.WithTimeout(ctx, minWriteTime)
			err := c.writeLocked(wctx, websocket.MessageText, b)
			cancel()
			c.writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (c *Client) readLoop(ctx context.Context, transport relay.Transport, live *liveness, infoCh chan<- protocol.ServerInfoPayload, errCh chan<- error) {
	gotInfo := false
	var streamEv protocol.SessionStreamEvent
	readCtx := relay.WithReadProgress(ctx, live.heard)
	for {
		live.setReading(true)
		msgType, data, err := transport.Read(readCtx)
		live.setReading(false)
		if err != nil {
			if context.Cause(ctx) == errSilent {
				err = errSilent
			}
			if !gotInfo {
				select {
				case errCh <- err:
				default:
				}
			}
			c.mu.Lock()
			wasConnected := c.connected
			c.connected = false
			c.connectedAtomic.Store(false)
			if c.transport == transport {
				c.lost = true
				c.lostAtomic.Store(true)
				c.activeTransport.Store(nil)
			}
			terms := make([]*TerminalConn, 0, len(c.termSlots))
			for _, tc := range c.termSlots {
				terms = append(terms, tc)
			}
			c.termSlots = make(map[uint8]*TerminalConn)
			c.pendingMu.Lock()
			for id, p := range c.pending {
				close(p.ch)
				delete(c.pending, id)
			}
			for _, t := range c.rpcTimers {
				t.Stop()
			}
			c.rpcTimers = nil
			c.pendingMu.Unlock()
			for id, fs := range c.fileStreams {
				close(fs.ch)
				delete(c.fileStreams, id)
			}
			c.endAllRemoteDesktopLocked("the connection to the computer was lost")
			routes := c.takeRoutesLocked()
			c.mu.Unlock()
			for _, tc := range terms {
				tc.closeLocal()
			}
			failRoutes(routes, err)
			if wasConnected && c.handlers.OnDisconnect != nil {
				c.handlers.OnDisconnect(err)
			}
			return
		}
		if msgType == websocket.MessageBinary {
			c.dispatchBinary(data)
			continue
		}
		if gotInfo {
			sm, rpcID, hasRPCID, isSession, ok := parseIncomingSessionEnvelope(data)
			if !ok {
				var in incomingSessionEnvelope
				if err := json.Unmarshal(data, &in); err != nil {
					continue
				}
				if in.Type != protocol.EnvelopeSession {
					live.answeredBy(data)
					continue
				}
				isSession = true
				sm = protocol.SessionMessage{
					Type:           in.Payload.Type,
					RequestID:      in.Payload.RequestID,
					SubscriptionID: in.Payload.SubscriptionID,
					Subscribe:      in.Payload.Subscribe,
					Error:          in.Payload.Error,
					Code:           in.Payload.Code,
					Data:           json.RawMessage(in.Payload.Data),
				}
				if id, parsed := parseRPCRequestID([]byte(sm.RequestID)); parsed {
					rpcID, hasRPCID = id, true
				}
			}
			if !isSession {
				live.answeredBy(data)
				continue
			}
			if hasRPCID {
				c.pendingMu.Lock()
				p, found := c.pending[rpcID]
				if found {
					delete(c.pending, rpcID)
				}
				c.pendingMu.Unlock()
				if found {
					p.deliver(sm)
					continue
				}
			}
			if sm.Type == protocol.MsgSessionStreamEvent {
				if c.handlers.OnStreamEvent != nil {
					if parseFastStreamEvent(sm.Data, &streamEv) || json.Unmarshal(sm.Data, &streamEv) == nil {
						ev := streamEv
						streamEv = protocol.SessionStreamEvent{}
						c.handlers.OnStreamEvent(ev)
					} else {
						streamEv = protocol.SessionStreamEvent{}
					}
				}
				continue
			}
			c.dispatchEvent(sm)
			continue
		}
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		switch env.Type {
		case protocol.EnvelopePong:
			live.answered(env.Timestamp)
		case protocol.EnvelopeStatus:
			var statusProbe protocol.HelloRejectedPayload
			if json.Unmarshal(env.Payload, &statusProbe) == nil && statusProbe.Status == "hello.rejected" && !gotInfo {
				msg := statusProbe.Error
				if msg == "" {
					msg = "authentication rejected"
				}
				err := errors.New(msg)
				if statusProbe.Code == protocol.HelloProtocolMismatch && statusProbe.Protocols != nil {
					err = &protocol.ProtocolMismatchError{Client: protocol.SupportedProtocols(), Daemon: *statusProbe.Protocols, DaemonVersion: statusProbe.Version}
				}
				select {
				case errCh <- err:
				default:
				}
				return
			}
			var info protocol.ServerInfoPayload
			if json.Unmarshal(env.Payload, &info) == nil && info.Status == "server_info" && !gotInfo {
				gotInfo = true
				infoCh <- info
			}
		case protocol.EnvelopeSession:
			var sm protocol.SessionMessage
			if err := json.Unmarshal(env.Payload, &sm); err != nil {
				continue
			}
			if id, parsed := parseRPCRequestID([]byte(sm.RequestID)); parsed {
				c.pendingMu.Lock()
				p, ok := c.pending[id]
				if ok {
					delete(c.pending, id)
				}
				c.pendingMu.Unlock()
				if ok {
					p.deliver(sm)
					continue
				}
			}
			c.dispatchEvent(sm)
		}
	}
}

func (c *Client) dispatchBinary(raw []byte) {
	if len(raw) == 0 {
		return
	}
	if op := protocol.FileTransferOpcode(raw[0]); op >= protocol.FileOpBegin && op <= protocol.FileOpError {
		frame, err := protocol.DecodeFileTransferFrame(raw)
		if err != nil {
			return
		}
		// Close closes the channel under this lock, so the frame is handed over under it too; that never waits.
		c.mu.RLock()
		if fs := c.fileStreams[frame.StreamID]; fs != nil {
			select {
			case fs.ch <- frame:
			default:
			}
		}
		c.mu.RUnlock()
		return
	}
	if protocol.IsRemoteDesktopOpcode(raw[0]) {
		c.dispatchRemoteDesktop(raw)
		return
	}
	if len(raw) < 2 {
		return
	}
	op := protocol.TerminalStreamOpcode(raw[0])
	if op < protocol.TerminalOpOutput || op > protocol.TerminalOpReplayEnd {
		return
	}
	slot := raw[1]
	if op == protocol.TerminalOpOutput || op == protocol.TerminalOpReplayData {
		payload := raw[2:len(raw):len(raw)]
		c.mu.RLock()
		tc := c.termSlots[slot]
		c.mu.RUnlock()
		if tc != nil {
			tc.push(payload)
		}
	}
}

func (c *Client) dispatchEvent(sm protocol.SessionMessage) {
	switch sm.Type {
	case protocol.MsgCheckoutDiffUpdateEvent:
		c.dispatchCheckoutDiffUpdate(sm.Data)
	case protocol.MsgHubRouteFrame, protocol.MsgHubRouteClosed:
		c.dispatchRoute(sm)
	case protocol.MsgProjectUpdateEvent:
		if c.handlers.OnProjectUpdate != nil {
			var p protocol.Project
			if json.Unmarshal(sm.Data, &p) == nil {
				c.handlers.OnProjectUpdate(p)
			}
		}
	case protocol.MsgWorkspaceUpdateEvent:
		if c.handlers.OnWorkspaceUpdate != nil {
			var w protocol.Workspace
			if json.Unmarshal(sm.Data, &w) == nil {
				c.handlers.OnWorkspaceUpdate(w)
			}
		}
	case protocol.MsgLabelUpdateEvent:
		if c.handlers.OnLabelUpdate != nil {
			var l protocol.WorkspaceLabel
			if json.Unmarshal(sm.Data, &l) == nil {
				c.handlers.OnLabelUpdate(l)
			}
		}
	case protocol.MsgSessionUpdateEvent:
		if c.handlers.OnSessionUpdate != nil {
			var a protocol.SessionSnapshot
			if json.Unmarshal(sm.Data, &a) == nil {
				c.handlers.OnSessionUpdate(a)
			}
		}
	case protocol.MsgSessionDeletedEvent:
		if c.handlers.OnSessionDeleted != nil {
			var m struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(sm.Data, &m) == nil {
				c.handlers.OnSessionDeleted(m.SessionID)
			}
		}
	case protocol.MsgSessionStreamEvent:
		if c.handlers.OnStreamEvent != nil {
			var ev protocol.SessionStreamEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnStreamEvent(ev)
			}
		}
	case protocol.MsgTerminalUpdateEvent:
		if c.handlers.OnTerminalUpdate != nil {
			var ti protocol.TerminalInfo
			if json.Unmarshal(sm.Data, &ti) == nil {
				c.handlers.OnTerminalUpdate(ti)
			}
		}
	case protocol.MsgScriptUpdateEvent:
		if c.handlers.OnScriptUpdate != nil {
			var st protocol.ScriptStatus
			if json.Unmarshal(sm.Data, &st) == nil {
				c.handlers.OnScriptUpdate(st)
			}
		}
	case protocol.MsgScheduleUpdateEvent:
		if c.handlers.OnScheduleUpdate != nil {
			var sc protocol.Schedule
			if json.Unmarshal(sm.Data, &sc) == nil {
				c.handlers.OnScheduleUpdate(sc)
			}
		}
	case protocol.MsgCheckoutStatusEvent:
		if c.handlers.OnCheckoutStatus != nil {
			var ev struct {
				Cwd    string                  `json:"cwd"`
				Status protocol.CheckoutStatus `json:"status"`
			}
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnCheckoutStatus(ev.Cwd, ev.Status)
			}
		}
	case protocol.MsgWorkflowUpdateEvent:
		if c.handlers.OnWorkflowUpdate != nil {
			var run protocol.WorkflowRun
			if json.Unmarshal(sm.Data, &run) == nil {
				c.handlers.OnWorkflowUpdate(run)
			}
		}
	case protocol.MsgDictationStreamEvent:
		c.dispatchDictationEvent(sm)
	case protocol.MsgWorkspaceSpaceProgressEvent:
		c.dispatchSpaceProgress(sm)
	case protocol.MsgBrowserCommandEvent:
		if c.handlers.OnBrowserCommand != nil {
			var cmd protocol.BrowserCommand
			if json.Unmarshal(sm.Data, &cmd) == nil {
				c.handlers.OnBrowserCommand(cmd)
			}
		}
	case protocol.MsgWorkspaceCreateUpdate, protocol.MsgSessionCreateUpdate:
		if c.handlers.OnCreationUpdate != nil {
			var snap protocol.CreationSnapshot
			if json.Unmarshal(sm.Data, &snap) == nil {
				c.handlers.OnCreationUpdate(snap)
			}
		}
	case protocol.MsgPlacementUpdate:
		if c.handlers.OnPlacementUpdate != nil {
			var up protocol.PlacementUpdate
			if json.Unmarshal(sm.Data, &up) == nil {
				c.handlers.OnPlacementUpdate(up)
			}
		}
	case protocol.MsgSessionAttentionEvent:
		if c.handlers.OnSessionAttention != nil {
			var ev protocol.SessionAttentionEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnSessionAttention(ev)
			}
		}
	case protocol.MsgTerminalAttentionEvent:
		if c.handlers.OnTerminalAttention != nil {
			var ev protocol.TerminalAttentionEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnTerminalAttention(ev)
			}
		}
	case protocol.MsgWorkspaceSetupProgressEvent:
		if c.handlers.OnWorkspaceSetupProgress != nil {
			var ev protocol.WorkspaceSetupProgress
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnWorkspaceSetupProgress(ev)
			}
		}
	case protocol.MsgFileUpdateEvent:
		if c.handlers.OnFileUpdate != nil {
			var ev protocol.FileUpdatePayload
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnFileUpdate(ev)
			}
		}
	case protocol.MsgPluginNotificationEvent, protocol.MsgPluginRPCEvent, protocol.MsgPluginRPCClosedEvent, protocol.MsgPluginListChangedEvent:
		c.dispatchPluginEvent(sm)
	case protocol.MsgBrowserAutomationExecuteEvent:
		if c.handlers.OnBrowserAutomation != nil {
			var req protocol.BrowserAutomationRequest
			if json.Unmarshal(sm.Data, &req) == nil {
				c.handlers.OnBrowserAutomation(req)
			}
		}
	case protocol.MsgUsageUpdateEvent:
		if c.handlers.OnUsageUpdate != nil {
			var snap protocol.UsageSnapshot
			if json.Unmarshal(sm.Data, &snap) == nil {
				c.handlers.OnUsageUpdate(snap)
			}
		}
	case protocol.MsgBotChangedEvent:
		if c.handlers.OnBotChanged != nil {
			var ev protocol.BotChangedEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnBotChanged(ev)
			}
		}
	case protocol.MsgBotItemChangedEvent:
		if c.handlers.OnBotItemChanged != nil {
			var item protocol.BotItem
			if json.Unmarshal(sm.Data, &item) == nil {
				c.handlers.OnBotItemChanged(item)
			}
		}
	case protocol.MsgBotGroupChangedEvent:
		if c.handlers.OnBotGroupChanged != nil {
			var ev protocol.BotGroupChangedEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnBotGroupChanged(ev)
			}
		}
	case protocol.MsgBotGroupMessageEvent:
		if c.handlers.OnBotGroupMessage != nil {
			var msg protocol.BotGroupMessage
			if json.Unmarshal(sm.Data, &msg) == nil {
				c.handlers.OnBotGroupMessage(msg)
			}
		}
	case protocol.MsgBotSuggestionChangedEvent:
		if c.handlers.OnBotSuggestionChanged != nil {
			var sug protocol.BotSuggestion
			if json.Unmarshal(sm.Data, &sug) == nil {
				c.handlers.OnBotSuggestionChanged(sug)
			}
		}
	case protocol.MsgKilnProgressEvent:
		if c.handlers.OnKilnProgress != nil {
			var ev protocol.KilnProgressEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnKilnProgress(ev)
			}
		}
	case protocol.MsgGoogleWorkConnectDoneEvent:
		if c.handlers.OnGoogleWorkConnectDone != nil {
			var ev protocol.GoogleWorkConnectDoneEvent
			if json.Unmarshal(sm.Data, &ev) == nil {
				c.handlers.OnGoogleWorkConnectDone(ev)
			}
		}
	default:
		if c.handlers.OnEvent != nil {
			c.handlers.OnEvent(sm)
		}
	}
}

// ErrConnectionLost reports that the socket dropped before an RPC response arrived; the daemon may or may not have run the request, so only idempotent requests (idempotencyKey, clientMessageId) are safe to resend.
var ErrConnectionLost = errors.New("connection closed while awaiting RPC response")

// Call executes a correlated session RPC and decodes its JSON response into out.
func (c *Client) Call(ctx context.Context, msgType string, req any, out any) error {
	resp, err := c.roundTrip(ctx, msgType, req)
	if err != nil {
		return err
	}
	if out != nil && len(resp.Data) > 0 {
		return json.Unmarshal(resp.Data, out)
	}
	return nil
}

// roundTrip sends a request and returns the daemon's reply, or its refusal as an error.
func (c *Client) roundTrip(ctx context.Context, msgType string, req any) (protocol.SessionMessage, error) {
	return c.roundTripThen(ctx, msgType, req, nil)
}

// roundTripThen is roundTrip with a function that takes the reply on the read loop, for replies that belong in order with the frames around them. It must not wait.
func (c *Client) roundTripThen(ctx context.Context, msgType string, req any, onReply func(protocol.SessionMessage)) (protocol.SessionMessage, error) {
	_, hasDeadline := ctx.Deadline()
	reqID := c.nextReqID.Add(1)
	envBytes, err := encodeSessionFrameID(msgType, reqID, req)
	if err != nil {
		return protocol.SessionMessage{}, err
	}

	p, _ := c.idleRPCs.Get().(*pendingRPC)
	if p == nil {
		p = &pendingRPC{ch: make(chan protocol.SessionMessage, 1)}
	}
	p.onReply = onReply
	var timer *time.Timer
	c.pendingMu.Lock()
	c.pending[reqID] = p
	if !hasDeadline && len(c.rpcTimers) > 0 {
		n := len(c.rpcTimers) - 1
		timer = c.rpcTimers[n]
		c.rpcTimers[n] = nil
		c.rpcTimers = c.rpcTimers[:n]
	}
	c.pendingMu.Unlock()

	putTimer := func(t *time.Timer) {
		if t == nil {
			return
		}
		c.pendingMu.Lock()
		if len(c.rpcTimers) < 16 {
			c.rpcTimers = append(c.rpcTimers, t)
		}
		c.pendingMu.Unlock()
	}

	if err := c.writeRaw(ctx, websocket.MessageText, envBytes); err != nil {
		c.pendingMu.Lock()
		_, stillPending := c.pending[reqID]
		delete(c.pending, reqID)
		c.pendingMu.Unlock()
		if stillPending {
			p.onReply = nil
			c.idleRPCs.Put(p)
		}
		putTimer(timer)
		if ctx.Err() != nil {
			return protocol.SessionMessage{}, err
		}
		return protocol.SessionMessage{}, fmt.Errorf("%w: %v", ErrConnectionLost, err)
	}

	if hasDeadline {
		select {
		case resp, ok := <-p.ch:
			if !ok {
				return protocol.SessionMessage{}, ErrConnectionLost
			}
			p.onReply = nil
			c.idleRPCs.Put(p)
			if resp.Type == protocol.MsgRPCError {
				return protocol.SessionMessage{}, rpcError(resp)
			}
			return resp, nil
		case <-ctx.Done():
			c.pendingMu.Lock()
			_, stillPending := c.pending[reqID]
			delete(c.pending, reqID)
			c.pendingMu.Unlock()
			if stillPending {
				p.onReply = nil
				c.idleRPCs.Put(p)
			}
			return protocol.SessionMessage{}, ctx.Err()
		}
	}

	if timer == nil {
		timer = time.NewTimer(60 * time.Second)
	} else {
		timer.Reset(60 * time.Second)
	}
	select {
	case resp, ok := <-p.ch:
		timer.Stop()
		putTimer(timer)
		if !ok {
			return protocol.SessionMessage{}, ErrConnectionLost
		}
		p.onReply = nil
		c.idleRPCs.Put(p)
		if resp.Type == protocol.MsgRPCError {
			return protocol.SessionMessage{}, rpcError(resp)
		}
		return resp, nil
	case <-timer.C:
		c.pendingMu.Lock()
		_, stillPending := c.pending[reqID]
		delete(c.pending, reqID)
		c.pendingMu.Unlock()
		if stillPending {
			p.onReply = nil
			c.idleRPCs.Put(p)
		}
		putTimer(timer)
		return protocol.SessionMessage{}, context.DeadlineExceeded
	case <-ctx.Done():
		timer.Stop()
		c.pendingMu.Lock()
		_, stillPending := c.pending[reqID]
		delete(c.pending, reqID)
		c.pendingMu.Unlock()
		if stillPending {
			p.onReply = nil
			c.idleRPCs.Put(p)
		}
		putTimer(timer)
		return protocol.SessionMessage{}, ctx.Err()
	}
}

// --- High-level typed SDK methods ---

func (c *Client) ListProjects(ctx context.Context) ([]protocol.Project, error) {
	var out []protocol.Project
	return out, c.Call(ctx, protocol.MsgProjectListReq, nil, &out)
}

func (c *Client) CreateProject(ctx context.Context, req protocol.CreateProjectRequest) (protocol.Project, error) {
	var out protocol.Project
	return out, c.Call(ctx, protocol.MsgProjectCreateReq, req, &out)
}

func (c *Client) RenameProject(ctx context.Context, id, name string) (protocol.Project, error) {
	var out protocol.Project
	return out, c.Call(ctx, protocol.MsgProjectRenameReq, map[string]string{"projectId": id, "name": name}, &out)
}

func (c *Client) UpdateProject(ctx context.Context, proj protocol.Project) (protocol.ProjectUpdateResponse, error) {
	var out protocol.ProjectUpdateResponse
	return out, c.Call(ctx, protocol.MsgProjectUpdateReq, proj, &out)
}

func (c *Client) RemoveProject(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgProjectRemoveReq, map[string]string{"projectId": id}, nil)
}

func (c *Client) SuggestDirectories(ctx context.Context, cwd, query string, limit int) ([]protocol.DirectorySuggestion, error) {
	var out []protocol.DirectorySuggestion
	return out, c.Call(ctx, protocol.MsgDirSuggestReq, map[string]any{"cwd": cwd, "query": query, "limit": limit}, &out)
}

func (c *Client) ListWorkspaces(ctx context.Context, includeArchived bool) ([]protocol.Workspace, error) {
	var out []protocol.Workspace
	return out, c.Call(ctx, protocol.MsgFetchWorkspacesReq, map[string]bool{"includeArchived": includeArchived}, &out)
}

func (c *Client) CreateWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	if req.InitialSession != nil && len(req.InitialSession.Rules) > 0 && !c.ServerInfo().Features.TaskRules {
		return protocol.CreateWorkspaceResponse{}, errRulesUnsupported
	}
	var out protocol.CreateWorkspaceResponse
	return out, c.Call(ctx, protocol.MsgCreateWorkspaceReq, req, &out)
}

// CreateDemoWorkspace asks the daemon to create and seed a sample Git workspace with an initial demo agent.
func (c *Client) CreateDemoWorkspace(ctx context.Context) (protocol.CreateWorkspaceResponse, error) {
	var out protocol.CreateWorkspaceResponse
	return out, c.Call(ctx, protocol.MsgCreateDemoWorkspaceReq, nil, &out)
}

func (c *Client) RenameWorkspace(ctx context.Context, id, title string) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgRenameWorkspaceReq, map[string]string{"workspaceId": id, "title": title}, &out)
}

func (c *Client) PinWorkspace(ctx context.Context, id string, pinned bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgPinWorkspaceReq, map[string]any{"workspaceId": id, "pinned": pinned}, &out)
}

func (c *Client) ArchiveWorkspace(ctx context.Context, id string, removeWorktree, force bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgArchiveWorkspaceReq, map[string]any{"workspaceId": id, "removeWorktree": removeWorktree, "force": force}, &out)
}

// ArchiveWorkspaceWithWorktree archives a workspace and returns once its teardown has run and its worktree is gone, or with an error that says why it stays. An older daemon answers before the removal.
func (c *Client) ArchiveWorkspaceWithWorktree(ctx context.Context, id string, force bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgArchiveWorkspaceReq, map[string]any{"workspaceId": id, "removeWorktree": true, "force": force, "wait": true}, &out)
}

func (c *Client) UndoArchiveWorkspace(ctx context.Context, id string) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgUndoArchiveReq, map[string]string{"workspaceId": id}, &out)
}

func (c *Client) ListLabels(ctx context.Context) ([]protocol.WorkspaceLabel, error) {
	var out []protocol.WorkspaceLabel
	return out, c.Call(ctx, protocol.MsgLabelListReq, nil, &out)
}

func (c *Client) SaveLabel(ctx context.Context, lbl protocol.WorkspaceLabel) (protocol.WorkspaceLabel, error) {
	var out protocol.WorkspaceLabel
	return out, c.Call(ctx, protocol.MsgLabelUpdateReq, lbl, &out)
}

func (c *Client) AssignLabels(ctx context.Context, workspaceID string, labelIDs []string) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgLabelAssignReq, map[string]any{"workspaceId": workspaceID, "labelIds": labelIDs}, &out)
}

func (c *Client) ListSessions(ctx context.Context, workspaceID string, includeArchived bool) ([]protocol.SessionSnapshot, error) {
	var out []protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgFetchSessionsReq, map[string]any{"workspaceId": workspaceID, "includeArchived": includeArchived}, &out)
}

func (c *Client) GetSession(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgFetchSessionReq, map[string]string{"sessionId": sessionID}, &out)
}

func (c *Client) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionSnapshot, error) {
	if len(req.Config.Rules) > 0 && !c.ServerInfo().Features.TaskRules {
		return protocol.SessionSnapshot{}, errRulesUnsupported
	}
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgCreateSessionReq, req, &out)
}

func (c *Client) SendMessage(ctx context.Context, req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgSendSessionMsgReq, req, &out)
}

// SubscribeCreation reads the keyed creation's snapshot (nil when the daemon never saw the key); with follow, later milestones arrive via OnCreationUpdate until it settles.
func (c *Client) SubscribeCreation(ctx context.Context, kind protocol.CreationKind, key string, follow bool) (*protocol.CreationSnapshot, error) {
	var out protocol.CreationSubscribeResponse
	err := c.Call(ctx, protocol.MsgCreationSubscribeReq, protocol.CreationSubscribeRequest{Kind: kind, IdempotencyKey: key, Subscribe: &follow}, &out)
	return out.Snapshot, err
}

func (c *Client) AbortSession(ctx context.Context, sessionID string) error {
	return c.Call(ctx, protocol.MsgAbortSessionReq, map[string]string{"sessionId": sessionID}, nil)
}

func (c *Client) UpdateSession(ctx context.Context, req protocol.UpdateSessionRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgUpdateSessionReq, req, &out)
}

func (c *Client) ArchiveSession(ctx context.Context, sessionID string, archived bool) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgArchiveSessionReq, map[string]any{"sessionId": sessionID, "archived": archived}, &out)
}

func (c *Client) DeleteSession(ctx context.Context, sessionID string) error {
	return c.Call(ctx, protocol.MsgDeleteSessionReq, map[string]string{"sessionId": sessionID}, nil)
}

func (c *Client) RewindSession(ctx context.Context, req protocol.RewindSessionRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgRewindSessionReq, req, &out)
}

func (c *Client) ForkSession(ctx context.Context, req protocol.ForkSessionRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgForkSessionReq, req, &out)
}

func (c *Client) WaitForFinish(ctx context.Context, sessionID string, timeoutMs int) (protocol.WaitForFinishResponse, error) {
	var out protocol.WaitForFinishResponse
	return out, c.Call(ctx, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: sessionID, TimeoutMs: timeoutMs}, &out)
}

// WaitForQueuedMessage is WaitForFinish for the sender of a message that waits in the session's queue: it also ends, with Withdrawn set, once that message is withdrawn. A daemon that does not report this waits as WaitForFinish does.
func (c *Client) WaitForQueuedMessage(ctx context.Context, sessionID, messageID string, timeoutMs int) (protocol.WaitForFinishResponse, error) {
	var out protocol.WaitForFinishResponse
	return out, c.Call(ctx, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: sessionID, TimeoutMs: timeoutMs, QueuedMessageID: messageID}, &out)
}

func (c *Client) FetchTimeline(ctx context.Context, req protocol.FetchTimelineRequest) (protocol.FetchTimelineResponse, error) {
	var out protocol.FetchTimelineResponse
	return out, c.Call(ctx, protocol.MsgFetchTimelineReq, req, &out)
}

func (c *Client) ResolvePermission(ctx context.Context, req protocol.PermissionResponseRequest) error {
	return c.Call(ctx, protocol.MsgPermissionRespReq, req, nil)
}

func (c *Client) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	var out []protocol.ProviderSessionSummary
	return out, c.Call(ctx, protocol.MsgFetchProviderSessionsReq, map[string]string{"cwd": cwd}, &out)
}

func (c *Client) ListProviders(ctx context.Context) ([]protocol.ProviderSnapshotEntry, error) {
	var out []protocol.ProviderSnapshotEntry
	return out, c.Call(ctx, protocol.MsgProvidersListReq, nil, &out)
}

func (c *Client) ListCommands(ctx context.Context) ([]protocol.SlashCommand, error) {
	var out []protocol.SlashCommand
	return out, c.Call(ctx, protocol.MsgListCommandsReq, nil, &out)
}

// --- Git / Checkout ---

func (c *Client) CheckoutStatus(ctx context.Context, cwd, baseBranch string) (protocol.CheckoutStatus, error) {
	var out protocol.CheckoutStatus
	return out, c.Call(ctx, protocol.MsgCheckoutStatusReq, map[string]string{"cwd": cwd, "baseBranch": baseBranch}, &out)
}

func (c *Client) CheckoutDiff(ctx context.Context, req protocol.CheckoutDiffRequest) (protocol.CheckoutDiffResponse, error) {
	var out protocol.CheckoutDiffResponse
	return out, c.Call(ctx, protocol.MsgCheckoutDiffReq, req, &out)
}

func (c *Client) CheckoutCommits(ctx context.Context, req protocol.CheckoutCommitsRequest) ([]protocol.GitCommit, error) {
	var out []protocol.GitCommit
	return out, c.Call(ctx, protocol.MsgCheckoutCommitsReq, req, &out)
}

func (c *Client) CheckoutBranches(ctx context.Context, cwd string) ([]string, error) {
	var out []string
	return out, c.Call(ctx, protocol.MsgCheckoutBranchesReq, map[string]string{"cwd": cwd}, &out)
}

// FolderRepositories lists the git repositories below req.Cwd, and none when that is inside a repository; protocol.IsUnsupportedRPCError(err) means the daemon predates it.
func (c *Client) FolderRepositories(ctx context.Context, req protocol.FolderRepositoriesRequest) (protocol.FolderRepositories, error) {
	var out protocol.FolderRepositories
	return out, c.Call(ctx, protocol.MsgFolderRepositoriesReq, req, &out)
}

func (c *Client) SwitchBranch(ctx context.Context, cwd, branch string, create bool) error {
	return c.Call(ctx, protocol.MsgCheckoutSwitchReq, map[string]any{"cwd": cwd, "branch": branch, "create": create}, nil)
}

func (c *Client) StageFiles(ctx context.Context, cwd string, paths []string) error {
	return c.Call(ctx, protocol.MsgCheckoutStageReq, map[string]any{"cwd": cwd, "paths": paths}, nil)
}

func (c *Client) UnstageFiles(ctx context.Context, cwd string, paths []string) error {
	return c.Call(ctx, protocol.MsgCheckoutUnstageReq, map[string]any{"cwd": cwd, "paths": paths}, nil)
}

func (c *Client) DiscardFiles(ctx context.Context, cwd string, paths []string) error {
	return c.Call(ctx, protocol.MsgCheckoutDiscardReq, map[string]any{"cwd": cwd, "paths": paths}, nil)
}

func (c *Client) Commit(ctx context.Context, cwd, message string) error {
	return c.Call(ctx, protocol.MsgCheckoutCommitReq, map[string]string{"cwd": cwd, "message": message}, nil)
}

func (c *Client) Push(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPushReq, map[string]string{"cwd": cwd}, nil)
}

// ForcePush pushes the current branch with --force-with-lease.
func (c *Client) ForcePush(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPushReq, map[string]any{"cwd": cwd, "force": true}, nil)
}

func (c *Client) Pull(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPullReq, map[string]string{"cwd": cwd}, nil)
}

// PullRebase replays the local commits onto the upstream branch (git pull --rebase).
func (c *Client) PullRebase(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPullReq, map[string]any{"cwd": cwd, "rebase": true}, nil)
}

// CreatePR opens a change request for the checkout at cwd. sessionID names the session that follows it, as one it opened itself, or is empty.
func (c *Client) CreatePR(ctx context.Context, cwd, title, body, base string, draft bool, sessionID string) (*protocol.PullRequestInfo, error) {
	var out protocol.PullRequestInfo
	if err := c.Call(ctx, protocol.MsgCheckoutPRCreateReq, map[string]any{"cwd": cwd, "title": title, "body": body, "base": base, "draft": draft, "sessionId": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) MergePR(ctx context.Context, cwd string, number int) error {
	return c.Call(ctx, protocol.MsgCheckoutPRMergeReq, map[string]any{"cwd": cwd, "number": number}, nil)
}

// MergePRWithMethod merges a pull request with "squash", "merge" or "rebase".
func (c *Client) MergePRWithMethod(ctx context.Context, cwd string, number int, method string) error {
	return c.Call(ctx, protocol.MsgCheckoutPRMergeReq, map[string]any{"cwd": cwd, "number": number, "method": method}, nil)
}

// --- Files ---

func (c *Client) ListFiles(ctx context.Context, cwd, relPath string) ([]protocol.FileEntry, error) {
	var out []protocol.FileEntry
	return out, c.Call(ctx, protocol.MsgFileListReq, map[string]string{"cwd": cwd, "path": relPath}, &out)
}

func (c *Client) ReadFile(ctx context.Context, cwd, relPath string) (protocol.FileReadResponse, error) {
	var out protocol.FileReadResponse
	return out, c.Call(ctx, protocol.MsgFileReadReq, map[string]string{"cwd": cwd, "path": relPath}, &out)
}

func (c *Client) WriteFile(ctx context.Context, cwd, relPath, content string) error {
	return c.Call(ctx, protocol.MsgFileWriteReq, map[string]string{"cwd": cwd, "path": relPath, "content": content}, nil)
}

// DeleteFile deletes a file or a folder for good.
func (c *Client) DeleteFile(ctx context.Context, cwd, relPath string) error {
	return c.Call(ctx, protocol.MsgFileDeleteReq, protocol.FileDeleteRequest{Cwd: cwd, Path: relPath}, nil)
}

// ErrTrashUnsupported is TrashFile's error for a host that would delete the file for good instead.
var ErrTrashUnsupported = errors.New("this host cannot move files to a trash")

// TrashFile moves a file or a folder to the trash of the host.
func (c *Client) TrashFile(ctx context.Context, cwd, relPath string) (protocol.FileDeleteResult, error) {
	var out protocol.FileDeleteResult
	if !c.ServerInfo().Features.Trash {
		return out, ErrTrashUnsupported
	}
	return out, c.Call(ctx, protocol.MsgFileDeleteReq, protocol.FileDeleteRequest{Cwd: cwd, Path: relPath, Trash: true}, &out)
}

// RestoreFile puts back what TrashFile moved to the trash.
func (c *Client) RestoreFile(ctx context.Context, cwd, undoID string) error {
	return c.Call(ctx, protocol.MsgFileRestoreReq, protocol.FileRestoreRequest{Cwd: cwd, UndoID: undoID}, nil)
}

func (c *Client) RenameFile(ctx context.Context, cwd, oldPath, newPath string) error {
	return c.Call(ctx, protocol.MsgFileRenameReq, map[string]string{"cwd": cwd, "oldPath": oldPath, "newPath": newPath}, nil)
}

// --- Terminals + io.ReadWriteCloser bridge for NSGo ui/terminal ---

func (c *Client) ListTerminals(ctx context.Context, workspaceID string) ([]protocol.TerminalInfo, error) {
	var out []protocol.TerminalInfo
	return out, c.Call(ctx, protocol.MsgTerminalListReq, map[string]string{"workspaceId": workspaceID}, &out)
}

func (c *Client) CreateTerminal(ctx context.Context, req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error) {
	var out protocol.TerminalInfo
	return out, c.Call(ctx, protocol.MsgTerminalCreateReq, req, &out)
}

func (c *Client) KillTerminal(ctx context.Context, terminalID string) error {
	return c.Call(ctx, protocol.MsgTerminalKillReq, map[string]string{"terminalId": terminalID}, nil)
}

func (c *Client) CaptureTerminal(ctx context.Context, terminalID string) (string, error) {
	var out struct {
		Output string `json:"output"`
	}
	return out.Output, c.Call(ctx, protocol.MsgTerminalCaptureReq, map[string]string{"terminalId": terminalID}, &out)
}

const (
	// terminalReadBacklog is how much output may wait for a terminal that is slow to read it, more than a snapshot of a screen and its scrollback takes.
	terminalReadBacklog = 16 << 20
	// terminalReset (RIS) makes a terminal fresh again, which a snapshot starts from.
	terminalReset = "\x1bc"
)

// TerminalConn adapts a daemon binary terminal slot to io.ReadWriteCloser for NSGo's base/terminal.Options.Conn.
type TerminalConn struct {
	client *Client
	Info   protocol.TerminalInfo
	pr     *io.PipeReader
	pw     *io.PipeWriter

	mu   sync.Mutex
	cond *sync.Cond // the queue, behind or closed changed
	// queue is the output that was not read yet, of queued bytes. A reader that falls behind by more than terminalReadBacklog loses it and gets the screen again.
	queue  [][]byte
	queued int
	behind bool
	closed bool
}

func newTerminalConn(c *Client) *TerminalConn {
	t := &TerminalConn{client: c}
	t.pr, t.pw = io.Pipe()
	t.cond = sync.NewCond(&t.mu)
	return t
}

// OpenTerminalConn attaches to terminalID and returns a streaming TerminalConn.
func (c *Client) OpenTerminalConn(ctx context.Context, terminalID string) (*TerminalConn, error) {
	t := newTerminalConn(c)
	if _, err := c.roundTripThen(ctx, protocol.MsgTerminalAttachReq, map[string]string{"terminalId": terminalID}, t.attached); err != nil {
		_ = t.Close()
		return nil, err
	}
	go t.pump()
	return t, nil
}

// attached takes the slot of the reply to the attach request. The terminal's screen follows the reply, and what came before it belongs to an earlier attachment.
func (t *TerminalConn) attached(sm protocol.SessionMessage) {
	var info protocol.TerminalInfo
	if sm.Type == protocol.MsgRPCError || json.Unmarshal(sm.Data, &info) != nil {
		return
	}
	t.client.mu.Lock()
	defer t.client.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.Info = info
		t.client.termSlots[info.Slot] = t
	}
}

// attachedAgain starts the terminal over with the screen that follows the reply.
func (t *TerminalConn) attachedAgain(sm protocol.SessionMessage) {
	if sm.Type == protocol.MsgRPCError {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.queue, t.queued, t.behind = [][]byte{[]byte(terminalReset)}, len(terminalReset), false
}

// push queues output for the reader without waiting for it, as it runs on the connection's read loop.
func (t *TerminalConn) push(data []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.behind {
		return
	}
	if t.queued+len(data) > terminalReadBacklog {
		t.queue, t.queued, t.behind = nil, 0, true
	} else {
		t.queue = append(t.queue, data)
		t.queued += len(data)
	}
	t.cond.Signal()
}

// next waits for output, or for the reader to have fallen behind, which it reports with nil. ok is false once the connection closed.
func (t *TerminalConn) next() (data []byte, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.queue) == 0 && !t.behind && !t.closed {
		t.cond.Wait()
	}
	if t.closed || t.behind {
		return nil, !t.closed
	}
	data, t.queue = t.queue[0], t.queue[1:]
	t.queued -= len(data)
	return data, true
}

// pump hands the output to the reader.
func (t *TerminalConn) pump() {
	for {
		data, ok := t.next()
		if !ok {
			return
		}
		if data != nil {
			if _, err := t.pw.Write(data); err != nil {
				return
			}
			continue
		}
		t.client.mu.RLock()
		current := t.client.termSlots[t.Info.Slot] == t
		t.client.mu.RUnlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var err error
		if current {
			_, err = t.client.roundTripThen(ctx, protocol.MsgTerminalAttachReq, map[string]string{"terminalId": t.Info.ID}, t.attachedAgain)
		}
		cancel()
		// Another TerminalConn shows the terminal, or it is gone: the reader is to open it again rather than show a screen that stands still.
		if !current || err != nil {
			_ = t.Close()
			return
		}
	}
}

func (t *TerminalConn) Read(p []byte) (int, error) {
	return t.pr.Read(p)
}

func (t *TerminalConn) Write(p []byte) (int, error) {
	frame := protocol.EncodeTerminalFrame(protocol.TerminalOpInput, t.Info.Slot, p)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := t.client.writeRaw(ctx, websocket.MessageBinary, frame); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize sends a resize frame for this terminal slot (matches base/terminal Conn interface: cols, rows).
func (t *TerminalConn) Resize(cols, rows int) error {
	frame, err := protocol.EncodeTerminalResize(t.Info.Slot, rows, cols, "update")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return t.client.writeRaw(ctx, websocket.MessageBinary, frame)
}

func (t *TerminalConn) closeLocal() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.cond.Broadcast()
	t.mu.Unlock()
	_ = t.pw.Close()
	_ = t.pr.Close()
}

// UploadFile streams raw file bytes over the binary file transfer protocol into cwd/relPath.
func (c *Client) UploadFile(ctx context.Context, cwd, relPath, mimeType string, data []byte) error {
	_, err := c.upload(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, MimeType: mimeType}, data)
	return err
}

// SaveFileData is SaveFile for content that need not be text. It fails on a host that would overwrite the file without checking its version.
func (c *Client) SaveFileData(ctx context.Context, cwd, relPath string, data []byte, expectedRevision string) (protocol.FileSaveResult, error) {
	var out protocol.FileSaveResult
	if !c.ServerInfo().Features.SaveFileData {
		return out, ErrSaveFileDataUnsupported
	}
	answer, err := c.upload(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Save: true, ExpectedRevision: expectedRevision}, data)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(answer, &out)
}

// ErrSaveFileDataUnsupported is SaveFileData's error for a host whose Kaji is too old.
var ErrSaveFileDataUnsupported = errors.New("the host's Kaji is too old to save this kind of file")

// AddFile adds the size bytes that r gives to the workspace cwd as the new file relPath, or next to what is there already under the next free name, and returns its path. sent, when not nil, hears how much is on its way.
func (c *Client) AddFile(ctx context.Context, cwd, relPath string, r io.Reader, size int64, executable bool, sent func(int64)) (string, error) {
	return c.addEntry(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Size: size, Executable: executable}, r, sent)
}

// AddFolder adds an empty folder to the workspace cwd, as AddFile adds a file.
func (c *Client) AddFolder(ctx context.Context, cwd, relPath string) (string, error) {
	return c.addEntry(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Folder: true}, nil, nil)
}

// ErrAddFilesUnsupported is AddFile's error for a host whose Kaji is too old.
var ErrAddFilesUnsupported = errors.New("the host's Kaji is too old to add files without replacing others")

func (c *Client) addEntry(ctx context.Context, begin protocol.FileBeginMeta, r io.Reader, sent func(int64)) (string, error) {
	if !c.ServerInfo().Features.AddFiles {
		return "", ErrAddFilesUnsupported
	}
	begin.Add = true
	answer, err := c.uploadFrom(ctx, begin, r, sent)
	if err != nil {
		return "", err
	}
	var out protocol.FileAddResult
	err = json.Unmarshal(answer, &out)
	return out.Path, err
}

// upload sends data as begin describes and returns what the daemon's end frame carries.
func (c *Client) upload(ctx context.Context, begin protocol.FileBeginMeta, data []byte) ([]byte, error) {
	begin.Size = int64(len(data))
	return c.uploadFrom(ctx, begin, bytes.NewReader(data), nil)
}

// uploadFrom sends the begin.Size bytes that r gives. The daemon may refuse them while they are on their way, which ends the upload early.
func (c *Client) uploadFrom(ctx context.Context, begin protocol.FileBeginMeta, r io.Reader, sent func(int64)) ([]byte, error) {
	sid := c.nextStreamID.Add(1)
	fs := &pendingFileStream{ch: make(chan protocol.FileTransferFrame, 8)}
	c.mu.Lock()
	c.fileStreams[sid] = fs
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.fileStreams, sid)
		c.mu.Unlock()
	}()

	begin.Direction = "upload"
	meta, err := json.Marshal(begin)
	if err != nil {
		return nil, err
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, sid, meta)); err != nil {
		return nil, err
	}
	answer := func(frame protocol.FileTransferFrame, ok bool) ([]byte, error) {
		if !ok {
			return nil, errors.New("connection closed during upload")
		}
		if frame.Opcode == protocol.FileOpError {
			return nil, errors.New(string(frame.Payload))
		}
		return frame.Payload, nil
	}
	end := protocol.EncodeFileTransferFrame(protocol.FileOpEnd, sid, nil)
	// A new file has its place already, so one that is given up has to be ended: too short, it is removed.
	giveUp := func(err error) ([]byte, error) {
		if begin.Add {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = c.writeRaw(ctx, websocket.MessageBinary, end)
		}
		return nil, err
	}
	buf := make([]byte, min(begin.Size, protocol.FileTransferChunkSize))
	for off := int64(0); off < begin.Size; {
		select {
		case frame, ok := <-fs.ch:
			return answer(frame, ok)
		default:
		}
		n, err := io.ReadFull(r, buf[:min(begin.Size-off, int64(len(buf)))])
		if err != nil {
			return giveUp(err)
		}
		if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpChunk, sid, buf[:n])); err != nil {
			return giveUp(err)
		}
		if off += int64(n); sent != nil {
			sent(off)
		}
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, end); err != nil {
		return giveUp(err)
	}
	select {
	case frame, ok := <-fs.ch:
		return answer(frame, ok)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// DownloadFile streams raw file bytes over the binary file transfer protocol from cwd/relPath.
func (c *Client) DownloadFile(ctx context.Context, cwd, relPath string) ([]byte, error) {
	data, _, err := c.download(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath})
	return data, err
}

// DownloadFileRange reads up to length bytes of cwd/relPath from offset on, at most protocol.MaxFileDownloadBytes, and returns the size of the whole file with them. The host has to advertise ServerFeatures.FileRanges.
func (c *Client) DownloadFileRange(ctx context.Context, cwd, relPath string, offset, length int64) (data []byte, size int64, err error) {
	return c.download(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Offset: offset, Length: length})
}

// DownloadFileVersion downloads the version of cwd/relPath with the given blob id, as a CheckoutDiffFile names them.
func (c *Client) DownloadFileVersion(ctx context.Context, cwd, relPath, blob string) ([]byte, error) {
	data, _, err := c.download(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Blob: blob})
	return data, err
}

// DownloadToolPicture downloads the picture id that a tool returned in a session. One with a side longer than maxSide comes smaller, unless maxSide is 0.
func (c *Client) DownloadToolPicture(ctx context.Context, sessionID, id string, maxSide int) ([]byte, error) {
	data, _, err := c.download(ctx, protocol.FileBeginMeta{SessionID: sessionID, Picture: id, MaxSide: maxSide})
	return data, err
}

func (c *Client) download(ctx context.Context, begin protocol.FileBeginMeta) (out []byte, size int64, err error) {
	sid := c.nextStreamID.Add(1)
	// Frames that find no room are dropped, so there is room for the largest file with its begin and end frames.
	fs := &pendingFileStream{ch: make(chan protocol.FileTransferFrame, protocol.MaxFileDownloadBytes/protocol.FileTransferChunkSize+2)}
	c.mu.Lock()
	c.fileStreams[sid] = fs
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.fileStreams, sid)
		c.mu.Unlock()
	}()

	begin.Direction = "download"
	meta, err := json.Marshal(begin)
	if err != nil {
		return nil, 0, err
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, sid, meta)); err != nil {
		return nil, 0, err
	}
	for {
		select {
		case frame, ok := <-fs.ch:
			if !ok {
				return nil, 0, errors.New("connection closed during download")
			}
			switch frame.Opcode {
			case protocol.FileOpBegin:
				if out == nil && len(frame.Payload) > 0 {
					var bm protocol.FileBeginMeta
					if json.Unmarshal(frame.Payload, &bm) == nil {
						size = bm.Size
						room := size
						if begin.Length > 0 {
							room = min(size, begin.Length)
						}
						if room > 0 && room <= protocol.MaxFileDownloadBytes {
							out = make([]byte, 0, int(room))
						}
					}
				}
			case protocol.FileOpError:
				return nil, 0, errors.New(string(frame.Payload))
			case protocol.FileOpChunk:
				out = append(out, frame.Payload...)
			case protocol.FileOpEnd:
				return out, size, nil
			}
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		}
	}
}

// Stash runs git stash push / pop / list in cwd.
func (c *Client) Stash(ctx context.Context, cwd, action, message string) (string, error) {
	var resp struct {
		Output string `json:"output"`
	}
	err := c.Call(ctx, protocol.MsgCheckoutStashReq, map[string]string{
		"cwd":     cwd,
		"action":  action,
		"message": message,
	}, &resp)
	return resp.Output, err
}

// ScheduleRuns fetches recent run history for a schedule.
func (c *Client) ScheduleRuns(ctx context.Context, scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	var out []protocol.ScheduleRun
	err := c.Call(ctx, protocol.MsgScheduleLogsReq, map[string]any{
		"scheduleId": scheduleID,
		"limit":      limit,
	}, &out)
	return out, err
}

func (t *TerminalConn) Close() error {
	t.client.mu.Lock()
	if cur, ok := t.client.termSlots[t.Info.Slot]; ok && cur == t {
		delete(t.client.termSlots, t.Info.Slot)
	}
	t.closeLocal()
	t.client.mu.Unlock()
	return nil
}

// --- Scripts ---

// ListScripts lists a workspace's scripts. configErr says what is wrong with its kaji.yaml, in which case only the scripts still running are listed.
func (c *Client) ListScripts(ctx context.Context, workspaceID, cwd string) (list []protocol.ScriptStatus, configErr string, err error) {
	resp, err := c.roundTrip(ctx, protocol.MsgScriptListReq, map[string]string{"workspaceId": workspaceID, "cwd": cwd})
	if err != nil {
		return nil, "", err
	}
	if len(resp.Data) > 0 {
		err = json.Unmarshal(resp.Data, &list)
	}
	return list, resp.Error, err
}

// RunningScripts lists the scripts that run in every workspace, without their output. An older daemon, which cannot say, gives none.
func (c *Client) RunningScripts(ctx context.Context) ([]protocol.ScriptStatus, error) {
	if !c.ServerInfo().Features.RunningScripts {
		return nil, nil
	}
	var out []protocol.ScriptStatus
	return out, c.Call(ctx, protocol.MsgScriptRunningReq, nil, &out)
}

// ScriptOutput reads what a script's current or last run wrote from req.Offset on.
func (c *Client) ScriptOutput(ctx context.Context, req protocol.ScriptOutputRequest) (protocol.ScriptOutputResponse, error) {
	var out protocol.ScriptOutputResponse
	if !c.ServerInfo().Features.ScriptOutput {
		return out, errors.New("this daemon cannot follow the output of a script; update it")
	}
	return out, c.Call(ctx, protocol.MsgScriptOutputReq, req, &out)
}

func (c *Client) StartScript(ctx context.Context, workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error) {
	var out protocol.ScriptStatus
	return out, c.Call(ctx, protocol.MsgScriptStartReq, map[string]string{"workspaceId": workspaceID, "cwd": cwd, "scriptId": scriptID}, &out)
}

// StopScriptRun stops only the instance whose log is displayed.
func (c *Client) StopScriptRun(ctx context.Context, st protocol.ScriptStatus) error {
	if !c.ServerInfo().Features.ScriptRunTarget || st.StartedAt == nil {
		return errors.New("this daemon cannot target a specific script run")
	}
	return c.Call(ctx, protocol.MsgScriptStopReq, map[string]any{"workspaceId": st.WorkspaceID, "cwd": st.Cwd, "scriptId": st.ScriptID, "startedAt": st.StartedAt}, nil)
}

// StopScript stops a script of a workspace, or of the directory cwd when that is no workspace.
func (c *Client) StopScript(ctx context.Context, workspaceID, cwd, scriptID string) error {
	return c.Call(ctx, protocol.MsgScriptStopReq, map[string]string{"workspaceId": workspaceID, "cwd": cwd, "scriptId": scriptID}, nil)
}

// --- Schedules ---

func (c *Client) ListSchedules(ctx context.Context) ([]protocol.Schedule, error) {
	var out []protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleListReq, nil, &out)
}

func (c *Client) CreateSchedule(ctx context.Context, sc protocol.Schedule) (protocol.Schedule, error) {
	var out protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleCreateReq, sc, &out)
}

func (c *Client) UpdateSchedule(ctx context.Context, sc protocol.Schedule) (protocol.Schedule, error) {
	var out protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleUpdateReq, sc, &out)
}

func (c *Client) DeleteSchedule(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgScheduleDeleteReq, map[string]string{"scheduleId": id}, nil)
}

func (c *Client) RunScheduleOnce(ctx context.Context, id string) (protocol.ScheduleRun, error) {
	var out protocol.ScheduleRun
	return out, c.Call(ctx, protocol.MsgScheduleRunOnceReq, map[string]string{"scheduleId": id}, &out)
}

func (c *Client) ScheduleLogs(ctx context.Context, id string, limit int) ([]protocol.ScheduleRun, error) {
	var out []protocol.ScheduleRun
	return out, c.Call(ctx, protocol.MsgScheduleLogsReq, map[string]any{"scheduleId": id, "limit": limit}, &out)
}

// --- Plugins ---

func (c *Client) ListPlugins(ctx context.Context) ([]protocol.PluginManifest, error) {
	var out []protocol.PluginManifest
	return out, c.Call(ctx, protocol.MsgPluginListReq, nil, &out)
}

func (c *Client) InstallPluginDir(ctx context.Context, path string) (protocol.PluginManifest, error) {
	var out protocol.PluginManifest
	return out, c.Call(ctx, protocol.MsgPluginInstallReq, map[string]string{"path": path}, &out)
}

func (c *Client) TogglePlugin(ctx context.Context, id string, enabled bool) (protocol.PluginManifest, error) {
	var out protocol.PluginManifest
	return out, c.Call(ctx, protocol.MsgPluginToggleReq, map[string]any{"pluginId": id, "enabled": enabled}, &out)
}

func (c *Client) RemovePlugin(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgPluginRemoveReq, map[string]string{"pluginId": id}, nil)
}

// --- Daemon ---

func (c *Client) DaemonStatus(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	return out, c.Call(ctx, protocol.MsgDaemonStatusReq, nil, &out)
}

func (c *Client) GetDaemonConfig(ctx context.Context) (protocol.DaemonConfig, error) {
	var out protocol.DaemonConfig
	return out, c.Call(ctx, protocol.MsgDaemonConfigGetReq, nil, &out)
}

func (c *Client) SetDaemonConfig(ctx context.Context, cfg protocol.DaemonConfig) (protocol.DaemonConfig, error) {
	var out protocol.DaemonConfig
	return out, c.Call(ctx, protocol.MsgDaemonConfigSetReq, cfg, &out)
}

func (c *Client) Tailnet(ctx context.Context, req protocol.TailnetRequest) (protocol.TailnetStatus, error) {
	var out protocol.TailnetStatus
	return out, c.Call(ctx, protocol.MsgTailnetReq, req, &out)
}

func (c *Client) GetPairingOffer(ctx context.Context) (protocol.PairingOffer, error) {
	var out protocol.PairingOffer
	return out, c.Call(ctx, protocol.MsgDaemonPairingReq, nil, &out)
}

var errRulesUnsupported = errors.New("update the daemon to use task rules")
