//go:build !js

package providers

import (
	"bytes"
	"math"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// tomlValue renders a JSON-like value as an inline TOML value for Codex `-c key=value` overrides: tables nested anywhere, arrays of tables included, become inline tables. ok is false for a value TOML cannot express, such as null.
func tomlValue(v any) (string, bool) {
	// go-toml encodes documents, so the value is encoded as the single pair `v = <value>` with every table forced inline.
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).SetTablesInline(true).Encode(map[string]any{"v": integralNumbers(v)}); err != nil {
		return "", false
	}
	line := strings.TrimSuffix(b.String(), "\n")
	if !strings.HasPrefix(line, "v = ") {
		return "", false
	}
	return strings.TrimPrefix(line, "v = "), true
}

// integralNumbers turns whole float64 numbers, as encoding/json decodes every number, into int64 so they encode as TOML integers: Codex rejects 5.0 for an integer setting.
func integralNumbers(v any) any {
	switch t := v.(type) {
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1<<53 {
			return int64(t)
		}
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, inner := range t {
			out[k] = integralNumbers(inner)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, inner := range t {
			out[i] = integralNumbers(inner)
		}
		return out
	}
	return v
}
