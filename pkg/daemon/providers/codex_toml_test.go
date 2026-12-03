//go:build !js

package providers

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestTomlValue(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
		back any
	}{
		{"string", "never", `'never'`, "never"},
		{"quotes and control characters", "say \"hi\"\n\x01'", `"say \"hi\"\n\u0001'"`, "say \"hi\"\n\x01'"},
		{"unicode", "日本語 ✓", `'日本語 ✓'`, "日本語 ✓"},
		{"whole JSON number", float64(5), `5`, int64(5)},
		{"fraction", 1.5, `1.5`, 1.5},
		{"bool", true, `true`, true},
		{"string list", []string{"--stdio", "-v"}, `['--stdio', '-v']`, []any{"--stdio", "-v"}},
		{"nested table", map[string]any{"web_search": true, "limits": map[string]any{"max": float64(3)}}, `{limits = {max = 3}, web_search = true}`, map[string]any{"web_search": true, "limits": map[string]any{"max": int64(3)}}},
		{"tables in an array", []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}}, `[{name = 'a'}, {name = 'b'}]`, []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}}},
		{"string map", map[string]string{"Authorization": "Bearer tok"}, `{Authorization = 'Bearer tok'}`, map[string]any{"Authorization": "Bearer tok"}},
	}
	for _, c := range cases {
		got, ok := tomlValue(c.in)
		if !ok || got != c.want {
			t.Errorf("%s: tomlValue = %q, %v; want %q", c.name, got, ok, c.want)
			continue
		}
		var doc map[string]any
		if err := toml.Unmarshal([]byte("v = "+got), &doc); err != nil {
			t.Errorf("%s: %q is not valid TOML: %v", c.name, got, err)
			continue
		}
		if !reflect.DeepEqual(doc["v"], c.back) {
			t.Errorf("%s: %q decodes to %#v, want %#v", c.name, got, doc["v"], c.back)
		}
	}
	if got, ok := tomlValue(nil); ok {
		t.Errorf("null has no TOML form, got %q", got)
	}
}

func TestCodexExecConfigArgsAreValidTOML(t *testing.T) {
	args := codexExecConfigArgs(TurnRequest{
		Options: map[string]any{
			"approval_policy":          "never",
			"profile":                  nil,
			"tools":                    []any{map[string]any{"name": "web", "timeout": float64(30)}},
			"notes":                    "line one\nline two \"quoted\"",
			"shell_environment_policy": map[string]any{"set": map[string]any{"A.B": "1"}},
		},
		Launch: LaunchOverride{Env: map[string]string{"OPENAI_BASE_URL": "https://relay.example.com/", "OPENAI_API_KEY": "sk-test"}, ProfileID: "my-codex", ProfileLabel: "My Codex"},
	})
	got := strings.Join(args, "\n")
	want := strings.Join([]string{
		"-c", "approval_policy='never'",
		"-c", "model_provider='kaji:my-codex'",
		"-c", "model_providers.kaji:my-codex.base_url='https://relay.example.com/v1'",
		"-c", "model_providers.kaji:my-codex.env_key='OPENAI_API_KEY'",
		"-c", "model_providers.kaji:my-codex.name='My Codex'",
		"-c", "model_providers.kaji:my-codex.requires_openai_auth=false",
		"-c", "model_providers.kaji:my-codex.wire_api='responses'",
		"-c", `notes="line one\nline two \"quoted\""`,
		"-c", "shell_environment_policy.set={'A.B' = '1'}",
		"-c", "tools=[{name = 'web', timeout = 30}]",
	}, "\n")
	if got != want {
		t.Fatalf("args\n got %s\nwant %s", got, want)
	}
	// Codex parses each value as TOML after the first "=".
	for i := 1; i < len(args); i += 2 {
		_, value, _ := strings.Cut(args[i], "=")
		var doc map[string]any
		if err := toml.Unmarshal([]byte("v = "+value), &doc); err != nil {
			t.Errorf("-c %s has no valid TOML value: %v", args[i], err)
		}
	}
}
