//go:build !js

package msp

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Item is one timeline item of a Muse session view (item/started, item/updated, item/completed).
type Item struct {
	ItemID         string   `json:"itemId"`
	Revision       int      `json:"revision"`
	ChildSessionID string   `json:"childSessionId,omitempty"`
	Role           string   `json:"role,omitempty"`
	Objective      string   `json:"objective,omitempty"`
	Message        string   `json:"message,omitempty"`
	EntryID        string   `json:"entryId,omitempty"`
	Kind           string   `json:"kind"`
	Status         string   `json:"status"`
	TurnID         *string  `json:"turnId,omitempty"`
	CommandID      string   `json:"commandId,omitempty"`
	RecordedAt     string   `json:"recordedAt,omitempty"`
	Text           string   `json:"text,omitempty"`
	DisplayText    string   `json:"displayText,omitempty"`
	Summary        []string `json:"summary,omitempty"`
	Tool           string   `json:"tool,omitempty"`
	Args           string   `json:"args,omitempty"`
	CallID         string   `json:"callId,omitempty"`
	CommandText    string   `json:"commandText,omitempty"`
	VisibleOutput  string   `json:"visibleOutput,omitempty"`
	ExitCode       *int     `json:"exitCode,omitempty"`
	FallbackText   string   `json:"fallbackText,omitempty"`
	FailureReason  string   `json:"failureReason,omitempty"`
	PatchRef       *struct {
		ID string `json:"id"`
	} `json:"patchRef,omitempty"`
	TokensBefore *float64 `json:"tokensBefore,omitempty"`
	// TokensAfter and Outcome settle a compaction item: compacted, noop, failed or cancelled.
	TokensAfter *float64 `json:"tokensAfter,omitempty"`
	Outcome     string   `json:"outcome,omitempty"`
}

// Delta appends streamed text to an in-progress item field: "text", "output" or "summary.<n>".
type Delta struct {
	ItemID string `json:"itemId"`
	Field  string `json:"field"`
	Delta  string `json:"delta"`
}

// Apply returns the item with the delta appended, or false when the field is unknown.
func (d Delta) Apply(it Item) (Item, bool) {
	field := d.Field
	if field == "" {
		field = "text"
	}
	switch {
	case field == "text":
		it.Text += d.Delta
	case field == "output":
		it.VisibleOutput += d.Delta
	case strings.HasPrefix(field, "summary."):
		idx, ok := parseSummaryIndex(field[len("summary."):])
		if !ok {
			return it, false
		}
		newLen := len(it.Summary)
		if idx >= newLen {
			newLen = idx + 1
		}
		summary := make([]string, newLen)
		copy(summary, it.Summary)
		summary[idx] += d.Delta
		it.Summary = summary
	default:
		return it, false
	}
	return it, true
}

// ToolArgs are the arguments of the built-in Muse tools the timeline renders.
type ToolArgs struct {
	Objective string `json:"objective"`
	Role      string `json:"role"`
	Command   string `json:"command"`
	Path      string `json:"path"`
	Find      string `json:"find"`
	Replace   string `json:"replace"`
	Content   string `json:"content"`
	Query     string `json:"query"`
	Pattern   string `json:"pattern"`
	URL       string `json:"url"`
}

// ParseArgs decodes the item's JSON argument string.
func (it Item) ParseArgs() (ToolArgs, map[string]any, bool) {
	var args ToolArgs
	if it.Args == "" {
		return args, nil, true
	}
	if raw, ok, handled := parseFlatJSONArgs(it.Args, &args); handled {
		if !ok {
			return ToolArgs{}, nil, false
		}
		return args, raw, true
	}
	var raw map[string]any
	if json.Unmarshal([]byte(it.Args), &raw) != nil {
		return args, nil, false
	}
	if !extractToolArgs(raw, &args) {
		return ToolArgs{}, nil, false
	}
	return args, raw, true
}

