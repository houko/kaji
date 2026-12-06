//go:build !js

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"go.yaml.in/yaml/v3"
)

// Global output options, mirroring Paseo's `-o/--format`, `-q/--quiet` and `--no-headers`.
var (
	flagFormat    string
	flagQuiet     bool
	flagNoHeaders bool
)

const (
	formatTable = "table"
	formatJSON  = "json"
	formatYAML  = "yaml"
)

// outputFormat resolves the effective format; --json is an alias for --format json.
func outputFormat() string {
	if flagJSONOut {
		return formatJSON
	}
	f := strings.ToLower(strings.TrimSpace(flagFormat))
	if f == "" {
		return formatTable
	}
	return f
}

func validateOutputFlags() error {
	switch outputFormat() {
	case formatTable, formatJSON, formatYAML:
		return nil
	default:
		return fmt.Errorf("unsupported --format %q (use table, json or yaml)", flagFormat)
	}
}

// structuredOutput reports whether the command should print machine-readable data instead of human text.
func structuredOutput() bool {
	return outputFormat() != formatTable
}

func printOutput(v any, human func()) {
	writeOutput(os.Stdout, v, human)
}

func writeOutput(w io.Writer, v any, human func()) {
	switch outputFormat() {
	case formatJSON:
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(w, string(b))
		return
	case formatYAML:
		b, err := toYAML(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		fmt.Fprint(w, string(b))
		return
	}
	if flagQuiet {
		if ids := quietIDs(v); len(ids) > 0 {
			for _, id := range ids {
				fmt.Fprintln(w, id)
			}
			return
		}
	}
	human()
}

// toYAML renders through JSON first so YAML keys match the protocol's json tags.
func toYAML(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	return yaml.Marshal(generic)
}

// quietIDs extracts the identifier of each result for --quiet output.
func quietIDs(v any) []string {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil
	}
	pick := func(m map[string]any) string {
		for _, key := range []string{"id", "agentId", "requestId", "permissionId", "workspaceId", "projectId"} {
			if s, ok := m[key].(string); ok && s != "" {
				return s
			}
		}
		for _, nested := range []string{"agent", "workspace", "project"} {
			if inner, ok := m[nested].(map[string]any); ok {
				if s, ok := inner["id"].(string); ok && s != "" {
					return s
				}
			}
		}
		return ""
	}
	switch t := generic.(type) {
	case []any:
		var out []string
		for _, el := range t {
			if m, ok := el.(map[string]any); ok {
				if id := pick(m); id != "" {
					out = append(out, id)
				}
			}
		}
		return out
	case map[string]any:
		if id := pick(t); id != "" {
			return []string{id}
		}
	}
	return nil
}

// printTable writes aligned columns, honoring --no-headers.
func printTable(headers []string, rows [][]string) {
	writeTable(os.Stdout, headers, rows)
}

func writeTable(w io.Writer, headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if !flagNoHeaders {
		fmt.Fprintln(tw, strings.Join(headers, "\t"))
	}
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	_ = tw.Flush()
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
