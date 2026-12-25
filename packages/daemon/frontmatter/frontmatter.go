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

// parseSimpleFields fast-paths flat top-level front matter (including common
// unquoted Claude Code command values that quoteInvalidValues single-quotes,
// null/~ literals, and simple plain flow sequences like [Bash, Read, Edit])
// without invoking the full yaml.v3 AST parser. Any indented block, multiline
// construct, quoted string, flow mapping, inline comment, anchor/tag, or
// ambiguous syntax falls back to yaml.Unmarshal for exact YAML semantics.
func parseSimpleFields(front []byte) (map[string]string, bool) {
	type spanKind uint8
	const (
		spanRaw spanKind = iota
		spanEmpty
		spanFlowSeq
	)
	type span struct {
		ks, ke, vs, ve int
		kind           spanKind
	}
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
		// Any leading whitespace may be an indented nested key, block sequence, or block scalar.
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
			return nil, false
		}
		for valStart < valEnd && (line[valStart] == ' ' || line[valStart] == '\t') {
			valStart++
		}
		for valEnd > valStart && (line[valEnd-1] == ' ' || line[valEnd-1] == '\t') {
			valEnd--
		}
		if valStart == valEnd {
			// Empty value with no indented lines anywhere in front is !!null -> "".
			spans = append(spans, span{ks: lineStart, ke: lineStart + colon, kind: spanEmpty})
			continue
		}
		val := line[valStart:valEnd]
		vlen := len(val)
		if (vlen == 1 && val[0] == '~') || (vlen == 4 && bytes.EqualFold(val, []byte("null"))) {
			spans = append(spans, span{ks: lineStart, ke: lineStart + colon, kind: spanEmpty})
			continue
		}

		// Handle values starting with '[': either a simple valid flow sequence `[A, B]`
		// or an invalid unquoted pattern like `[pr-number] [priority]` that quoteInvalidValues quotes.
		if val[0] == '[' {
			if canonical, ok := classifySimpleBracketValue(val); ok {
				k := spanRaw
				if !canonical {
					k = spanFlowSeq
				}
				spans = append(spans, span{
					ks: lineStart, ke: lineStart + colon,
					vs: lineStart + valStart, ve: lineStart + valEnd,
					kind: k,
				})
				continue
			}
			return nil, false
		}

		// Reject other YAML indicator starts.
		switch val[0] {
		case '\'', '"', '|', '>', '{', '&', '*', '!', '%', '@', '`', '?', '-', ':', '#', ',':
			return nil, false
		}
		// Reject inline comments (" #" / "\t#") and trailing colon.
		if val[vlen-1] == ':' {
			return nil, false
		}
		hasMappingSep := false
		for i := 0; i < vlen; i++ {
			c := val[i]
			if c == '#' && i > 0 && (val[i-1] == ' ' || val[i-1] == '\t') {
				return nil, false
			}
			if c == ':' && i+1 < vlen && (val[i+1] == ' ' || val[i+1] == '\t') {
				hasMappingSep = true
			}
		}
		if hasMappingSep {
			// Unquoted `: ` inside a plain scalar is invalid YAML, so quoteInvalidValues
			// single-quotes the whole value; fall back if '#' appears anywhere to stay conservative.
			if bytes.IndexByte(val, '#') >= 0 {
				return nil, false
			}
		}
		spans = append(spans, span{
			ks:   lineStart,
			ke:   lineStart + colon,
			vs:   lineStart + valStart,
			ve:   lineStart + valEnd,
			kind: spanRaw,
		})
	}
	if len(spans) == 0 {
		return map[string]string{}, true
	}
	// Single string conversion for all keys and raw values.
	frontStr := string(front)
	out := make(map[string]string, len(spans))
	for _, sp := range spans {
		key := frontStr[sp.ks:sp.ke]
		if _, dup := out[key]; dup {
			return nil, false
		}
		switch sp.kind {
		case spanEmpty:
			out[key] = ""
		case spanRaw:
			out[key] = frontStr[sp.vs:sp.ve]
		case spanFlowSeq:
			out[key] = formatSimpleFlowSeq(front[sp.vs:sp.ve])
		}
	}
	return out, true
}