func skipJSONWS(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// scanSimpleJSONString scans a JSON string starting at s[i] == '"'. It returns the decoded string,
// next index, whether the string is valid, and whether it was handled without falling back to encoding/json
// (returns handled=false on \u escapes, control bytes, or invalid UTF-8 so encoding/json preserves exact semantics).
func scanSimpleJSONString(s string, i int) (val string, next int, ok, handled bool) {
	if i >= len(s) || s[i] != '"' {
		return "", i, false, true
	}
	i++
	start := i
	hasNonASCII := false
	for i < len(s) {
		c := s[i]
		if c == '"' {
			res := s[start:i]
			if hasNonASCII && !utf8.ValidString(res) {
				return "", i, false, false
			}
			return res, i + 1, true, true
		}
		if c == '\\' {
			break
		}
		if c < 0x20 {
			return "", i, false, false
		}
		if c >= 0x80 {
			hasNonASCII = true
		}
		i++
	}
	if i >= len(s) {
		return "", i, false, true
	}
	// Has backslash escape: decode common escapes into a stack-backed buffer.
	var stackBuf [256]byte
	buf := append(stackBuf[:0], s[start:i]...)
	for i < len(s) {
		c := s[i]
		if c == '"' {
			if hasNonASCII && !utf8.Valid(buf) {
				return "", i, false, false
			}
			return string(buf), i + 1, true, true
		}
		if c == '\\' {
			i++
			if i >= len(s) {
				return "", i, false, true
			}
			switch s[i] {
			case '"', '\\', '/':
				buf = append(buf, s[i])
			case 'b':
				buf = append(buf, '\b')
			case 'f':
				buf = append(buf, '\f')
			case 'n':
				buf = append(buf, '\n')
			case 'r':
				buf = append(buf, '\r')
			case 't':
				buf = append(buf, '\t')
			default:
				return "", i, false, false
			}
			i++
			continue
		}
		if c < 0x20 {
			return "", i, false, false
		}
		if c >= 0x80 {
			hasNonASCII = true
		}
		buf = append(buf, c)
		i++
	}
	return "", i, false, true
}

func matchToolArgField(k string, args *ToolArgs) (dst *string, bit uint16, exact bool) {
	switch k {
	case "objective":
		return &args.Objective, 1 << 0, true
	case "role":
		return &args.Role, 1 << 1, true
	case "command":
		return &args.Command, 1 << 2, true
	case "path":
		return &args.Path, 1 << 3, true
	case "find":
		return &args.Find, 1 << 4, true
	case "replace":
		return &args.Replace, 1 << 5, true
	case "content":
		return &args.Content, 1 << 6, true
	case "query":
		return &args.Query, 1 << 7, true
	case "pattern":
		return &args.Pattern, 1 << 8, true
	case "url":
		return &args.URL, 1 << 9, true
	}
	switch len(k) {
	case 3:
		if strings.EqualFold(k, "url") {
			return &args.URL, 1 << 9, false
		}
	case 4:
		if strings.EqualFold(k, "role") {
			return &args.Role, 1 << 1, false
		}
		if strings.EqualFold(k, "path") {
			return &args.Path, 1 << 3, false
		}
		if strings.EqualFold(k, "find") {
			return &args.Find, 1 << 4, false
		}
	case 5:
		if strings.EqualFold(k, "query") {
			return &args.Query, 1 << 7, false
		}
	case 7:
		if strings.EqualFold(k, "command") {
			return &args.Command, 1 << 2, false
		}
		if strings.EqualFold(k, "replace") {
			return &args.Replace, 1 << 5, false
		}
		if strings.EqualFold(k, "content") {
			return &args.Content, 1 << 6, false
		}
		if strings.EqualFold(k, "pattern") {
			return &args.Pattern, 1 << 8, false
		}
	case 9:
		if strings.EqualFold(k, "objective") {
			return &args.Objective, 1 << 0, false
		}
	}
	return nil, 0, false
}

// parseFlatJSONArgs parses flat JSON objects with string/null/bool/number values in a single pass
// without converting s to []byte or invoking encoding/json reflection. Complex or nested JSON falls
// back to encoding/json (handled=false).
func parseFlatJSONArgs(s string, args *ToolArgs) (raw map[string]any, ok, handled bool) {
	i := skipJSONWS(s, 0)
	if i >= len(s) || s[i] != '{' {
		return nil, false, false
	}
	i = skipJSONWS(s, i+1)
	raw = make(map[string]any, 8)
	if i < len(s) && s[i] == '}' {
		i = skipJSONWS(s, i+1)
		if i != len(s) {
			return nil, false, true
		}
		return raw, true, true
	}
	var exactMask uint16
	for {
		k, next, valid, okH := scanSimpleJSONString(s, i)
		if !okH {
			return nil, false, false
		}
		if !valid {
			return nil, false, true
		}
		i = skipJSONWS(s, next)
		if i >= len(s) || s[i] != ':' {
			return nil, false, true
		}
		i = skipJSONWS(s, i+1)
		if i >= len(s) {
			return nil, false, true
		}
		dst, bit, exact := matchToolArgField(k, args)
		switch s[i] {
		case '"':
			v, next2, valid2, okH2 := scanSimpleJSONString(s, i)
			if !okH2 {
				return nil, false, false
			}
			if !valid2 {
				return nil, false, true
			}
			i = next2
			raw[k] = v
			if dst != nil {
				if exact {
					*dst = v
					exactMask |= bit
				} else if exactMask&bit == 0 {
					*dst = v
				}
			}
		case 'n':
			if !strings.HasPrefix(s[i:], "null") {
				return nil, false, true
			}
			i += 4
			raw[k] = nil
		case 't':
			if !strings.HasPrefix(s[i:], "true") {
				return nil, false, true
			}
			if dst != nil {
				return nil, false, true
			}
			i += 4
			raw[k] = true
		case 'f':
			if !strings.HasPrefix(s[i:], "false") {
				return nil, false, true
			}
			if dst != nil {
				return nil, false, true
			}
			i += 5
			raw[k] = false
		case '{', '[':
			return nil, false, false
		default:
			if dst != nil {
				return nil, false, false
			}
			// Simple JSON number
			start := i
			if s[i] == '-' {
				i++
			}
			if i >= len(s) || s[i] < '0' || s[i] > '9' {
				return nil, false, false
			}
			for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '.' || s[i] == 'e' || s[i] == 'E' || s[i] == '+' || s[i] == '-') {
				i++
			}
			num, err := strconv.ParseFloat(s[start:i], 64)
			if err != nil {
				return nil, false, false
			}
			raw[k] = num
		}
		i = skipJSONWS(s, i)
		if i >= len(s) {
			return nil, false, true
		}
		if s[i] == ',' {
			i = skipJSONWS(s, i+1)
			continue
		}
		if s[i] == '}' {
			i = skipJSONWS(s, i+1)
			if i != len(s) {
				return nil, false, true
			}
			return raw, true, true
		}
		return nil, false, true
	}
}

