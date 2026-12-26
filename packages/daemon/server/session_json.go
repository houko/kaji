//go:build !js

package server

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const hexDigits = "0123456789abcdef"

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

// appendJSONString appends s encoded as a JSON string matching Go's encoding/json default
// escapeHTML=true rules without reflection or interface boxing.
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

func appendJSONTime(dst []byte, t time.Time) ([]byte, bool) {
	if y := t.Year(); y < 0 || y >= 10000 {
		return dst, false
	}
	dst = append(dst, '"')
	dst = t.AppendFormat(dst, time.RFC3339Nano)
	return append(dst, '"'), true
}

func appendJSONStringMap(dst []byte, m map[string]string) []byte {
	dst = append(dst, '{')
	n := len(m)
	if n == 1 {
		for k, v := range m {
			dst = appendJSONString(dst, k)
			dst = append(dst, ':')
			dst = appendJSONString(dst, v)
		}
		return append(dst, '}')
	}
	var stackKeys [8]string
	var keys []string
	if n <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]string, 0, n)
	}
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for i, k := range keys {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONString(dst, k)
		dst = append(dst, ':')
		dst = appendJSONString(dst, m[k])
	}
	return append(dst, '}')
}

// Field-count guards ensure that adding fields to protocol structs safely falls back to encoding/json.
var (
	timelineItemFastEncode    = reflect.TypeOf(protocol.TimelineItem{}).NumField() == 38
	timelineRowFastEncode     = reflect.TypeOf(protocol.TimelineRow{}).NumField() == 6
	streamEventFastEncode     = reflect.TypeOf(protocol.SessionStreamEvent{}).NumField() == 12
	fetchTimelineFastEncode   = reflect.TypeOf(protocol.FetchTimelineResponse{}).NumField() == 13
	sessionSnapshotFastEncode = reflect.TypeOf(protocol.SessionSnapshot{}).NumField() == 55
	connectedClientFastEncode = reflect.TypeOf(protocol.ConnectedClient{}).NumField() == 14
)

func appendTimelineItemJSONFast(dst []byte, it *protocol.TimelineItem) ([]byte, bool) {
	if !timelineItemFastEncode ||
		len(it.Attachments) > 0 ||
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
	return append(dst, '}'), true
}

func appendTimelineRowJSONFast(dst []byte, r *protocol.TimelineRow) ([]byte, bool) {
	if !timelineRowFastEncode {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"sessionId":`...)
	dst = appendJSONString(dst, r.SessionID)
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendInt(dst, int64(r.Epoch), 10)
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, r.Sequence, 10)
	if r.Retired {
		dst = append(dst, `,"retired":true`...)
	}
	dst = append(dst, `,"timestamp":`...)
	if dst, ok = appendJSONTime(dst, r.Timestamp); !ok {
		return dst, false
	}
	dst = append(dst, `,"item":`...)
	if dst, ok = appendTimelineItemJSONFast(dst, &r.Item); !ok {
		return dst, false
	}
	return append(dst, '}'), true
}

func appendSessionStreamEventJSONFast(dst []byte, ev *protocol.SessionStreamEvent) ([]byte, bool) {
	if !streamEventFastEncode || ev.Permission != nil || ev.Question != nil || ev.Usage != nil {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"type":`...)
	dst = appendJSONString(dst, string(ev.Type))
	dst = append(dst, `,"sessionId":`...)
	dst = appendJSONString(dst, ev.SessionID)
	if ev.TurnID != "" {
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONString(dst, ev.TurnID)
	}
	if ev.Row != nil {
		dst = append(dst, `,"row":`...)
		if dst, ok = appendTimelineRowJSONFast(dst, ev.Row); !ok {
			return dst, false
		}
	}
	if ev.Delta != "" {
		dst = append(dst, `,"delta":`...)
		dst = appendJSONString(dst, ev.Delta)
	}
	if ev.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendJSONString(dst, ev.Error)
	}
	if ev.Reason != "" {
		dst = append(dst, `,"reason":`...)
		dst = appendJSONString(dst, ev.Reason)
	}
	dst = append(dst, `,"timestamp":`...)
	if dst, ok = appendJSONTime(dst, ev.Timestamp); !ok {
		return dst, false
	}
	if ev.SubagentID != "" {
		dst = append(dst, `,"subagentId":`...)
		dst = appendJSONString(dst, ev.SubagentID)
	}
	return append(dst, '}'), true
}

