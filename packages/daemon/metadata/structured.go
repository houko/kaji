//go:build !js

// Package metadata generates short pieces of text (workspace titles, worktree branch names, commit messages, pull request text) with one-shot structured LLM calls through the configured coding agent providers. It ports Paseo's agent-response-loop.ts, structured-generation-providers.ts, git-metadata-generator.ts and worktree-branch-name-generator.ts.
package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DefaultTimeout bounds one whole generation, every retry and fallback candidate included, so a stalled provider turn cannot pin a CLI child forever while large PR diffs still have time to complete.
const DefaultTimeout = 300 * time.Second

// DefaultMaxRetries is how many times a candidate is re-prompted after an invalid reply.
const DefaultMaxRetries = 2

// Schema describes the JSON a generation must return: Name labels it in logs and errors, JSON is the JSON Schema shown to the model.
type Schema struct {
	Name      string
	JSON      map[string]any
	marshaled string
}

func newStaticSchema(name string, schema map[string]any) Schema {
	b, _ := json.MarshalIndent(schema, "", "  ")
	return Schema{Name: name, JSON: schema, marshaled: string(b)}
}

// Caller sends one prompt to a model and returns its final reply text.
type Caller func(ctx context.Context, prompt string) (string, error)

// ResponseError reports a model that never produced JSON matching the schema.
type ResponseError struct {
	LastResponse     string
	ValidationErrors []string
}

func (e *ResponseError) Error() string {
	return "session response did not match the required JSON schema: " + strings.Join(e.ValidationErrors, "; ")
}

// TimeoutError reports that the shared generation deadline passed.
type TimeoutError struct{ Timeout time.Duration }

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("structured generation timed out after %s", e.Timeout)
}

// Attempt records what happened to one candidate during a fallback run.
type Attempt struct {
	Provider  string `json:"provider"`
	Model     string `json:"model,omitempty"`
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
	// Skipped means the candidate never ran because an earlier one spent the shared deadline; it is distinct from Available=false, which means the provider itself is unusable.
	Skipped bool `json:"skipped,omitempty"`
}

// FallbackError reports that every candidate failed.
type FallbackError struct{ Attempts []Attempt }

func (e *FallbackError) Error() string {
	if len(e.Attempts) == 0 {
		return "structured generation failed: no model is available for metadata generation"
	}
	parts := make([]string, 0, len(e.Attempts))
	for _, a := range e.Attempts {
		name := a.Provider
		if a.Model != "" {
			name += " (" + a.Model + ")"
		}
		state := "failed"
		switch {
		case a.Skipped:
			state = "skipped"
		case !a.Available:
			state = "unavailable"
		}
		if a.Error != "" {
			state += " (" + a.Error + ")"
		}
		parts = append(parts, name+": "+state)
	}
	return "structured generation failed for all providers: " + strings.Join(parts, "; ")
}

// IsGenerationFailure reports whether err came from the model side (invalid replies, every candidate failing, or the deadline), as opposed to a local error such as an unreadable diff.
func IsGenerationFailure(err error) bool {
	var re *ResponseError
	var fe *FallbackError
	var te *TimeoutError
	return errors.As(err, &re) || errors.As(err, &fe) || errors.As(err, &te)
}

// BuildPrompt appends the JSON-only instruction and the schema to a task prompt.
func BuildPrompt(prompt string, schema Schema) string {
	schemaStr := schema.marshaled
	if schemaStr == "" {
		schemaText, _ := json.MarshalIndent(schema.JSON, "", "  ")
		schemaStr = string(schemaText)
	}
	return strings.TrimSpace(prompt) + "\n\nYou must respond with JSON only that matches this JSON Schema:\n" + schemaStr
}

func buildRetryPrompt(base string, errs []string) string {
	var b strings.Builder
	b.WriteString(base)
	b.WriteString("\n\nPrevious response was invalid with validation errors:\n")
	if len(errs) == 0 {
		b.WriteString("- Unknown validation error\n")
	}
	for _, e := range errs {
		b.WriteString("- " + e + "\n")
	}
	b.WriteString("\nRespond again with JSON only that matches the schema.")
	return b.String()
}

// ExtractJSON pulls the JSON payload out of a model reply: a fenced code block first, otherwise the first balanced object or array that parses, otherwise the trimmed text.
func ExtractJSON(text string) string {
	if fenced, ok := extractFencedJSON(text); ok {
		return fenced
	}
	if s, ok := firstJSONSnippet(text); ok {
		return s
	}
	return strings.TrimSpace(text)
}