func parseSummaryIndex(s string) (int, bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	if i < len(s) && s[i] == '+' {
		i++
	}
	start := i
	n := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		if n > (1<<30)/10 {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
		i++
	}
	if i == start {
		return 0, false
	}
	return n, true
}

func extractToolArgs(raw map[string]any, args *ToolArgs) bool {
	var exactMask uint16
	for k, v := range raw {
		var dst *string
		var bit uint16
		exact := false
		switch k {
		case "objective":
			dst, bit, exact = &args.Objective, 1<<0, true
		case "role":
			dst, bit, exact = &args.Role, 1<<1, true
		case "command":
			dst, bit, exact = &args.Command, 1<<2, true
		case "path":
			dst, bit, exact = &args.Path, 1<<3, true
		case "find":
			dst, bit, exact = &args.Find, 1<<4, true
		case "replace":
			dst, bit, exact = &args.Replace, 1<<5, true
		case "content":
			dst, bit, exact = &args.Content, 1<<6, true
		case "query":
			dst, bit, exact = &args.Query, 1<<7, true
		case "pattern":
			dst, bit, exact = &args.Pattern, 1<<8, true
		case "url":
			dst, bit, exact = &args.URL, 1<<9, true
		default:
			switch {
			case strings.EqualFold(k, "objective"):
				dst, bit = &args.Objective, 1<<0
			case strings.EqualFold(k, "role"):
				dst, bit = &args.Role, 1<<1
			case strings.EqualFold(k, "command"):
				dst, bit = &args.Command, 1<<2
			case strings.EqualFold(k, "path"):
				dst, bit = &args.Path, 1<<3
			case strings.EqualFold(k, "find"):
				dst, bit = &args.Find, 1<<4
			case strings.EqualFold(k, "replace"):
				dst, bit = &args.Replace, 1<<5
			case strings.EqualFold(k, "content"):
				dst, bit = &args.Content, 1<<6
			case strings.EqualFold(k, "query"):
				dst, bit = &args.Query, 1<<7
			case strings.EqualFold(k, "pattern"):
				dst, bit = &args.Pattern, 1<<8
			case strings.EqualFold(k, "url"):
				dst, bit = &args.URL, 1<<9
			default:
				continue
			}
		}
		if v == nil {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return false
		}
		if exact {
			*dst = s
			exactMask |= bit
		} else if exactMask&bit == 0 {
			*dst = s
		}
	}
	return true
}

