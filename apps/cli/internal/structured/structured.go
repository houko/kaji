// Package structured asks a coding agent for a JSON reply that matches a JSON Schema, validating the reply and re-prompting with the validation errors until it conforms or the retry budget runs out.
package structured

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/google/jsonschema-go/jsonschema"
)

// DefaultMaxRetries matches Paseo's structured run: the first attempt plus two corrective re-prompts.
const DefaultMaxRetries = 2

// Caller sends one prompt to the session and returns its final assistant message.
type Caller func(ctx context.Context, prompt string) (string, error)

// ResponseError reports that the session never produced JSON matching the schema.
type ResponseError struct {
	LastResponse     string
	ValidationErrors []string
}

func (e *ResponseError) Error() string {
	return "session response did not match the required JSON schema"
}

// Schema is a parsed JSON Schema ready for validation.
type Schema struct {
	source     []byte
	resolved   *jsonschema.Resolved
	prettyOnce sync.Once
	pretty     string
}

// LoadSchema accepts either an inline JSON object or a path to a JSON schema file, mirroring `paseo run --output-schema`.
func LoadSchema(value string) (*Schema, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, errors.New("--output-schema cannot be empty")
	}
	source := []byte(trimmed)
	if !strings.HasPrefix(trimmed, "{") {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read output schema file %s: %w", trimmed, err)
		}
		source = b
	}
	return ParseSchema(source)
}

func firstNonSpaceByte(b []byte) byte {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return c
		}
	}
	return 0
}

const schemaCacheSlots = 16

var (
	schemaCacheMu   sync.RWMutex
	schemaCacheRing [schemaCacheSlots]*Schema
	schemaCacheNext int
)

// ParseSchema parses and resolves a JSON Schema document, which must be a JSON object.
func ParseSchema(source []byte) (*Schema, error) {
	if len(source) > 0 && len(source) <= 64*1024 {
		schemaCacheMu.RLock()
		for _, cached := range schemaCacheRing {
			if cached != nil && len(cached.source) == len(source) && bytes.Equal(cached.source, source) {
				schemaCacheMu.RUnlock()
				return cached, nil
			}
		}
		schemaCacheMu.RUnlock()
	}
	if firstNonSpaceByte(source) != '{' {
		if !json.Valid(source) {
			var dummy any
			if err := json.Unmarshal(source, &dummy); err != nil {
				return nil, fmt.Errorf("parse output schema JSON: %w", err)
			}
		}
		return nil, errors.New("output schema must be a JSON object")
	}
	var js jsonschema.Schema
	if err := json.Unmarshal(source, &js); err != nil {
		if !json.Valid(source) {
			return nil, fmt.Errorf("parse output schema JSON: %w", err)
		}
		return nil, fmt.Errorf("parse output schema: %w", err)
	}
	resolved, err := js.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("resolve output schema: %w", err)
	}
	srcCopy := make([]byte, len(source))
	copy(srcCopy, source)
	out := &Schema{source: srcCopy, resolved: resolved}
	if len(srcCopy) <= 64*1024 {
		schemaCacheMu.Lock()
		schemaCacheRing[schemaCacheNext] = out
		schemaCacheNext = (schemaCacheNext + 1) % schemaCacheSlots
		schemaCacheMu.Unlock()
	}
	return out, nil
}

