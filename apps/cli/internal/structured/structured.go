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
	"regexp"
	"strings"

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
	raw      map[string]any
	resolved *jsonschema.Resolved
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

// ParseSchema parses and resolves a JSON Schema document, which must be a JSON object.
func ParseSchema(source []byte) (*Schema, error) {
	var raw any
	if err := json.Unmarshal(source, &raw); err != nil {
		return nil, fmt.Errorf("parse output schema JSON: %w", err)
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("output schema must be a JSON object")
	}
	var js jsonschema.Schema
	if err := json.Unmarshal(source, &js); err != nil {
		return nil, fmt.Errorf("parse output schema: %w", err)
	}
	resolved, err := js.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("resolve output schema: %w", err)
	}
	return &Schema{raw: obj, resolved: resolved}, nil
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

// BasePrompt appends the schema instructions to the user's task.
func (s *Schema) BasePrompt(prompt string) string {
	schemaText, _ := json.MarshalIndent(s.raw, "", "  ")
	return strings.Join([]string{
		strings.TrimSpace(prompt),
		"",
		"You must respond with JSON only that matches this JSON Schema:",
		string(schemaText),
	}, "\n")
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
		dec := json.NewDecoder(bytes.NewReader([]byte(ExtractJSON(resp))))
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

var fencedJSON = regexp.MustCompile("```(?:json)?[ \t]*\n([\\s\\S]*?)\n```")

// ExtractJSON pulls the JSON payload out of a session reply: a fenced code block if present, otherwise the first balanced object or array that parses, otherwise the trimmed text.
func ExtractJSON(text string) string {
	if m := fencedJSON.FindStringSubmatch(text); m != nil {
		return strings.TrimSpace(m[1])
	}
	source := strings.TrimSpace(text)
	for i := 0; i < len(source); i++ {
		if source[i] != '{' && source[i] != '[' {
			continue
		}
		if candidate, ok := balancedJSON(source, i); ok {
			return candidate
		}
	}
	return source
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
				if json.Valid([]byte(candidate)) {
					return candidate, true
				}
				return "", false
			}
		}
	}
	return "", false
}