// Approval is a pending escalation (approval/requested, approval/updated).
type Approval struct {
	ApprovalID           string        `json:"approvalId"`
	CurrentRequirementID *Requirement  `json:"currentRequirementId,omitempty"`
	AvailableChoices     []Choice      `json:"availableChoices"`
	ToolName             string        `json:"toolName"`
	Subject              ApprovalTopic `json:"subject"`
}

// Requirement identifies the approval stage being decided.
type Requirement struct {
	ApprovalID  string `json:"approvalId"`
	SourceIndex *int   `json:"sourceIndex,omitempty"`
}

// Choice is one answer Muse offers for an approval.
type Choice struct {
	ChoiceID string `json:"choiceId"`
	Decision string `json:"decision"`
	Label    string `json:"label"`
	Scope    string `json:"scope"`
}

// ApprovalTopic is what an approval asks about.
type ApprovalTopic struct {
	Kind          string  `json:"kind"`
	Command       string  `json:"command"`
	Path          string  `json:"path"`
	Host          string  `json:"host"`
	WorkspaceRoot string  `json:"workspaceRoot,omitempty"`
	Stages        []Stage `json:"stages"`
}

// Stage is one command of a multi-stage shell approval.
type Stage struct {
	Position      int         `json:"position"`
	TotalStages   int         `json:"totalStages"`
	Argv          []string    `json:"argv"`
	RequirementID Requirement `json:"requirementId"`
	Resolution    struct {
		Kind string `json:"kind"`
	} `json:"resolution"`
}