// Validate checks a decoded JSON value and returns human-readable errors, or nil when it conforms.
func (s *Schema) Validate(value any) []string {
	err := s.resolved.Validate(value)
	if err == nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(err.Error(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func (s *Schema) prettyJSON() string {
	s.prettyOnce.Do(func() {
		var buf bytes.Buffer
		if err := json.Indent(&buf, s.source, "", "  "); err == nil {
			s.pretty = buf.String()
			return
		}
		s.pretty = string(s.source)
	})
	return s.pretty
}

// BasePrompt appends the schema instructions to the user's task.
func (s *Schema) BasePrompt(prompt string) string {
	const header = "\n\nYou must respond with JSON only that matches this JSON Schema:\n"
	trimmed := strings.TrimSpace(prompt)
	schemaText := s.prettyJSON()
	var b strings.Builder
	b.Grow(len(trimmed) + len(header) + len(schemaText))
	b.WriteString(trimmed)
	b.WriteString(header)
	b.WriteString(schemaText)
	return b.String()
}

func retryPrompt(basePrompt string, errs []string) string {
	formatted := "- Unknown validation error"
	if len(errs) > 0 {
		lines := make([]string, len(errs))
		for i, e := range errs {
			lines[i] = "- " + e
		}
		formatted = strings.Join(lines, "\n")
	}
	return strings.Join([]string{
		basePrompt,
		"",
		"Previous response was invalid with validation errors:",
		formatted,
		"",
		"Respond again with JSON only that matches the schema.",
	}, "\n")
}

// Generate runs the prompt/validate/re-prompt loop and returns the first conforming JSON value.
func Generate(ctx context.Context, caller Caller, prompt string, schema *Schema, maxRetries int) (any, error) {
	if maxRetries < 0 {
		maxRetries = 0
	}
	base := schema.BasePrompt(prompt)
	attempt := base
	var lastResponse string
	var lastErrs []string
	for i := 0; i <= maxRetries; i++ {
		resp, err := caller(ctx, attempt)
		if err != nil {
			return nil, err
		}
		lastResponse = resp
		var parsed any
		dec := json.NewDecoder(strings.NewReader(ExtractJSON(resp)))
		if err := dec.Decode(&parsed); err != nil {
			lastErrs = []string{"Invalid JSON: " + err.Error()}
			attempt = retryPrompt(base, lastErrs)
			continue
		}
		errs := schema.Validate(parsed)
		if len(errs) == 0 {
			return parsed, nil
		}
		lastErrs = errs
		attempt = retryPrompt(base, lastErrs)
	}
	return nil, &ResponseError{LastResponse: lastResponse, ValidationErrors: lastErrs}
}

// extractFencedJSON matches ```` ```(?:json)?[ \t]*\n([\s\S]*?)\n``` ```` without regex backtracking.
func extractFencedJSON(text string) (string, bool) {
	search := 0
	for search < len(text) {
		idx := strings.Index(text[search:], "```")
		if idx < 0 {
			return "", false
		}
		p := search + idx + 3
		if strings.HasPrefix(text[p:], "json") {
			p += 4
		}
		for p < len(text) && (text[p] == ' ' || text[p] == '\t') {
			p++
		}
		if p < len(text) && text[p] == '\n' {
			bodyStart := p + 1
			closeIdx := strings.Index(text[bodyStart:], "\n```")
			if closeIdx >= 0 {
				return strings.TrimSpace(text[bodyStart : bodyStart+closeIdx]), true
			}
			return "", false
		}
		search += idx + 3
	}
	return "", false
}

// ExtractJSON pulls the JSON payload out of a session reply: a fenced code block if present, otherwise the first balanced object or array that parses, otherwise the trimmed text.
func ExtractJSON(text string) string {
	if fenced, ok := extractFencedJSON(text); ok {
		return fenced
	}
	source := strings.TrimSpace(text)
	nextBrace := strings.IndexByte(source, '{')
	nextBracket := strings.IndexByte(source, '[')
	for nextBrace >= 0 || nextBracket >= 0 {
		var i int
		if nextBrace >= 0 && (nextBracket < 0 || nextBrace < nextBracket) {
			i = nextBrace
			if rel := strings.IndexByte(source[i+1:], '{'); rel >= 0 {
				nextBrace = i + 1 + rel
			} else {
				nextBrace = -1
			}
		} else {
			i = nextBracket
			if rel := strings.IndexByte(source[i+1:], '['); rel >= 0 {
				nextBracket = i + 1 + rel
			} else {
				nextBracket = -1
			}
		}
		if !couldStartJSONContainer(source, i) {
			continue
		}
		if candidate, ok := balancedJSON(source, i); ok {
			return candidate
		}
	}
	return source
}

func skipJSONSpace(s string, i int) int {
	for i < len(s) {
		c := s[i]
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			break
		}
		i++
	}
	return i
}

// couldStartJSONContainer rejects prose occurrences of '{' or '[' in O(1) before scanning for matching braces.
func couldStartJSONContainer(s string, start int) bool {
	j := skipJSONSpace(s, start+1)
	if j >= len(s) {
		return false
	}
	c := s[j]
	if s[start] == '{' {
		if c == '}' {
			return true
		}
		if c != '"' {
			return false
		}
		// Check that the key string terminates cleanly and is followed by ':'.
		k := j + 1
		escaped := false
		for k < len(s) {
			ch := s[k]
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				colon := skipJSONSpace(s, k+1)
				return colon < len(s) && s[colon] == ':'
			} else if ch < 0x20 {
				return false
			}
			k++
		}
		return false
	}
	// Array '[': first token must be ']' or a JSON value starter.
	return c == ']' || c == '{' || c == '[' || c == '"' || c == 't' || c == 'f' || c == 'n' || c == '-' || (c >= '0' && c <= '9')
}

// balancedJSON scans from start to the matching close bracket, skipping string contents, and returns the slice when it is valid JSON.
func balancedJSON(source string, start int) (string, bool) {
	open := source[start]
	closer := byte('}')
	if open == '[' {
		closer = ']'
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(source); i++ {
		ch := source[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			case ch < 0x20:
				return "", false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case open:
			depth++
		case closer:
			depth--
			if depth == 0 {
				candidate := strings.TrimSpace(source[start : i+1])
				if json.Valid(unsafe.Slice(unsafe.StringData(candidate), len(candidate))) {
					return candidate, true
				}
				return "", false
			}
		}
	}
	return "", false
}