// extractFencedJSON matches ```(?:json)?[ \t]*\r?\n(.*?)\r?\n``` without regex overhead.
func extractFencedJSON(text string) (string, bool) {
	pos := 0
	for {
		idx := strings.Index(text[pos:], "```")
		if idx < 0 {
			return "", false
		}
		i := pos + idx + 3
		if strings.HasPrefix(text[i:], "json") {
			i += 4
		}
		for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
			i++
		}
		if i < len(text) && text[i] == '\r' {
			i++
		}
		if i >= len(text) || text[i] != '\n' {
			pos = pos + idx + 3
			continue
		}
		bodyStart := i + 1
		// Find the earliest \r?\n``` closing fence.
		scan := bodyStart
		for {
			nl := strings.IndexByte(text[scan:], '\n')
			if nl < 0 {
				return "", false
			}
			afterNL := scan + nl + 1
			if strings.HasPrefix(text[afterNL:], "```") {
				bodyEnd := scan + nl
				if bodyEnd > bodyStart && text[bodyEnd-1] == '\r' {
					bodyEnd--
				}
				return strings.TrimSpace(text[bodyStart:bodyEnd]), true
			}
			scan = afterNL
		}
	}
}

func firstJSONSnippet(text string) (string, bool) {
	src := strings.TrimSpace(text)
	if len(src) == 0 {
		return "", false
	}
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if ch != '{' && ch != '[' {
			continue
		}
		// A valid JSON object must begin with '"' (a quoted key) or '}' after optional whitespace.
		if ch == '{' {
			j := i + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
				j++
			}
			if j >= len(src) || (src[j] != '"' && src[j] != '}') {
				continue
			}
		}
		if s, ok := balancedCandidate(src, i); ok {
			return s, true
		}
	}
	return "", false
}

// isValidJSONString validates RFC 8259 JSON directly on a string with zero allocations.
func isValidJSONString(s string) bool {
	i, ok := skipJSONValueStr(s, 0, 0)
	if !ok {
		return false
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return i == len(s)
}

func skipJSONStringStr(s string, i int) (int, bool) {
	n := len(s)
	if i >= n || s[i] != '"' {
		return 0, false
	}
	i++
	for i < n {
		c := s[i]
		if c == '"' {
			return i + 1, true
		}
		if c == '\\' {
			i++
			if i >= n {
				return 0, false
			}
			switch s[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i++
			case 'u':
				if i+4 >= n {
					return 0, false
				}
				for k := 1; k <= 4; k++ {
					h := s[i+k]
					if !((h >= '0' && h <= '9') || (h >= 'a' && h <= 'f') || (h >= 'A' && h <= 'F')) {
						return 0, false
					}
				}
				i += 5
			default:
				return 0, false
			}
			continue
		}
		if c < 0x20 {
			return 0, false
		}
		i++
	}
	return 0, false
}

func skipJSONValueStr(s string, i, depth int) (int, bool) {
	if depth > 128 {
		return 0, false
	}
	n := len(s)
	for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	if i >= n {
		return 0, false
	}
	switch s[i] {
	case '"':
		return skipJSONStringStr(s, i)
	case '{':
		i++
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
			i++
		}
		if i < n && s[i] == '}' {
			return i + 1, true
		}
		for {
			for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
				i++
			}
			var ok bool
			i, ok = skipJSONStringStr(s, i)
			if !ok {
				return 0, false
			}
			for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
				i++
			}
			if i >= n || s[i] != ':' {
				return 0, false
			}
			i, ok = skipJSONValueStr(s, i+1, depth+1)
			if !ok {
				return 0, false
			}
			for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
				i++
			}
			if i >= n {
				return 0, false
			}
			if s[i] == ',' {
				i++
				continue
			}
			if s[i] == '}' {
				return i + 1, true
			}
			return 0, false
		}
	case '[':
		i++
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
			i++
		}
		if i < n && s[i] == ']' {
			return i + 1, true
		}
		for {
			var ok bool
			i, ok = skipJSONValueStr(s, i, depth+1)
			if !ok {
				return 0, false
			}
			for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
				i++
			}
			if i >= n {
				return 0, false
			}
			if s[i] == ',' {
				i++
				continue
			}
			if s[i] == ']' {
				return i + 1, true
			}
			return 0, false
		}
	case 't':
		if i+4 <= n && s[i:i+4] == "true" {
			return i + 4, true
		}
		return 0, false
	case 'f':
		if i+5 <= n && s[i:i+5] == "false" {
			return i + 5, true
		}
		return 0, false
	case 'n':
		if i+4 <= n && s[i:i+4] == "null" {
			return i + 4, true
		}
		return 0, false
	default:
		if s[i] == '-' {
			i++
		}
		if i >= n {
			return 0, false
		}
		if s[i] == '0' {
			i++
		} else if s[i] >= '1' && s[i] <= '9' {
			i++
			for i < n && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		} else {
			return 0, false
		}
		if i < n && s[i] == '.' {
			i++
			if i >= n || s[i] < '0' || s[i] > '9' {
				return 0, false
			}
			for i < n && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		}
		if i < n && (s[i] == 'e' || s[i] == 'E') {
			i++
			if i < n && (s[i] == '+' || s[i] == '-') {
				i++
			}
			if i >= n || s[i] < '0' || s[i] > '9' {
				return 0, false
			}
			for i < n && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		}
		return i, true
	}
}

