package structured

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const verdictSchema = `{
  "type": "object",
  "properties": {
    "verdict": {"type": "string", "enum": ["pass", "fail"]},
    "issues": {"type": "array", "items": {"type": "string"}}
  },
  "required": ["verdict"],
  "additionalProperties": false
}`

func TestExtractJSON(t *testing.T) {
	cases := map[string]string{
		"fenced":        "Here you go:\n```json\n{\"a\": 1}\n```\nthanks",
		"prose":         "Sure! {\"a\": 1} is the answer.",
		"braceInString": `noise {"a": "}"} tail`,
		"plain":         `{"a": 1}`,
	}
	want := map[string]string{
		"fenced":        `{"a": 1}`,
		"prose":         `{"a": 1}`,
		"braceInString": `{"a": "}"}`,
		"plain":         `{"a": 1}`,
	}
	for name, in := range cases {
		if got := ExtractJSON(in); got != want[name] {
			t.Errorf("%s: got %q want %q", name, got, want[name])
		}
	}
}

func TestLoadSchemaInlineAndFile(t *testing.T) {
	if _, err := LoadSchema(verdictSchema); err != nil {
		t.Fatalf("inline: %v", err)
	}
	path := filepath.Join(t.TempDir(), "schema.json")
	if err := os.WriteFile(path, []byte(verdictSchema), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSchema(path); err != nil {
		t.Fatalf("file: %v", err)
	}
	if _, err := LoadSchema("  "); err == nil {
		t.Fatal("expected error for empty schema")
	}
	if _, err := LoadSchema("[1,2]"); err == nil {
		t.Fatal("expected error for non-object schema")
	}
}

func TestGenerateRetriesUntilValid(t *testing.T) {
	schema, err := ParseSchema([]byte(verdictSchema))
	if err != nil {
		t.Fatal(err)
	}
	replies := []string{
		"not json at all",
		`{"verdict": "maybe"}`,
		"```json\n{\"verdict\": \"pass\", \"issues\": []}\n```",
	}
	var prompts []string
	caller := func(_ context.Context, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		return replies[len(prompts)-1], nil
	}
	out, err := Generate(context.Background(), caller, "Review the diff", schema, DefaultMaxRetries)
	if err != nil {
		t.Fatal(err)
	}
	obj, ok := out.(map[string]any)
	if !ok || obj["verdict"] != "pass" {
		t.Fatalf("unexpected output %#v", out)
	}
	if len(prompts) != 3 {
		t.Fatalf("expected 3 attempts, got %d", len(prompts))
	}
	if !strings.Contains(prompts[0], "You must respond with JSON only") || !strings.HasPrefix(prompts[0], "Review the diff") {
		t.Fatalf("base prompt missing schema instructions: %q", prompts[0])
	}
	if !strings.Contains(prompts[1], "Invalid JSON") {
		t.Fatalf("retry prompt should carry the JSON parse error: %q", prompts[1])
	}
	if !strings.Contains(prompts[2], "Previous response was invalid") {
		t.Fatalf("retry prompt should carry validation errors: %q", prompts[2])
	}
}

func TestGenerateGivesUpAfterRetries(t *testing.T) {
	schema, err := ParseSchema([]byte(verdictSchema))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	caller := func(context.Context, string) (string, error) {
		calls++
		return `{"verdict": "pass", "extra": true}`, nil
	}
	_, err = Generate(context.Background(), caller, "x", schema, 1)
	var rerr *ResponseError
	if !errors.As(err, &rerr) {
		t.Fatalf("expected ResponseError, got %v", err)
	}
	if calls != 2 || len(rerr.ValidationErrors) == 0 || rerr.LastResponse == "" {
		t.Fatalf("calls=%d errs=%v last=%q", calls, rerr.ValidationErrors, rerr.LastResponse)
	}
}

func TestGeneratePropagatesCallerError(t *testing.T) {
	schema, _ := ParseSchema([]byte(verdictSchema))
	boom := errors.New("timed out")
	_, err := Generate(context.Background(), func(context.Context, string) (string, error) { return "", boom }, "x", schema, 2)
	if !errors.Is(err, boom) {
		t.Fatalf("expected caller error, got %v", err)
	}
}
