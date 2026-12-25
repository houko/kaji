// Package frontmatter reads the YAML front matter that opens Markdown files such as SKILL.md skills and slash command files.
package frontmatter

import (
	"bytes"
	"strings"

	"go.yaml.in/yaml/v3"
)

// clipRunes caps a one-line description.
const clipRunes = 120

var utf8BOM = []byte("\uFEFF")

func isOpenDelim(line []byte) bool {
	s, e := 0, len(line)
	for s < e && (line[s] == ' ' || line[s] == '\t' || line[s] == '\r') {
		s++
	}
	for e > s && (line[e-1] == ' ' || line[e-1] == '\t' || line[e-1] == '\r') {
		e--
	}
	return e-s == 3 && line[s] == '-' && line[s+1] == '-' && line[s+2] == '-'
}

func isCloseDelim(line []byte) bool {
	e := len(line)
	for e > 0 && (line[e-1] == ' ' || line[e-1] == '\t' || line[e-1] == '\r') {
		e--
	}
	if e != 3 {
		return false
	}
	return (line[0] == '-' && line[1] == '-' && line[2] == '-') ||
		(line[0] == '.' && line[1] == '.' && line[2] == '.')
}

// Split separates a leading `---` delimited YAML block from the Markdown body. ok is false, and body is the whole content, when the content does not open with a closed front matter block.
func Split(content []byte) (front, body []byte, ok bool) {
	content = bytes.TrimPrefix(content, utf8BOM)
	nl := bytes.IndexByte(content, '\n')
	if nl < 0 || !isOpenDelim(content[:nl]) {
		return nil, content, false
	}
	rest := content[nl+1:]
	for off := 0; off <= len(rest); {
		rel := bytes.IndexByte(rest[off:], '\n')
		var line []byte
		more := rel >= 0
		if more {
			line = rest[off : off+rel]
		} else {
			line = rest[off:]
		}
		if isCloseDelim(line) {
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
	if fast, ok := parseSimpleFields(front); ok {
		return fast, body, nil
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

// parseSimpleFields fast-paths flat top-level `key: plain-scalar` front matter
// without invoking the full yaml.v3 AST parser. Any YAML syntax that could have
// special meaning (indentation, quotes, block scalars, flow collections,
// comments inside values, colons followed by space, null keywords, duplicates)
// falls back to yaml.Unmarshal for exact YAML semantics.
func parseSimpleFields(front []byte) (map[string]string, bool) {
	type span struct{ ks, ke, vs, ve int }
	var spanBuf [16]span
	spans := spanBuf[:0]
	n := len(front)
	for off := 0; off < n; {
		lineStart := off
		lineEnd := n
		if nl := bytes.IndexByte(front[off:], '\n'); nl >= 0 {
			lineEnd = off + nl
			off = lineEnd + 1
		} else {
			off = n
		}
		if lineEnd > lineStart && front[lineEnd-1] == '\r' {
			lineEnd--
		}
		if lineStart == lineEnd {
			continue
		}
		// Any leading whitespace may be an indented nested key or multiline scalar.
		first := front[lineStart]
		if first == ' ' || first == '\t' {
			return nil, false
		}
		if first == '#' {
			continue
		}
		line := front[lineStart:lineEnd]
		if isCloseDelim(line) {
			return nil, false
		}
		colon := bytes.IndexByte(line, ':')
		if colon <= 0 {
			return nil, false
		}
		for i := 0; i < colon; i++ {
			c := line[i]
			if c == ' ' || c == '\t' || c == '\'' || c == '"' || c == '[' || c == '{' || c == '#' || c == '&' || c == '*' || c == '!' || c == '?' {
				return nil, false
			}
		}
		valStart := colon + 1
		valEnd := len(line)
		if valStart < valEnd && line[valStart] != ' ' && line[valStart] != '\t' {
			// Without whitespace after ':', YAML may treat this as a plain scalar key or URL.
			return nil, false
		}
		for valStart < valEnd && (line[valStart] == ' ' || line[valStart] == '\t') {
			valStart++
		}
		for valEnd > valStart && (line[valEnd-1] == ' ' || line[valEnd-1] == '\t') {
			valEnd--
		}
		if valStart == valEnd {
			// Empty value could be a nested mapping/sequence on following lines.
			return nil, false
		}
		// Reject YAML indicator starts.
		switch line[valStart] {
		case '\'', '"', '|', '>', '[', '{', '&', '*', '!', '%', '@', '`', '?', '-', ':', '#', ',':
			return nil, false
		}
		// Reject trailing colon, inline comments (" #" / "\t#"), or mapping separators (": " / ":\t").
		if line[valEnd-1] == ':' {
			return nil, false
		}
		for i := valStart; i < valEnd; i++ {
			c := line[i]
			if c == '#' && i > valStart && (line[i-1] == ' ' || line[i-1] == '\t') {
				return nil, false
			}
			if c == ':' && i+1 < valEnd && (line[i+1] == ' ' || line[i+1] == '\t') {
				return nil, false
			}
		}
		vlen := valEnd - valStart
		// Reject YAML null/tilde literals which nodeText maps to "".
		if (vlen == 1 && line[valStart] == '~') ||
			(vlen == 4 && bytes.EqualFold(line[valStart:valEnd], []byte("null"))) {
			return nil, false
		}
		spans = append(spans, span{
			ks: lineStart,
			ke: lineStart + colon,
			vs: lineStart + valStart,
			ve: lineStart + valEnd,
		})
	}
	if len(spans) == 0 {
		return map[string]string{}, true
	}
	// Single string conversion for all keys and values.
	frontStr := string(front)
	out := make(map[string]string, len(spans))
	for _, sp := range spans {
		key := frontStr[sp.ks:sp.ke]
		if _, dup := out[key]; dup {
			return nil, false
		}
		out[key] = frontStr[sp.vs:sp.ve]
	}
	return out, true
}

// Lead returns the first non-empty, non-heading line of a Markdown body, clipped like Clip, as a fallback description.
func Lead(body []byte) string {
	rest := body
	for len(rest) > 0 {
		var line []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = nil
		}
		t := bytes.TrimSpace(line)
		if len(t) > 0 && t[0] != '#' {
			return Clip(string(t))
		}
	}
	return ""
}

// Clip shortens a one-line description to 120 runes plus an ellipsis.
func Clip(s string) string {
	if len(s) <= clipRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == clipRunes {
			return s[:i] + "…"
		}
		n++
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

// mayBeInvalidYAMLValue quickly reports whether value contains any character
// that could make `key: value` invalid YAML when unquoted.
func mayBeInvalidYAMLValue(v []byte) bool {
	if len(v) == 0 {
		return false
	}
	switch v[0] {
	case '\'', '"', '[', '{', '*', '&', '!', '%', '@', '`', '?', '|', '>', ',', ':', '-':
		return true
	}
	if v[len(v)-1] == ':' {
		return true
	}
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case ':', '[', ']', '{', '}', '#', ',', '\'', '"':
			return true
		}
	}
	return false
}

// quoteInvalidValues single-quotes the value of every top-level `key: value` line that is not valid YAML on its own, leaving indented lines (nested keys, block scalar content) untouched.
func quoteInvalidValues(front []byte) []byte {
	var b bytes.Buffer
	b.Grow(len(front) + 32)
	rest := front
	for len(rest) > 0 {
		var line []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = nil
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		key, rawVal, ok := bytes.Cut(line, []byte{':'})
		value := bytes.TrimSpace(rawVal)
		if ok && len(key) > 0 && len(bytes.TrimSpace(key)) == len(key) && key[0] != '#' && len(value) > 0 && mayBeInvalidYAMLValue(value) {
			var probe map[string]any
			if yaml.Unmarshal(line, &probe) != nil {
				b.Write(key)
				b.WriteString(": '")
				for _, ch := range value {
					if ch == '\'' {
						b.WriteString("''")
					} else {
						b.WriteByte(ch)
					}
				}
				b.WriteString("'\n")
				continue
			}
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}
