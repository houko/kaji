//go:build !js

package cmdutil

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"text/tabwriter"

	"go.yaml.in/yaml/v3"
)

// Global output options, mirroring Paseo's `-o/--format`, `-q/--quiet` and `--no-headers`.
var (
	FlagFormat    string
	FlagQuiet     bool
	FlagNoHeaders bool
)

const (
	FormatTable = "table"
	FormatJSON  = "json"
	FormatYAML  = "yaml"
)

// OutputFormat resolves the effective format; --json is an alias for --format json.
func OutputFormat() string {
	if FlagJSONOut {
		return FormatJSON
	}
	f := strings.ToLower(strings.TrimSpace(FlagFormat))
	if f == "" {
		return FormatTable
	}
	return f
}

func ValidateOutputFlags() error {
	switch OutputFormat() {
	case FormatTable, FormatJSON, FormatYAML:
		return nil
	default:
		return fmt.Errorf("unsupported --format %q (use table, json or yaml)", FlagFormat)
	}
}

// StructuredOutput reports whether the command should print machine-readable data instead of human text.
func StructuredOutput() bool {
	return OutputFormat() != FormatTable
}

func PrintOutput(v any, human func()) {
	writeOutput(os.Stdout, v, human)
}

// PrintDone reports a finished action on one thing: its name and ID as data, or the sentence for people.
func PrintDone(action, id, sentence string) {
	res := map[string]any{"action": action}
	if id != "" {
		res["id"] = id
	}
	PrintOutput(res, func() { fmt.Println(sentence) })
}

func writeOutput(w io.Writer, v any, human func()) {
	// The daemon answers an empty list with null, which would break a script that iterates the output.
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.IsNil() {
		v = []any{}
	}
	switch OutputFormat() {
	case FormatJSON:
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(w, string(b))
		return
	case FormatYAML:
		b, err := ToYAML(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		fmt.Fprint(w, string(b))
		return
	}
	if FlagQuiet {
		if ids := quietIDs(v); len(ids) > 0 {
			for _, id := range ids {
				fmt.Fprintln(w, id)
			}
			return
		}
	}
	human()
}

// ToYAML renders through JSON first so YAML keys match the protocol's json tags.
func ToYAML(v any) ([]byte, error) {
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
		for _, key := range []string{"id", "sessionId", "requestId", "permissionId", "workspaceId", "projectId"} {
			if s, ok := m[key].(string); ok && s != "" {
				return s
			}
		}
		for _, nested := range []string{"session", "workspace", "project"} {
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

// PrintTable writes aligned columns, honoring --no-headers.
func PrintTable(headers []string, rows [][]string) {
	writeTable(os.Stdout, headers, rows)
}

func writeTable(w io.Writer, headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if !FlagNoHeaders {
		fmt.Fprintln(tw, strings.Join(headers, "\t"))
	}
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	_ = tw.Flush()
}

func OrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