func appendTimelineCursorJSON(dst []byte, cur *protocol.TimelineCursor) []byte {
	dst = append(dst, `{"epoch":`...)
	dst = strconv.AppendInt(dst, int64(cur.Epoch), 10)
	dst = append(dst, `,"seq":`...)
	dst = strconv.AppendInt(dst, cur.Seq, 10)
	return append(dst, '}')
}

func appendFetchTimelineResponseJSONFast(dst []byte, resp *protocol.FetchTimelineResponse) ([]byte, bool) {
	if !fetchTimelineFastEncode || len(resp.RetiredSequences) > 0 {
		return dst, false
	}
	dst = append(dst, `{"sessionId":`...)
	dst = appendJSONString(dst, resp.SessionID)
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendInt(dst, int64(resp.Epoch), 10)
	dst = append(dst, `,"rows":`...)
	if resp.Rows == nil {
		dst = append(dst, "null"...)
	} else {
		dst = append(dst, '[')
		for i := range resp.Rows {
			if i > 0 {
				dst = append(dst, ',')
			}
			var ok bool
			dst, ok = appendTimelineRowJSONFast(dst, &resp.Rows[i])
			if !ok {
				return dst, false
			}
		}
		dst = append(dst, ']')
	}
	if resp.HasMore {
		dst = append(dst, `,"hasMore":true`...)
	} else {
		dst = append(dst, `,"hasMore":false`...)
	}
	dst = append(dst, `,"lastSequence":`...)
	dst = strconv.AppendInt(dst, resp.LastSequence, 10)
	if resp.Direction != "" {
		dst = append(dst, `,"direction":`...)
		dst = appendJSONString(dst, string(resp.Direction))
	}
	if resp.Reset {
		dst = append(dst, `,"reset":true`...)
	}
	if resp.StaleCursor {
		dst = append(dst, `,"staleCursor":true`...)
	}
	if resp.StartCursor != nil {
		dst = append(dst, `,"startCursor":`...)
		dst = appendTimelineCursorJSON(dst, resp.StartCursor)
	}
	if resp.EndCursor != nil {
		dst = append(dst, `,"endCursor":`...)
		dst = appendTimelineCursorJSON(dst, resp.EndCursor)
	}
	if resp.HasOlder {
		dst = append(dst, `,"hasOlder":true`...)
	}
	if resp.HasNewer {
		dst = append(dst, `,"hasNewer":true`...)
	}
	if len(resp.RetiredSequences) > 0 {
		dst = append(dst, `,"retiredSequences":[`...)
		for i, seq := range resp.RetiredSequences {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = strconv.AppendInt(dst, seq, 10)
		}
		dst = append(dst, ']')
	}
	return append(dst, '}'), true
}

