//go:build !js

package cmdutil

import (
	"bytes"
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

// ValidateStreamFormat refuses YAML for a command that prints while something goes on: it has text or one JSON document per line.
func ValidateStreamFormat(command string) error {
	if OutputFormat() == FormatYAML {
		return fmt.Errorf("%s prints text or, with --json, one JSON document per line, but not yaml", command)
	}
	return nil
}

// StructuredOutput reports whether the command should print machine-readable data instead of human text.
func StructuredOutput() bool {
	return OutputFormat() != FormatTable
}

func PrintOutput(v any, human func()) {
	writeOutput(os.Stdout, v, human)
}

// PrintOutputIDs prints a result whose identifiers --quiet cannot find by itself, such as a list inside an object.
func PrintOutputIDs(v any, ids []string, human func()) {
	if FlagQuiet && !StructuredOutput() {
		for _, id := range ids {
			fmt.Println(id)
		}
		return
	}
	PrintOutput(v, human)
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
		ids := quietIDs(v)
		if rv := reflect.ValueOf(v); len(ids) > 0 || (rv.Kind() == reflect.Slice && rv.Len() == 0) {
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

// quietKeys are the fields that identify a result, the most specific first: a script's ID names it, its workspace only says where it runs.
var quietKeys = []string{"id", "scriptId", "sessionId", "requestId", "permissionId", "terminalId", "pluginId", "mirrorId", "runId", "winnerWorkspaceId", "workspaceId", "projectId"}

// quietListKeys identify an entry of a list that has none of quietKeys. A single result with such a field is often text the user asked for, such as a file.
var quietListKeys = []string{"groupId", "hash", "seq", "token", "identifier", "number", "path", "name"}

// quietIDs extracts the identifier of each result for --quiet output.
func quietIDs(v any) []string {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil
	}
	pick := func(m map[string]any, keys []string) string {
		for _, key := range keys {
			switch id := m[key].(type) {
			case string:
				if id != "" {
					return id
				}
			case json.Number:
				return id.String()
			}
		}
		return ""
	}
	pickNested := func(m map[string]any) string {
		if id := pick(m, quietKeys); id != "" {
			return id
		}
		for _, nested := range []string{"session", "workspace", "project"} {
			if inner, ok := m[nested].(map[string]any); ok {
				if id := pick(inner, []string{"id"}); id != "" {
					return id
				}
			}
		}
		return ""
	}
	switch t := generic.(type) {
	case []any:
		var out []string
		for _, el := range t {
			switch el := el.(type) {
			case string:
				out = append(out, el)
			case map[string]any:
				if id := FirstNonEmpty(pickNested(el), pick(el, quietListKeys)); id != "" {
					out = append(out, id)
				}
			}
		}
		return out
	case map[string]any:
		if _, ok := t["lines"]; ok {
			return nil
		}
		if id := pickNested(t); id != "" {
			return []string{id}
		}
		// An action may report its thing by what was done to it, such as {"removed": "acme"}.
		for _, key := range []string{"deleted", "removed"} {
			if id, ok := t[key].(string); ok && id != "" {
				return []string{id}
			}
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
