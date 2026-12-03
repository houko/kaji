// Package frontmatter reads the YAML front matter that opens Markdown files such as SKILL.md skills and slash command files.
package frontmatter

import (
	"bytes"
	"strings"

	"go.yaml.in/yaml/v3"
)

// clipRunes caps a one-line description.
const clipRunes = 120

// Split separates a leading `---` delimited YAML block from the Markdown body. ok is false, and body is the whole content, when the content does not open with a closed front matter block.
func Split(content []byte) (front, body []byte, ok bool) {
	content = bytes.TrimPrefix(content, []byte("\uFEFF"))
	first, rest, found := bytes.Cut(content, []byte("\n"))
	if !found || string(bytes.TrimSpace(first)) != "---" {
		return nil, content, false
	}
	for off := 0; off <= len(rest); {
		line, _, more := bytes.Cut(rest[off:], []byte("\n"))
		if t := string(bytes.TrimRight(line, " \t\r")); t == "---" || t == "..." {
			end := off + len(line)
			if more {
				end++
			}
			return rest[:off], rest[end:], true
		}
		if !more {
			break
		}
		off += len(line) + 1
	}
	return nil, content, false
}

// Fields decodes the front matter into a map from each top-level key to its text: scalars (including block scalars and quoted strings) give their value, and sequences or mappings give their flow-style YAML. A file without front matter yields an empty map; the body is returned either way.
func Fields(content []byte) (map[string]string, []byte, error) {
	front, body, ok := Split(content)
	if !ok {
		return map[string]string{}, body, nil
	}
	var nodes map[string]yaml.Node
	if err := yaml.Unmarshal(front, &nodes); err != nil {
		// Claude Code command files commonly carry unquoted values that are not valid YAML, such as `argument-hint: [pr-number] [priority]`; quote such values and parse once more before giving up.
		if retryErr := yaml.Unmarshal(quoteInvalidValues(front), &nodes); retryErr != nil {
			return map[string]string{}, body, err
		}
	}
	out := make(map[string]string, len(nodes))
	for key, node := range nodes {
		out[key] = nodeText(&node)
	}
	return out, body, nil
}

// Lead returns the first non-empty, non-heading line of a Markdown body, clipped like Clip, as a fallback description.
func Lead(body []byte) string {
	for line := range strings.Lines(string(body)) {
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
			return Clip(t)
		}
	}
	return ""
}

// Clip shortens a one-line description to 120 runes plus an ellipsis.
func Clip(s string) string {
	if r := []rune(s); len(r) > clipRunes {
		return string(r[:clipRunes]) + "…"
	}
	return s
}

func nodeText(node *yaml.Node) string {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			return ""
		}
		return strings.TrimSpace(node.Value)
	case yaml.AliasNode:
		if node.Alias != nil {
			return nodeText(node.Alias)
		}
		return ""
	default:
		flow := *node
		flow.Style |= yaml.FlowStyle
		b, err := yaml.Marshal(&flow)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
}

// quoteInvalidValues single-quotes the value of every top-level `key: value` line that is not valid YAML on its own, leaving indented lines (nested keys, block scalar content) untouched.
func quoteInvalidValues(front []byte) []byte {
	var b bytes.Buffer
	for line := range strings.Lines(string(front)) {
		text := strings.TrimRight(line, "\r\n")
		key, value, ok := strings.Cut(text, ":")
		value = strings.TrimSpace(value)
		if ok && key != "" && key == strings.TrimSpace(key) && !strings.HasPrefix(key, "#") && value != "" {
			var probe map[string]any
			if yaml.Unmarshal([]byte(text), &probe) != nil {
				text = key + ": '" + strings.ReplaceAll(value, "'", "''") + "'"
			}
		}
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return b.Bytes()
}