func appendSessionSnapshotJSONFast(dst []byte, a *protocol.SessionSnapshot) ([]byte, bool) {
	if !sessionSnapshotFastEncode ||
		len(a.Rules) > 0 ||
		a.Persistence != nil ||
		a.Usage != nil ||
		len(a.Metrics) > 0 ||
		len(a.PendingPermissions) > 0 ||
		len(a.PendingQuestions) > 0 ||
		len(a.QueuedMessages) > 0 ||
		len(a.ProviderOptions) > 0 ||
		len(a.BackgroundWork) > 0 ||
		len(a.ProviderSubagents) > 0 ||
		a.WaitingOn != nil ||
		a.UsageLimit != nil ||
		a.Goal != nil ||
		a.Limits != nil ||
		a.Recap != nil ||
		a.MoveProposal != nil ||
		len(a.RuleProposals) > 0 ||
		a.AutoCompact != nil ||
		len(a.PermissionRules) > 0 ||
		len(a.LaterMessages) > 0 {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"id":`...)
	dst = appendJSONString(dst, a.ID)
	dst = append(dst, `,"workspaceId":`...)
	dst = appendJSONString(dst, a.WorkspaceID)
	if a.ProjectID != "" {
		dst = append(dst, `,"projectId":`...)
		dst = appendJSONString(dst, a.ProjectID)
	}
	dst = append(dst, `,"cwd":`...)
	dst = appendJSONString(dst, a.Cwd)
	dst = append(dst, `,"title":`...)
	dst = appendJSONString(dst, a.Title)
	if a.TitleSource != "" {
		dst = append(dst, `,"titleSource":`...)
		dst = appendJSONString(dst, string(a.TitleSource))
	}
	dst = append(dst, `,"provider":`...)
	dst = appendJSONString(dst, a.Provider)
	if a.Model != "" {
		dst = append(dst, `,"model":`...)
		dst = appendJSONString(dst, a.Model)
	}
	if a.Mode != "" {
		dst = append(dst, `,"mode":`...)
		dst = appendJSONString(dst, a.Mode)
	}
	if a.ThinkingOption != "" {
		dst = append(dst, `,"thinkingOption":`...)
		dst = appendJSONString(dst, a.ThinkingOption)
	}
	dst = append(dst, `,"status":`...)
	dst = appendJSONString(dst, string(a.Status))
	if a.ActiveTurnID != "" {
		dst = append(dst, `,"activeTurnId":`...)
		dst = appendJSONString(dst, a.ActiveTurnID)
	}
	if a.ParentSessionID != "" {
		dst = append(dst, `,"parentSessionId":`...)
		dst = appendJSONString(dst, a.ParentSessionID)
	}
	if a.Archived {
		dst = append(dst, `,"archived":true`...)
	}
	if a.AttentionRequired {
		dst = append(dst, `,"attentionRequired":true`...)
	}
	if a.AttentionReason != "" {
		dst = append(dst, `,"attentionReason":`...)
		dst = appendJSONString(dst, a.AttentionReason)
	}
	if a.AttentionTimestamp != nil {
		dst = append(dst, `,"attentionTimestamp":`...)
		if dst, ok = appendJSONTime(dst, *a.AttentionTimestamp); !ok {
			return dst, false
		}
	}
	if a.LastError != "" {
		dst = append(dst, `,"lastError":`...)
		dst = appendJSONString(dst, a.LastError)
	}
	if len(a.Labels) > 0 {
		dst = append(dst, `,"labels":`...)
		dst = appendJSONStringMap(dst, a.Labels)
	}
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendInt(dst, int64(a.Epoch), 10)
	dst = append(dst, `,"lastSequence":`...)
	dst = strconv.AppendInt(dst, a.LastSequence, 10)
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, a.Sequence, 10)
	dst = append(dst, `,"createdAt":`...)
	if dst, ok = appendJSONTime(dst, a.CreatedAt); !ok {
		return dst, false
	}
	dst = append(dst, `,"updatedAt":`...)
	if dst, ok = appendJSONTime(dst, a.UpdatedAt); !ok {
		return dst, false
	}
	if a.TurnStartedAt != nil {
		dst = append(dst, `,"turnStartedAt":`...)
		if dst, ok = appendJSONTime(dst, *a.TurnStartedAt); !ok {
			return dst, false
		}
	}
	if a.Activity != "" {
		dst = append(dst, `,"activity":`...)
		dst = appendJSONString(dst, string(a.Activity))
	}
	if a.LastUserText != "" {
		dst = append(dst, `,"lastUserText":`...)
		dst = appendJSONString(dst, a.LastUserText)
	}
	if a.LastAssistantText != "" {
		dst = append(dst, `,"lastAssistantText":`...)
		dst = appendJSONString(dst, a.LastAssistantText)
	}
	if a.SideChatOf != "" {
		dst = append(dst, `,"sideChatOf":`...)
		dst = appendJSONString(dst, a.SideChatOf)
	}
	if a.CompactionCount != 0 {
		dst = append(dst, `,"compactionCount":`...)
		dst = strconv.AppendInt(dst, int64(a.CompactionCount), 10)
	}
	if a.Muted {
		dst = append(dst, `,"muted":true`...)
	}
	if a.MutedUntil != nil {
		dst = append(dst, `,"mutedUntil":`...)
		if dst, ok = appendJSONTime(dst, *a.MutedUntil); !ok {
			return dst, false
		}
	}
	if a.ProfileID != "" {
		dst = append(dst, `,"profileId":`...)
		dst = appendJSONString(dst, a.ProfileID)
	}
	if a.ProfileName != "" {
		dst = append(dst, `,"profileName":`...)
		dst = appendJSONString(dst, a.ProfileName)
	}
	if a.WorkFolder != "" {
		dst = append(dst, `,"workFolder":`...)
		dst = appendJSONString(dst, a.WorkFolder)
	}
	return append(dst, '}'), true
}

// appendConnectedClientSplitJSON appends a ConnectedClient JSON object into dst and returns
// the byte offset of the `"isCurrentSession":` boolean value so callers can emit both
// `false` (normal) and `true` (current observer) without re-marshaling.
func appendConnectedClientSplitJSON(dst []byte, cc *protocol.ConnectedClient) (out []byte, boolOff int, ok bool) {
	if !connectedClientFastEncode {
		return dst, 0, false
	}
	dst = append(dst, `{"sessionId":`...)
	dst = appendJSONString(dst, cc.SessionID)
	if cc.ClientID != "" {
		dst = append(dst, `,"clientId":`...)
		dst = appendJSONString(dst, cc.ClientID)
	}
	if cc.Name != "" {
		dst = append(dst, `,"name":`...)
		dst = appendJSONString(dst, cc.Name)
	}
	if cc.Platform != "" {
		dst = append(dst, `,"platform":`...)
		dst = appendJSONString(dst, cc.Platform)
	}
	if cc.ClientType != "" {
		dst = append(dst, `,"clientType":`...)
		dst = appendJSONString(dst, string(cc.ClientType))
	}
	if cc.AppVersion != "" {
		dst = append(dst, `,"appVersion":`...)
		dst = appendJSONString(dst, cc.AppVersion)
	}
	dst = append(dst, `,"principalId":`...)
	dst = appendJSONString(dst, cc.PrincipalID)
	if cc.PrincipalName != "" {
		dst = append(dst, `,"principalName":`...)
		dst = appendJSONString(dst, cc.PrincipalName)
	}
	dst = append(dst, `,"transport":`...)
	dst = appendJSONString(dst, cc.Transport)
	if cc.RemoteAddr != "" {
		dst = append(dst, `,"remoteAddr":`...)
		dst = appendJSONString(dst, cc.RemoteAddr)
	}
	dst = append(dst, `,"permissions":`...)
	if cc.Permissions == nil {
		dst = append(dst, "null"...)
	} else {
		dst = append(dst, '[')
		for i, p := range cc.Permissions {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendJSONString(dst, string(p))
		}
		dst = append(dst, ']')
	}
	dst = append(dst, `,"connectedAt":`...)
	if dst, ok = appendJSONTime(dst, cc.ConnectedAt); !ok {
		return dst, 0, false
	}
	dst = append(dst, `,"isCurrentSession":`...)
	boolOff = len(dst)
	dst = append(dst, "false"...)
	if cc.ViaHostLink {
		dst = append(dst, `,"viaHostLink":true`...)
	}
	dst = append(dst, '}')
	return dst, boolOff, true
}

// --- Zero-reflection ClientHeartbeat JSON decoder ---

func parse2DigitsBytes(b []byte, i int) (int, bool) {
	c0, c1 := b[i]-'0', b[i+1]-'0'
	if c0 > 9 || c1 > 9 {
		return 0, false
	}
	return int(c0)*10 + int(c1), true
}

func parse4DigitsBytes(b []byte, i int) (int, bool) {
	hi, ok1 := parse2DigitsBytes(b, i)
	lo, ok2 := parse2DigitsBytes(b, i+2)
	if !ok1 || !ok2 {
		return 0, false
	}
	return hi*100 + lo, true
}

func parseRFC3339UTCBytes(b []byte) (time.Time, bool) {
	n := len(b)
	if n < 20 || b[n-1] != 'Z' || b[4] != '-' || b[7] != '-' || b[10] != 'T' || b[13] != ':' || b[16] != ':' {
		return time.Time{}, false
	}
	year, ok := parse4DigitsBytes(b, 0)
	if !ok {
		return time.Time{}, false
	}
	month, ok := parse2DigitsBytes(b, 5)
	if !ok || month < 1 || month > 12 {
		return time.Time{}, false
	}
	day, ok := parse2DigitsBytes(b, 8)
	if !ok || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, ok := parse2DigitsBytes(b, 11)
	if !ok || hour > 23 {
		return time.Time{}, false
	}
	minute, ok := parse2DigitsBytes(b, 14)
	if !ok || minute > 59 {
		return time.Time{}, false
	}
	sec, ok := parse2DigitsBytes(b, 17)
	if !ok || sec > 59 {
		return time.Time{}, false
	}
	nsec := 0
	if n > 20 {
		if b[19] != '.' || n == 21 || n > 30 {
			return time.Time{}, false
		}
		mult := 100_000_000
		for i := 20; i < n-1; i++ {
			d := b[i] - '0'
			if d > 9 {
				return time.Time{}, false
			}
			nsec += int(d) * mult
			mult /= 10
		}
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, nsec, time.UTC)
	if t.Month() != time.Month(month) || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

func skipScalarJSONValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		_, _, next, ok := scanPlainJSONString(b, i)
		return next, ok
	case 't':
		if i+4 <= len(b) && string(b[i:i+4]) == "true" {
			return i + 4, true
		}
		return i, false
	case 'f':
		if i+5 <= len(b) && string(b[i:i+5]) == "false" {
			return i + 5, true
		}
		return i, false
	case 'n':
		if i+4 <= len(b) && string(b[i:i+4]) == "null" {
			return i + 4, true
		}
		return i, false
	case '{', '[':
		return i, false
	default:
		start := i
		for i < len(b) {
			c := b[i]
			if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
				i++
				continue
			}
			break
		}
		return i, i > start
	}
}

func parseJSONBoolBytes(b []byte, i int) (val bool, isNull bool, next int, ok bool) {
	if i+4 <= len(b) && string(b[i:i+4]) == "true" {
		return true, false, i + 4, true
	}
	if i+5 <= len(b) && string(b[i:i+5]) == "false" {
		return false, false, i + 5, true
	}
	if i+4 <= len(b) && string(b[i:i+4]) == "null" {
		return false, true, i + 4, true
	}
	return false, false, i, false
}

// decodeClientHeartbeatFast parses common flat ClientHeartbeat payloads without reflection.
// Unknown scalar fields (such as clientId / activeWorkspaceId / focused) are skipped cleanly.
// Returns ok=false for escapes, nested structures, or non-UTC timestamps so callers fall back to json.Unmarshal.
func decodeClientHeartbeatFast(b []byte, dst *protocol.ClientHeartbeat) bool {
	*dst = protocol.ClientHeartbeat{}
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	i = skipJSONWS(b, i+1)
	if i < len(b) && b[i] == '}' {
		return skipJSONWS(b, i+1) == len(b)
	}
	for {
		ks, ke, knext, sok := scanPlainJSONString(b, i)
		if !sok {
			return false
		}
		key := b[ks:ke]
		i = skipJSONWS(b, knext)
		if i >= len(b) || b[i] != ':' {
			return false
		}
		i = skipJSONWS(b, i+1)

		switch string(key) {
		case "deviceType":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				switch string(b[vs:ve]) {
				case "desktop":
					dst.DeviceType = "desktop"
				case "web":
					dst.DeviceType = "web"
				case "mobile":
					dst.DeviceType = "mobile"
				default:
					dst.DeviceType = string(b[vs:ve])
				}
				i = vnext
			}
		case "focusedSessionId":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				if ve > vs {
					dst.FocusedSessionID = strings.TrimSpace(string(b[vs:ve]))
				}
				i = vnext
			}
		case "splitSessionId":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				if ve > vs {
					dst.SplitSessionID = strings.TrimSpace(string(b[vs:ve]))
				}
				i = vnext
			}
		case "focusedTerminalId":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				if ve > vs {
					dst.FocusedTerminalID = strings.TrimSpace(string(b[vs:ve]))
				}
				i = vnext
			}
		case "lastActivityAt":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				t, tok := parseRFC3339UTCBytes(b[vs:ve])
				if !tok {
					return false
				}
				dst.LastActivityAt = t
				i = vnext
			}
		case "appVisible":
			v, isNull, vnext, vok := parseJSONBoolBytes(b, i)
			if !vok {
				return false
			}
			if !isNull {
				dst.AppVisible = v
			}
			i = vnext
		case "appVisibilityChangedAt":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				dst.AppVisibilityChangedAt = nil
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				t, tok := parseRFC3339UTCBytes(b[vs:ve])
				if !tok {
					return false
				}
				dst.AppVisibilityChangedAt = &t
				i = vnext
			}
		default:
			// Check case-insensitive collision with known keys so fallback matches encoding/json.
			switch len(key) {
			case 10, 14, 16, 17, 22:
				if strings.EqualFold(string(key), "deviceType") ||
					strings.EqualFold(string(key), "focusedSessionId") ||
					strings.EqualFold(string(key), "splitSessionId") ||
					strings.EqualFold(string(key), "focusedTerminalId") ||
					strings.EqualFold(string(key), "lastActivityAt") ||
					strings.EqualFold(string(key), "appVisible") ||
					strings.EqualFold(string(key), "appVisibilityChangedAt") {
					return false
				}
			}
			vnext, vok := skipScalarJSONValue(b, i)
			if !vok {
				return false
			}
			i = vnext
		}

		i = skipJSONWS(b, i)
		if i >= len(b) {
			return false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			return skipJSONWS(b, i+1) == len(b)
		}
		return false
	}
}

// --- Reusable per-connection write watchdog for the WebSocket write pump ---
// Owned exclusively by one connection's single writer goroutine (never pooled).
// Avoids allocating a context.WithTimeout + time.Timer on every outbound frame,
// while keeping the connection's stdlib *context.cancelCtx on coder/websocket's
// zero-goroutine context.AfterFunc fast path.

type writeWatchdog struct {
	cancel func()
	mu     sync.Mutex
	timer  *time.Timer
	gen    uint64
	armed  bool
}

func newWriteWatchdog(cancel func()) *writeWatchdog {
	return &writeWatchdog{cancel: cancel}
}

func (w *writeWatchdog) arm(d time.Duration) {
	w.mu.Lock()
	w.armed = true
	if w.timer == nil {
		w.gen++
		myGen := w.gen
		w.timer = time.AfterFunc(d, func() {
			w.mu.Lock()
			if !w.armed || w.gen != myGen {
				w.mu.Unlock()
				return
			}
			w.armed = false
			w.mu.Unlock()
			w.cancel()
		})
	} else {
		w.timer.Reset(d)
	}
	w.mu.Unlock()
}

func (w *writeWatchdog) disarm() {
	w.mu.Lock()
	w.armed = false
	if w.timer != nil && !w.timer.Stop() {
		// Timer already fired; invalidate its generation so a racing callback cannot cancel a subsequent frame.
		w.gen++
		w.timer = nil
	}
	w.mu.Unlock()
}