// balancedCandidate scans forward from an opening bracket, tracking string literals, and returns the first balanced slice that is valid JSON.
func balancedCandidate(src string, start int) (string, bool) {
	open := src[start]
	closeCh := byte('}')
	if open == '[' {
		closeCh = ']'
	}
	depth := 0
	inString, escaped := false, false
	for i := start; i < len(src); i++ {
		ch := src[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case open:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				cand := src[start : i+1]
				if isValidJSONString(cand) {
					return cand, true
				}
				// Once the opening bracket is closed, no longer prefix starting at start can be valid JSON.
				return "", false
			}
		}
	}
	return "", false
}

// Generate prompts caller until its reply decodes into T and passes validate, re-prompting with the validation errors up to maxRetries times.
func Generate[T any](ctx context.Context, caller Caller, prompt string, schema Schema, validate func(*T) []string, maxRetries int) (T, error) {
	var zero T
	base := BuildPrompt(prompt, schema)
	attemptPrompt := base
	var lastResponse string
	var lastErrs []string
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		reply, err := caller(ctx, attemptPrompt)
		if err != nil {
			return zero, err
		}
		lastResponse = reply
		var out T
		if err := json.Unmarshal([]byte(ExtractJSON(reply)), &out); err != nil {
			lastErrs = []string{"Invalid JSON: " + err.Error()}
		} else if errs := validate(&out); len(errs) > 0 {
			lastErrs = errs
		} else {
			return out, nil
		}
		attemptPrompt = buildRetryPrompt(base, lastErrs)
	}
	return zero, &ResponseError{LastResponse: lastResponse, ValidationErrors: lastErrs}
}

// ProviderSource is the subset of the provider registry metadata generation needs.
type ProviderSource interface {
	Get(id string) (providers.Provider, bool)
	Snapshots(ctx context.Context) []protocol.ProviderSnapshotEntry
}