// CurrentStage is the stage the approval currently asks about, if it has stages.
func (a Approval) CurrentStage() *Stage {
	if a.CurrentRequirementID == nil {
		return nil
	}
	for i := range a.Subject.Stages {
		s := a.Subject.Stages[i]
		if intPtrEqual(s.RequirementID.SourceIndex, a.CurrentRequirementID.SourceIndex) {
			return &a.Subject.Stages[i]
		}
	}
	return nil
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Question is a structured user-input request (userInput/requested).
type Question struct {
	UserInputID string `json:"userInputId"`
	ToolName    string `json:"toolName"`
	Questions   []struct {
		ID       string `json:"id"`
		Header   string `json:"header"`
		Question string `json:"question"`
		Options  []struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"options"`
		Selection struct {
			Mode          string `json:"mode"`
			MinSelections *int   `json:"minSelections,omitempty"`
			MaxSelections *int   `json:"maxSelections,omitempty"`
		} `json:"selection"`
	} `json:"questions"`
}

// SessionResult is the result of session/start and session/resume.
type SessionResult struct {
	Session struct {
		SessionID    string  `json:"sessionId"`
		ModelID      *string `json:"modelId"`
		ProviderID   *string `json:"providerId"`
		ApprovalMode *struct {
			Mode string `json:"mode"`
		} `json:"approvalMode,omitempty"`
	} `json:"session"`
	ViewCursor      string `json:"viewCursor"`
	PendingRequests []struct {
		Kind       string `json:"kind"`
		ApprovalID string `json:"approvalId,omitempty"`
	} `json:"pendingRequests"`
}

// Turn is the payload of turn/started and turn/completed.
type Turn struct {
	TurnID    string `json:"turnId"`
	CommandID string `json:"commandId,omitempty"`
	Terminal  string `json:"terminal,omitempty"`
	Error     *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// TodoList is the payload of session/todoListChanged.
type TodoList struct {
	ViewCursor string `json:"viewCursor"`
	Items      []struct {
		Text       string `json:"text"`
		Status     string `json:"status"`
		ActiveForm string `json:"activeForm,omitempty"`
	} `json:"items"`
}

// TokenUsage is the payload of session/tokenUsage.
type TokenUsage struct {
	Cumulative struct {
		PromptTokens    float64  `json:"promptTokens"`
		OutputTokens    float64  `json:"outputTokens"`
		CacheReadTokens *float64 `json:"cacheReadTokens,omitempty"`
		Cost            *struct {
			USD     float64 `json:"usd"`
			Partial bool    `json:"partial"`
		} `json:"cost,omitempty"`
	} `json:"cumulative"`
	Usage *struct {
		CachedTokens *float64 `json:"cachedTokens,omitempty"`
	} `json:"usage,omitempty"`
}

// ContextUsage is the payload of session/contextUsage.
type ContextUsage struct {
	UsedTokens   float64  `json:"usedTokens"`
	WindowTokens *float64 `json:"windowTokens,omitempty"`
}

// Output is a chunk of item/readOutput.
type Output struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	EOF      bool   `json:"eof"`
}

// Patch is the structured edit an edit_file item's patchRef points to.
type Patch struct {
	Files []struct {
		Path  string `json:"path"`
		Hunks []struct {
			OldStart int      `json:"oldStart"`
			OldLines int      `json:"oldLines"`
			NewStart int      `json:"newStart"`
			NewLines int      `json:"newLines"`
			Lines    []string `json:"lines"`
		} `json:"hunks"`
	} `json:"files"`
}

// UnifiedDiff renders the patch as a unified diff.
func (p Patch) UnifiedDiff() string {
	total := 0
	for _, f := range p.Files {
		total += len("--- a/\n+++ b/\n") + 2*len(f.Path)
		for _, h := range f.Hunks {
			total += 32 // "@@ -a,b +c,d @@\n" + trailing "\n"
			for _, line := range h.Lines {
				total += len(line) + 1
			}
		}
	}
	var b strings.Builder
	b.Grow(total)
	var numBuf [24]byte
	for _, f := range p.Files {
		b.WriteString("--- a/")
		b.WriteString(f.Path)
		b.WriteString("\n+++ b/")
		b.WriteString(f.Path)
		b.WriteByte('\n')
		for _, h := range f.Hunks {
			b.WriteString("@@ -")
			b.Write(strconv.AppendInt(numBuf[:0], int64(h.OldStart), 10))
			b.WriteByte(',')
			b.Write(strconv.AppendInt(numBuf[:0], int64(h.OldLines), 10))
			b.WriteString(" +")
			b.Write(strconv.AppendInt(numBuf[:0], int64(h.NewStart), 10))
			b.WriteByte(',')
			b.Write(strconv.AppendInt(numBuf[:0], int64(h.NewLines), 10))
			b.WriteString(" @@\n")
			for i, line := range h.Lines {
				if i > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(line)
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// Catalog is the result of model/list.
type Catalog struct {
	Models []struct {
		ModelID                string          `json:"modelId"`
		ProviderID             string          `json:"providerId"`
		DisplayLabel           string          `json:"displayLabel"`
		ContextLimit           *float64        `json:"contextLimit"`
		IsDefault              bool            `json:"isDefault"`
		DefaultReasoningEffort *string         `json:"defaultReasoningEffort,omitempty"`
		Variants               json.RawMessage `json:"variants,omitempty"`
	} `json:"models"`
}

// SessionList is a page of session/list.
type SessionList struct {
	NextCursor *string `json:"nextCursor"`
	Sessions   []struct {
		SessionID     string  `json:"sessionId"`
		WorkspaceRoot *string `json:"workspaceRoot"`
		Title         string  `json:"title,omitempty"`
		UpdatedAt     string  `json:"updatedAt"`
		ModelID       *string `json:"modelId"`
	} `json:"sessions"`
}

// Usage is the result of usage/read: the account's current and weekly quota windows.
type Usage struct {
	Usage *struct {
		ObservedAtMs float64 `json:"observedAtMs"`
		Tier         string  `json:"tier"`
		Window       struct {
			ResetsAtMs         float64 `json:"resetsAtMs"`
			UsedPercent        float64 `json:"usedPercent"`
			WindowDurationMins float64 `json:"windowDurationMins"`
		} `json:"window"`
		Weekly struct {
			ResetsAtMs  float64 `json:"resetsAtMs"`
			UsedPercent float64 `json:"usedPercent"`
		} `json:"weekly"`
	} `json:"usage,omitempty"`
}

// Efforts are the reasoning efforts MSP accepts on turn/start, without "none".
var Efforts = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra"}

// IsEffort reports whether s is a reasoning effort MSP accepts.
func IsEffort(s string) bool {
	switch s {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return true
	}
	return false
}

func internEffortBytes(b []byte) string {
	switch string(b) {
	case "none":
		return "none"
	case "minimal":
		return "minimal"
	case "low":
		return "low"
	case "medium":
		return "medium"
	case "high":
		return "high"
	case "xhigh":
		return "xhigh"
	case "max":
		return "max"
	case "ultra":
		return "ultra"
	default:
		return string(b)
	}
}

// ModelVariants decodes a catalog model's reasoning effort variants; "unknown" or a malformed value yields none.
func ModelVariants(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	// Fast path for flat ASCII string arrays such as ["minimal","low","medium","high"].
	i := 0
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
		i++
	}
	if i < len(raw) && raw[i] == '[' {
		i++
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i < len(raw) && raw[i] == ']' {
			j := i + 1
			for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t' || raw[j] == '\n' || raw[j] == '\r') {
				j++
			}
			if j == len(raw) {
				return []string{}
			}
		} else {
			out := make([]string, 0, 8)
			fastOK := true
			for {
				if i >= len(raw) || raw[i] != '"' {
					fastOK = false
					break
				}
				i++
				start := i
				for i < len(raw) && raw[i] != '"' {
					if raw[i] == '\\' || raw[i] < 0x20 || raw[i] >= 0x80 {
						fastOK = false
						break
					}
					i++
				}
				if !fastOK || i >= len(raw) {
					fastOK = false
					break
				}
				out = append(out, internEffortBytes(raw[start:i]))
				i++
				for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
					i++
				}
				if i >= len(raw) {
					fastOK = false
					break
				}
				if raw[i] == ',' {
					i++
					for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
						i++
					}
					continue
				}
				if raw[i] == ']' {
					i++
					for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
						i++
					}
					if i == len(raw) {
						return out
					}
				}
				fastOK = false
				break
			}
		}
	}
	var out []string
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}
