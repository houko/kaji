//go:build !js

package store

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Field-count guards ensure that if a field is ever added to protocol.Workspace or
// protocol.SessionSnapshot, the fast codec automatically falls back to encoding/json.
var (
	workspaceCodecFast = reflect.TypeOf(protocol.Workspace{}).NumField() == 40
	sessionCodecFast   = reflect.TypeOf(protocol.SessionSnapshot{}).NumField() == 55
)

func appendJSONTime(dst []byte, t time.Time) ([]byte, bool) {
	if y := t.Year(); y < 0 || y >= 10000 {
		return dst, false
	}
	dst = append(dst, '"')
	dst = t.AppendFormat(dst, time.RFC3339Nano)
	return append(dst, '"'), true
}

func appendJSONStringSlice(dst []byte, ss []string) []byte {
	dst = append(dst, '[')
	for i, s := range ss {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONString(dst, s)
	}
	return append(dst, ']')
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

func parse2Digits(s string, i int) (int, bool) {
	c0, c1 := s[i]-'0', s[i+1]-'0'
	if c0 > 9 || c1 > 9 {
		return 0, false
	}
	return int(c0)*10 + int(c1), true
}

func parse4Digits(s string, i int) (int, bool) {
	hi, ok1 := parse2Digits(s, i)
	lo, ok2 := parse2Digits(s, i+2)
	if !ok1 || !ok2 {
		return 0, false
	}
	return hi*100 + lo, true
}

// parseRFC3339UTCFast parses a standard RFC3339/RFC3339Nano UTC timestamp ending in 'Z'
// without allocating. Returns ok=false for non-UTC offsets or unusual syntax so callers
// can fall back to time.Parse.
func parseRFC3339UTCFast(s string) (time.Time, bool) {
	n := len(s)
	if n < 20 || s[n-1] != 'Z' || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		return time.Time{}, false
	}
	year, ok := parse4Digits(s, 0)
	if !ok {
		return time.Time{}, false
	}
	month, ok := parse2Digits(s, 5)
	if !ok || month < 1 || month > 12 {
		return time.Time{}, false
	}
	day, ok := parse2Digits(s, 8)
	if !ok || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, ok := parse2Digits(s, 11)
	if !ok || hour > 23 {
		return time.Time{}, false
	}
	minute, ok := parse2Digits(s, 14)
	if !ok || minute > 59 {
		return time.Time{}, false
	}
	sec, ok := parse2Digits(s, 17)
	if !ok || sec > 59 {
		return time.Time{}, false
	}
	nsec := 0
	if n > 20 {
		if s[19] != '.' || n == 21 || n > 30 {
			return time.Time{}, false
		}
		mult := 100_000_000
		for i := 20; i < n-1; i++ {
			d := s[i] - '0'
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

func parseJSONTimeValue(s string, i int) (t time.Time, isNull bool, next int, ok bool) {
	v, isNull, n, ok := parseJSONStringValue(s, i)
	if !ok || isNull {
		return time.Time{}, isNull, n, ok
	}
	if parsed, fastOK := parseRFC3339UTCFast(v); fastOK {
		return parsed, false, n, true
	}
	parsed, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, false, i, false
	}
	return parsed, false, n, true
}

func parseJSONStringSliceValue(s string, i int) (out []string, isNull bool, next int, ok bool) {
	if i >= len(s) {
		return nil, false, i, false
	}
	if s[i] == 'n' {
		if i+4 <= len(s) && s[i:i+4] == "null" {
			return nil, true, i + 4, true
		}
		return nil, false, i, false
	}
	if s[i] != '[' {
		return nil, false, i, false
	}
	i = skipJSONWS(s, i+1)
	if i < len(s) && s[i] == ']' {
		return []string{}, false, i + 1, true
	}
	out = make([]string, 0, 4)
	for {
		v, nullElem, n, sok := parseJSONStringValue(s, i)
		if !sok {
			return nil, false, i, false
		}
		if nullElem {
			out = append(out, "")
		} else {
			out = append(out, v)
		}
		i = skipJSONWS(s, n)
		if i >= len(s) {
			return nil, false, i, false
		}
		if s[i] == ',' {
			i = skipJSONWS(s, i+1)
			continue
		}
		if s[i] == ']' {
			return out, false, i + 1, true
		}
		return nil, false, i, false
	}
}

func parseJSONStringMapValue(s string, i int) (out map[string]string, isNull bool, next int, ok bool) {
	if i >= len(s) {
		return nil, false, i, false
	}
	if s[i] == 'n' {
		if i+4 <= len(s) && s[i:i+4] == "null" {
			return nil, true, i + 4, true
		}
		return nil, false, i, false
	}
	if s[i] != '{' {
		return nil, false, i, false
	}
	i = skipJSONWS(s, i+1)
	out = make(map[string]string)
	if i < len(s) && s[i] == '}' {
		return out, false, i + 1, true
	}
	for {
		k, knext, kok := parseJSONKey(s, i)
		if !kok {
			return nil, false, i, false
		}
		i = skipJSONWS(s, knext)
		if i >= len(s) || s[i] != ':' {
			return nil, false, i, false
		}
		i = skipJSONWS(s, i+1)
		v, nullVal, vnext, vok := parseJSONStringValue(s, i)
		if !vok {
			return nil, false, i, false
		}
		if nullVal {
			out[k] = ""
		} else {
			out[k] = v
		}
		i = skipJSONWS(s, vnext)
		if i >= len(s) {
			return nil, false, i, false
		}
		if s[i] == ',' {
			i = skipJSONWS(s, i+1)
			continue
		}
		if s[i] == '}' {
			return out, false, i + 1, true
		}
		return nil, false, i, false
	}
}

// --- protocol.Workspace fast JSON codec ---

func appendWorkspaceJSONFast(dst []byte, w *protocol.Workspace) ([]byte, bool) {
	if !workspaceCodecFast ||
		w.CheckoutStatus != nil ||
		w.WorktreeRemovalError != nil ||
		w.UntrustedSource != nil {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"id":`...)
	dst = appendJSONString(dst, w.ID)
	if w.ProjectID != "" {
		dst = append(dst, `,"projectId":`...)
		dst = appendJSONString(dst, w.ProjectID)
	}
	dst = append(dst, `,"title":`...)
	dst = appendJSONString(dst, w.Title)
	if w.TitleSource != "" {
		dst = append(dst, `,"titleSource":`...)
		dst = appendJSONString(dst, string(w.TitleSource))
	}
	dst = append(dst, `,"cwd":`...)
	dst = appendJSONString(dst, w.Cwd)
	dst = append(dst, `,"kind":`...)
	dst = appendJSONString(dst, string(w.Kind))
	if w.Branch != "" {
		dst = append(dst, `,"branch":`...)
		dst = appendJSONString(dst, w.Branch)
	}
	if w.BaseBranch != "" {
		dst = append(dst, `,"baseBranch":`...)
		dst = appendJSONString(dst, w.BaseBranch)
	}
	if w.Pinned {
		dst = append(dst, `,"pinned":true`...)
	}
	if w.Archived {
		dst = append(dst, `,"archived":true`...)
	}
	if len(w.LabelIDs) > 0 {
		dst = append(dst, `,"labelIds":`...)
		dst = appendJSONStringSlice(dst, w.LabelIDs)
	}
	if w.BoardStatus != "" {
		dst = append(dst, `,"boardStatus":`...)
		dst = appendJSONString(dst, string(w.BoardStatus))
	}
	if len(w.Env) > 0 {
		dst = append(dst, `,"env":`...)
		dst = appendJSONStringMap(dst, w.Env)
	}
	if w.ArenaGroupID != "" {
		dst = append(dst, `,"arenaGroupId":`...)
		dst = appendJSONString(dst, w.ArenaGroupID)
	}
	if w.ArenaPrompt != "" {
		dst = append(dst, `,"arenaPrompt":`...)
		dst = appendJSONString(dst, w.ArenaPrompt)
	}
	if len(w.ActiveSessionIDs) > 0 {
		dst = append(dst, `,"activeSessionIds":`...)
		dst = appendJSONStringSlice(dst, w.ActiveSessionIDs)
	}
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, w.Sequence, 10)
	dst = append(dst, `,"createdAt":`...)
	if dst, ok = appendJSONTime(dst, w.CreatedAt); !ok {
		return dst, false
	}
	dst = append(dst, `,"updatedAt":`...)
	if dst, ok = appendJSONTime(dst, w.UpdatedAt); !ok {
		return dst, false
	}
	if w.ArchivedAt != nil {
		dst = append(dst, `,"archivedAt":`...)
		if dst, ok = appendJSONTime(dst, *w.ArchivedAt); !ok {
			return dst, false
		}
	}
	if w.OriginalWorkDir != "" {
		dst = append(dst, `,"originalWorkDir":`...)
		dst = appendJSONString(dst, w.OriginalWorkDir)
	}
	if len(w.RepositoryWorktrees) > 0 {
		dst = append(dst, `,"repositoryWorktrees":`...)
		dst = appendJSONStringSlice(dst, w.RepositoryWorktrees)
	}
	if w.ArenaStart != "" {
		dst = append(dst, `,"arenaStart":`...)
		dst = appendJSONString(dst, w.ArenaStart)
	}
	if len(w.ArchivedSessionIDs) > 0 {
		dst = append(dst, `,"archivedSessionIds":`...)
		dst = appendJSONStringSlice(dst, w.ArchivedSessionIDs)
	}
	if w.WorktreePort != 0 {
		dst = append(dst, `,"worktreePort":`...)
		dst = strconv.AppendInt(dst, int64(w.WorktreePort), 10)
	}
	if w.SetupBlocked {
		dst = append(dst, `,"setupBlocked":true`...)
	}
	if w.AutoArchivedPRURL != "" {
		dst = append(dst, `,"autoArchivedPrUrl":`...)
		dst = appendJSONString(dst, w.AutoArchivedPRURL)
	}
	if w.SnoozedUntil != nil {
		dst = append(dst, `,"snoozedUntil":`...)
		if dst, ok = appendJSONTime(dst, *w.SnoozedUntil); !ok {
			return dst, false
		}
	}
	if w.Comment != "" {
		dst = append(dst, `,"comment":`...)
		dst = appendJSONString(dst, w.Comment)
	}
	if w.CommentUpdatedAt != nil {
		dst = append(dst, `,"commentUpdatedAt":`...)
		if dst, ok = appendJSONTime(dst, *w.CommentUpdatedAt); !ok {
			return dst, false
		}
	}
	if w.ParentWorkspaceID != "" {
		dst = append(dst, `,"parentWorkspaceId":`...)
		dst = appendJSONString(dst, w.ParentWorkspaceID)
	}
	if w.CreatedBy != "" {
		dst = append(dst, `,"createdBy":`...)
		dst = appendJSONString(dst, string(w.CreatedBy))
	}
	if w.CreatorSessionID != "" {
		dst = append(dst, `,"creatorSessionId":`...)
		dst = appendJSONString(dst, w.CreatorSessionID)
	}
	if w.BoardCardID != "" {
		dst = append(dst, `,"boardCardId":`...)
		dst = appendJSONString(dst, w.BoardCardID)
	}
	if w.Muted {
		dst = append(dst, `,"muted":true`...)
	}
	if w.MutedUntil != nil {
		dst = append(dst, `,"mutedUntil":`...)
		if dst, ok = appendJSONTime(dst, *w.MutedUntil); !ok {
			return dst, false
		}
	}
	if w.Color != "" {
		dst = append(dst, `,"color":`...)
		dst = appendJSONString(dst, w.Color)
	}
	return append(dst, '}'), true
}

func marshalWorkspaceBuf(dst []byte, w *protocol.Workspace) ([]byte, error) {
	if out, ok := appendWorkspaceJSONFast(dst, w); ok {
		return out, nil
	}
	b, err := json.Marshal(w)
	if err != nil {
		return dst, err
	}
	return append(dst, b...), nil
}

func unmarshalWorkspaceFast(data string, dst *protocol.Workspace) error {
	if workspaceCodecFast && parseWorkspaceFast(data, dst) {
		return nil
	}
	*dst = protocol.Workspace{}
	return json.Unmarshal(stringBytes(data), dst)
}

func parseWorkspaceFast(s string, dst *protocol.Workspace) bool {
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
		case "id":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ID = v
			}
			i = n
		case "projectId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ProjectID = v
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
		case "titleSource":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.TitleSource = protocol.TitleSource(v)
			}
			i = n
		case "cwd":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Cwd = v
			}
			i = n
		case "kind":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Kind = protocol.WorkspaceKind(v)
			}
			i = n
		case "branch":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Branch = v
			}
			i = n
		case "baseBranch":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.BaseBranch = v
			}
			i = n
		case "pinned":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Pinned = v
			}
			i = n
		case "archived":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Archived = v
			}
			i = n
		case "labelIds":
			v, isNull, n, ok := parseJSONStringSliceValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.LabelIDs = nil
			} else {
				dst.LabelIDs = v
			}
			i = n
		case "boardStatus":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.BoardStatus = protocol.WorkspaceBoardStatus(v)
			}
			i = n
		case "env":
			v, isNull, n, ok := parseJSONStringMapValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.Env = nil
			} else {
				dst.Env = v
			}
			i = n
		case "arenaGroupId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ArenaGroupID = v
			}
			i = n
		case "arenaPrompt":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ArenaPrompt = v
			}
			i = n
		case "activeSessionIds":
			v, isNull, n, ok := parseJSONStringSliceValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.ActiveSessionIDs = nil
			} else {
				dst.ActiveSessionIDs = v
			}
			i = n
		case "sequence":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Sequence = v
			}
			i = n
		case "createdAt":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.CreatedAt = v
			}
			i = n
		case "updatedAt":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.UpdatedAt = v
			}
			i = n
		case "archivedAt":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.ArchivedAt = nil
			} else {
				dst.ArchivedAt = &v
			}
			i = n
		case "originalWorkDir":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.OriginalWorkDir = v
			}
			i = n
		case "arenaStart":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ArenaStart = v
			}
			i = n
		case "archivedSessionIds":
			v, isNull, n, ok := parseJSONStringSliceValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.ArchivedSessionIDs = nil
			} else {
				dst.ArchivedSessionIDs = v
			}
			i = n
		case "repositoryWorktrees":
			v, isNull, n, ok := parseJSONStringSliceValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.RepositoryWorktrees = nil
			} else {
				dst.RepositoryWorktrees = v
			}
			i = n
		case "worktreePort":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				iv := int(v)
				if int64(iv) != v {
					return false
				}
				dst.WorktreePort = iv
			}
			i = n
		case "setupBlocked":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.SetupBlocked = v
			}
			i = n
		case "autoArchivedPrUrl":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.AutoArchivedPRURL = v
			}
			i = n
		case "snoozedUntil":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.SnoozedUntil = nil
			} else {
				dst.SnoozedUntil = &v
			}
			i = n
		case "comment":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Comment = v
			}
			i = n
		case "commentUpdatedAt":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.CommentUpdatedAt = nil
			} else {
				dst.CommentUpdatedAt = &v
			}
			i = n
		case "parentWorkspaceId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ParentWorkspaceID = v
			}
			i = n
		case "createdBy":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.CreatedBy = protocol.WorkspaceProvenance(v)
			}
			i = n
		case "creatorSessionId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.CreatorSessionID = v
			}
			i = n
		case "boardCardId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.BoardCardID = v
			}
			i = n
		case "muted":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Muted = v
			}
			i = n
		case "mutedUntil":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.MutedUntil = nil
			} else {
				dst.MutedUntil = &v
			}
			i = n
		case "color":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Color = v
			}
			i = n
		case "checkoutStatus":
			if i+4 <= len(s) && s[i:i+4] == "null" {
				dst.CheckoutStatus = nil
				i += 4
			} else {
				return false
			}
		case "worktreeRemovalError":
			if i+4 <= len(s) && s[i:i+4] == "null" {
				dst.WorktreeRemovalError = nil
				i += 4
			} else {
				return false
			}
		case "untrustedSource":
			if i+4 <= len(s) && s[i:i+4] == "null" {
				dst.UntrustedSource = nil
				i += 4
			} else {
				return false
			}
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

// --- protocol.SessionSnapshot fast JSON codec ---

func appendSessionSnapshotJSONFast(dst []byte, a *protocol.SessionSnapshot) ([]byte, bool) {
	if !sessionCodecFast ||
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

func marshalSessionSnapshotBuf(dst []byte, a *protocol.SessionSnapshot) ([]byte, error) {
	if out, ok := appendSessionSnapshotJSONFast(dst, a); ok {
		return out, nil
	}
	b, err := json.Marshal(a)
	if err != nil {
		return dst, err
	}
	return append(dst, b...), nil
}

func unmarshalSessionSnapshotFast(data string, dst *protocol.SessionSnapshot) error {
	if sessionCodecFast && parseSessionSnapshotFast(data, dst) {
		return nil
	}
	*dst = protocol.SessionSnapshot{}
	return json.Unmarshal(stringBytes(data), dst)
}

func parseSessionSnapshotFast(s string, dst *protocol.SessionSnapshot) bool {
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
		case "id":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ID = v
			}
			i = n
		case "workspaceId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.WorkspaceID = v
			}
			i = n
		case "projectId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ProjectID = v
			}
			i = n
		case "cwd":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Cwd = v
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
		case "titleSource":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.TitleSource = protocol.TitleSource(v)
			}
			i = n
		case "provider":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Provider = v
			}
			i = n
		case "model":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Model = v
			}
			i = n
		case "mode":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Mode = v
			}
			i = n
		case "thinkingOption":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ThinkingOption = v
			}
			i = n
		case "status":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Status = protocol.SessionStatus(v)
			}
			i = n
		case "activeTurnId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ActiveTurnID = v
			}
			i = n
		case "parentSessionId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ParentSessionID = v
			}
			i = n
		case "archived":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Archived = v
			}
			i = n
		case "attentionRequired":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.AttentionRequired = v
			}
			i = n
		case "attentionReason":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.AttentionReason = v
			}
			i = n
		case "attentionTimestamp":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.AttentionTimestamp = nil
			} else {
				dst.AttentionTimestamp = &v
			}
			i = n
		case "lastError":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.LastError = v
			}
			i = n
		case "labels":
			v, isNull, n, ok := parseJSONStringMapValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.Labels = nil
			} else {
				dst.Labels = v
			}
			i = n
		case "epoch":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				iv := int(v)
				if int64(iv) != v {
					return false
				}
				dst.Epoch = iv
			}
			i = n
		case "lastSequence":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.LastSequence = v
			}
			i = n
		case "sequence":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Sequence = v
			}
			i = n
		case "createdAt":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.CreatedAt = v
			}
			i = n
		case "updatedAt":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.UpdatedAt = v
			}
			i = n
		case "turnStartedAt":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.TurnStartedAt = nil
			} else {
				dst.TurnStartedAt = &v
			}
			i = n
		case "activity":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Activity = protocol.ActivityKind(v)
			}
			i = n
		case "lastUserText":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.LastUserText = v
			}
			i = n
		case "lastAssistantText":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.LastAssistantText = v
			}
			i = n
		case "sideChatOf":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.SideChatOf = v
			}
			i = n
		case "compactionCount":
			v, isNull, n, ok := parseJSONInt64Value(s, i)
			if !ok {
				return false
			}
			if !isNull {
				iv := int(v)
				if int64(iv) != v {
					return false
				}
				dst.CompactionCount = iv
			}
			i = n
		case "muted":
			v, isNull, n, ok := parseJSONBoolValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.Muted = v
			}
			i = n
		case "mutedUntil":
			v, isNull, n, ok := parseJSONTimeValue(s, i)
			if !ok {
				return false
			}
			if isNull {
				dst.MutedUntil = nil
			} else {
				dst.MutedUntil = &v
			}
			i = n
		case "profileId":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ProfileID = v
			}
			i = n
		case "profileName":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.ProfileName = v
			}
			i = n
		case "workFolder":
			v, isNull, n, ok := parseJSONStringValue(s, i)
			if !ok {
				return false
			}
			if !isNull {
				dst.WorkFolder = v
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