// GenerateWithFallback tries each candidate in order until one returns valid JSON. One deadline covers the whole waterfall so an outage does not multiply the wait across candidates.
func GenerateWithFallback[T any](ctx context.Context, src ProviderSource, cwd, prompt string, schema Schema, validate func(*T) []string, candidates []Candidate, timeout time.Duration) (T, error) {
	var zero T
	if len(candidates) == 0 {
		return zero, &FallbackError{}
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	snaps := src.Snapshots(ctx)
	var ready map[string]protocol.ProviderSnapshotEntry
	if len(snaps) > 8 {
		ready = make(map[string]protocol.ProviderSnapshotEntry, len(snaps))
		for i := range snaps {
			ready[snaps[i].Provider] = snaps[i]
		}
	}

	var attempts []Attempt
	for _, c := range candidates {
		if ctx.Err() != nil {
			attempts = append(attempts, Attempt{Provider: c.Provider, Model: c.Model, Error: "structured generation deadline exceeded", Skipped: true})
			log.Printf("metadata: %s deadline spent, skipping %s %s", schema.Name, c.Provider, c.Model)
			continue
		}
		p, ok := src.Get(c.Provider)
		var snap protocol.ProviderSnapshotEntry
		var known bool
		if ready != nil {
			snap, known = ready[c.Provider]
		} else {
			// Match map-overwrite semantics (last entry wins) without allocating a map.
			for i := len(snaps) - 1; i >= 0; i-- {
				if snaps[i].Provider == c.Provider {
					snap = snaps[i]
					known = true
					break
				}
			}
		}
		if !ok || !known || snap.Status != protocol.ProviderStatusReady {
			reason := "unavailable"
			if known && snap.Error != "" {
				reason = snap.Error
			}
			attempts = append(attempts, Attempt{Provider: c.Provider, Model: c.Model, Error: reason})
			log.Printf("metadata: %s skipping unavailable provider %s: %s", schema.Name, c.Provider, reason)
			continue
		}
		out, err := Generate(ctx, providerCaller(p, cwd, c), prompt, schema, validate, DefaultMaxRetries)
		if err == nil {
			if len(attempts) > 0 {
				log.Printf("metadata: %s succeeded with %s %s after %d failed candidates", schema.Name, c.Provider, c.Model, len(attempts))
			}
			return out, nil
		}
		if ctx.Err() != nil {
			err = &TimeoutError{Timeout: timeout}
		}
		attempts = append(attempts, Attempt{Provider: c.Provider, Model: c.Model, Available: true, Error: err.Error()})
		log.Printf("metadata: %s provider %s %s failed: %v", schema.Name, c.Provider, c.Model, err)
	}
	return zero, &FallbackError{Attempts: attempts}
}

// VerifyProvider uses the same permission-denying caller as metadata generation, without retries, fallback sessions or project files.
func VerifyProvider(ctx context.Context, src ProviderSource, req protocol.ProviderVerifyRequest) protocol.ProviderVerification {
	p, ok := src.Get(req.Provider)
	if !ok || req.Provider == "demo" {
		return protocol.ProviderVerification{Reason: protocol.VerifyUnavailable}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	snap := p.Snapshot(ctx)
	if !snap.Enabled || snap.Status != protocol.ProviderStatusReady {
		return protocol.ProviderVerification{Reason: protocol.VerifyUnavailable}
	}
	if req.Model != "" {
		found := false
		for _, m := range snap.Models {
			if m.ID == req.Model && m.IsSelectable {
				found = true
				break
			}
		}
		if !found {
			return protocol.ProviderVerification{Reason: protocol.VerifyModel}
		}
	}
	if c, ok := p.(interface {
		CheckConnection(context.Context) (bool, error)
	}); ok {
		if checked, err := c.CheckConnection(ctx); checked {
			switch {
			case ctx.Err() != nil:
				return protocol.ProviderVerification{Reason: protocol.VerifyTimeout}
			case err != nil:
				return protocol.ProviderVerification{Reason: protocol.VerifyFailed}
			}
			return protocol.ProviderVerification{Connected: true}
		}
	}
	dir, err := os.MkdirTemp("", "kaji-check-")
	if err != nil {
		return protocol.ProviderVerification{Reason: protocol.VerifyFailed}
	}
	defer os.RemoveAll(dir)
	call := providerCaller(p, dir, Candidate{Provider: req.Provider, Model: req.Model})
	reply, err := call(ctx, "Reply with exactly KAJI_OK and nothing else. Do not use tools.")
	if ctx.Err() != nil {
		return protocol.ProviderVerification{Reason: protocol.VerifyTimeout}
	}
	if err != nil {
		return protocol.ProviderVerification{Reason: protocol.VerifyFailed}
	}
	if strings.TrimSpace(reply) != "KAJI_OK" {
		return protocol.ProviderVerification{Reason: protocol.VerifyUnexpected}
	}
	return protocol.ProviderVerification{Connected: true}
}

// providerCaller runs each prompt as a fresh, read-only, non-persisted provider turn. Permission requests are denied: metadata generation must never read or write files or run tools.
func providerCaller(p providers.Provider, cwd string, c Candidate) Caller {
	return func(ctx context.Context, prompt string) (string, error) {
		sink := &collectSink{}
		id := "metadata-" + uuid.NewString()[:8]
		if closer, ok := p.(providers.SessionCloser); ok {
			defer closer.CloseSession(id)
		}
		res, err := p.RunTurn(ctx, providers.TurnRequest{
			SessionID:      id,
			TurnID:         "turn-" + uuid.NewString()[:8],
			Cwd:            cwd,
			Prompt:         prompt,
			Model:          c.Model,
			ThinkingOption: c.ThinkingOptionID,
			Mode:           "plan",
			AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
				return protocol.PermissionDeny, nil
			},
		}, sink)
		if err != nil {
			return "", err
		}
		if text := strings.TrimSpace(res.LastText); text != "" {
			return res.LastText, nil
		}
		return sink.text.String(), nil
	}
}

// collectSink keeps the assistant text of a headless turn and drops everything else.
type collectSink struct{ text strings.Builder }

func (s *collectSink) OnReasoningDelta(string)                                                    {}
func (s *collectSink) OnAssistantDelta(text string)                                               { s.text.WriteString(text) }
func (s *collectSink) OnToolCallStart(string, string, *protocol.ToolCallDetail)                   {}
func (s *collectSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {}
func (s *collectSink) OnTodos([]protocol.TodoItem)                                                {}
func (s *collectSink) OnNotice(string, string)                                                    {}
func (s *collectSink) OnUsage(protocol.SessionUsage)                                              {}