// classifySimpleBracketValue classifies a value starting with '['.
// Returns (rawMatchesOutput, ok):
//   - (true, true): value is either a canonical simple flow sequence `[A, B]` or an unambiguously
//     invalid unquoted pattern like `[pr-number] [priority]` that quoteInvalidValues quotes verbatim.
//   - (false, true): valid simple flow sequence needing comma/space normalization to `[A, B]`.
//   - (false, false): ambiguous/complex syntax; caller should fall back to yaml.Unmarshal.
func classifySimpleBracketValue(val []byte) (rawMatches bool, ok bool) {
	if bytes.IndexByte(val, '#') >= 0 || bytes.IndexByte(val, '"') >= 0 || bytes.IndexByte(val, '\'') >= 0 {
		return false, false
	}
	closeIdx := bytes.IndexByte(val[1:], ']')
	if closeIdx < 0 {
		return false, false
	}
	closePos := 1 + closeIdx
	// Reject nested '[' inside the first bracket pair.
	if bytes.IndexByte(val[1:closePos], '[') >= 0 {
		return false, false
	}
	if closePos < len(val)-1 {
		// Trailing non-whitespace after closing ']' (e.g. `[pr-number] [priority]`) is
		// invalid YAML on its own; quoteInvalidValues single-quotes the entire value verbatim.
		return true, true
	}
	// Single `[...]` flow sequence: verify every comma-separated item is a plain identifier.
	inner := val[1:closePos]
	if len(inner) == 0 {
		return true, true
	}
	canonical := true
	pos := 0
	for {
		comma := bytes.IndexByte(inner[pos:], ',')
		var seg []byte
		if comma >= 0 {
			seg = inner[pos : pos+comma]
		} else {
			seg = inner[pos:]
		}
		if pos == 0 {
			if len(seg) > 0 && (seg[0] == ' ' || seg[0] == '\t') {
				canonical = false
			}
		} else {
			if len(seg) == 0 || seg[0] != ' ' || (len(seg) > 1 && (seg[1] == ' ' || seg[1] == '\t')) {
				canonical = false
			}
		}
		if len(seg) > 0 && (seg[len(seg)-1] == ' ' || seg[len(seg)-1] == '\t') {
			canonical = false
		}
		trimmed := bytes.Trim(seg, " \t")
		if !isSafePlainFlowItem(trimmed) {
			return false, false
		}
		if comma < 0 {
			break
		}
		pos += comma + 1
	}
	return canonical, true
}

func isSafePlainFlowItem(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	// Require starting ASCII letter so YAML numeric/symbol/null edge cases fall back cleanly.
	c0 := b[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z')) {
		return false
	}
	for i := 1; i < len(b); i++ {
		c := b[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '/') {
			return false
		}
	}
	// Reject YAML 1.1/1.2 boolean/null words that yaml.Marshal may quote or normalize.
	switch len(b) {
	case 1:
		return c0 != 'y' && c0 != 'Y' && c0 != 'n' && c0 != 'N'
	case 2:
		return !bytes.EqualFold(b, []byte("no")) && !bytes.EqualFold(b, []byte("on"))
	case 3:
		return !bytes.EqualFold(b, []byte("yes")) && !bytes.EqualFold(b, []byte("off"))
	case 4:
		return !bytes.EqualFold(b, []byte("true")) && !bytes.EqualFold(b, []byte("null"))
	case 5:
		return !bytes.EqualFold(b, []byte("false"))
	}
	return true
}

func formatSimpleFlowSeq(val []byte) string {
	inner := val[1 : len(val)-1]
	var sb strings.Builder
	sb.Grow(len(val) + 4)
	sb.WriteByte('[')
	pos := 0
	first := true
	for {
		comma := bytes.IndexByte(inner[pos:], ',')
		var seg []byte
		if comma >= 0 {
			seg = inner[pos : pos+comma]
		} else {
			seg = inner[pos:]
		}
		trimmed := bytes.Trim(seg, " \t")
		if !first {
			sb.WriteString(", ")
		}
		first = false
		sb.Write(trimmed)
		if comma < 0 {
			break
		}
		pos += comma + 1
	}
	sb.WriteByte(']')
	return sb.String()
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
