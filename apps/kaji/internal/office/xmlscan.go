package office

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

var errMalformedXML = errors.New("malformed XML")

type xmlTokenKind uint8

const (
	xmlEOF xmlTokenKind = iota
	xmlStart
	xmlEnd
	xmlCharData
	xmlCData
)

// xmlScanner is a zero-allocation streaming pull scanner over UTF-8 XML bytes.
// Slices returned by next() alias data and remain valid until data is released.
type xmlScanner struct {
	data         []byte
	pos          int
	pendingClose []byte
	err          error
}

func newXMLScanner(data []byte) xmlScanner {
	// Skip optional UTF-8 BOM.
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	return xmlScanner{data: data}
}

func xmlLocalName(raw []byte) []byte {
	if i := bytes.IndexByte(raw, ':'); i >= 0 {
		return raw[i+1:]
	}
	return raw
}

func isXMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func (s *xmlScanner) next() (kind xmlTokenKind, name, attrs, text []byte) {
	if s.pendingClose != nil {
		name = s.pendingClose
		s.pendingClose = nil
		return xmlEnd, name, nil, nil
	}
	data := s.data
	n := len(data)
	for s.pos < n {
		p := s.pos
		if data[p] != '<' {
			rel := bytes.IndexByte(data[p:], '<')
			if rel < 0 {
				s.pos = n
				return xmlCharData, nil, nil, data[p:n]
			}
			s.pos = p + rel
			return xmlCharData, nil, nil, data[p : p+rel]
		}
		if p+1 >= n {
			s.err = errMalformedXML
			s.pos = n
			return xmlEOF, nil, nil, nil
		}
		c := data[p+1]
		switch c {
		case '?':
			end := bytes.Index(data[p+2:], []byte("?>"))
			if end < 0 {
				s.err = errMalformedXML
				s.pos = n
				return xmlEOF, nil, nil, nil
			}
			s.pos = p + 2 + end + 2
			continue
		case '!':
			if p+3 < n && data[p+2] == '-' && data[p+3] == '-' {
				end := bytes.Index(data[p+4:], []byte("-->"))
				if end < 0 {
					s.err = errMalformedXML
					s.pos = n
					return xmlEOF, nil, nil, nil
				}
				s.pos = p + 4 + end + 3
				continue
			}
			if p+8 < n && bytes.Equal(data[p+2:p+9], []byte("[CDATA[")) {
				end := bytes.Index(data[p+9:], []byte("]]>"))
				if end < 0 {
					s.err = errMalformedXML
					s.pos = n
					return xmlEOF, nil, nil, nil
				}
				text = data[p+9 : p+9+end]
				s.pos = p + 9 + end + 3
				return xmlCData, nil, nil, text
			}
			// DOCTYPE or other declaration: skip balanced angle brackets / internal subset.
			i := p + 2
			depth := 1
			var quote byte
			for i < n && depth > 0 {
				ch := data[i]
				if quote != 0 {
					if ch == quote {
						quote = 0
					}
				} else {
					switch ch {
					case '"', '\'':
						quote = ch
					case '<':
						depth++
					case '>':
						depth--
					}
				}
				i++
			}
			if depth != 0 {
				s.err = errMalformedXML
				s.pos = n
				return xmlEOF, nil, nil, nil
			}
			s.pos = i
			continue
		case '/':
			// Closing tag </name>
			i := p + 2
			start := i
			for i < n && !isXMLSpace(data[i]) && data[i] != '>' {
				i++
			}
			rawName := data[start:i]
			for i < n && isXMLSpace(data[i]) {
				i++
			}
			if i >= n || data[i] != '>' || len(rawName) == 0 {
				s.err = errMalformedXML
				s.pos = n
				return xmlEOF, nil, nil, nil
			}
			s.pos = i + 1
			return xmlEnd, xmlLocalName(rawName), nil, nil
		default:
			// Start tag <name ...> or <name .../>
			i := p + 1
			start := i
			for i < n && !isXMLSpace(data[i]) && data[i] != '>' && data[i] != '/' {
				i++
			}
			rawName := data[start:i]
			if len(rawName) == 0 {
				s.err = errMalformedXML
				s.pos = n
				return xmlEOF, nil, nil, nil
			}
			// Fast paths for tags with no attributes: <tag> or <tag/>
			if i < n {
				ch := data[i]
				if ch == '>' {
					s.pos = i + 1
					return xmlStart, xmlLocalName(rawName), nil, nil
				}
				if ch == '/' && i+1 < n && data[i+1] == '>' {
					local := xmlLocalName(rawName)
					s.pos = i + 2
					s.pendingClose = local
					return xmlStart, local, nil, nil
				}
			}
			attrStart := i
			var quote byte
			for i < n {
				ch := data[i]
				if quote != 0 {
					if ch == quote {
						quote = 0
					}
				} else if ch == '"' || ch == '\'' {
					quote = ch
				} else if ch == '>' {
					break
				}
				i++
			}
			if i >= n || quote != 0 {
				s.err = errMalformedXML
				s.pos = n
				return xmlEOF, nil, nil, nil
			}
			attrEnd := i
			selfClosing := attrEnd > attrStart && data[attrEnd-1] == '/'
			if selfClosing {
				attrEnd--
			}
			local := xmlLocalName(rawName)
			s.pos = i + 1
			if selfClosing {
				s.pendingClose = local
			}
			return xmlStart, local, data[attrStart:attrEnd], nil
		}
	}
	return xmlEOF, nil, nil, nil
}

// skipElement advances past the matching closing tag of the start element just read.
func (s *xmlScanner) skipElement() bool {
	depth := 1
	for depth > 0 {
		kind, _, _, _ := s.next()
		switch kind {
		case xmlStart:
			depth++
		case xmlEnd:
			depth--
		case xmlEOF:
			s.err = errMalformedXML
			return false
		}
	}
	return s.err == nil
}

// xmlAttrRaw finds the attribute with local name target in attrs.
// If requirePrefix is true, only attributes with a namespace prefix (e.g. r:id) match.
func xmlAttrRaw(attrs []byte, target string, requirePrefix bool) ([]byte, bool) {
	i := 0
	n := len(attrs)
	for i < n {
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n {
			break
		}
		keyStart := i
		for i < n && attrs[i] != '=' && !isXMLSpace(attrs[i]) {
			i++
		}
		key := attrs[keyStart:i]
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n || attrs[i] != '=' {
			if i == keyStart {
				i++
			}
			continue
		}
		i++ // skip '='
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n {
			break
		}
		quote := attrs[i]
		if quote != '"' && quote != '\'' {
			break
		}
		i++
		valStart := i
		rel := bytes.IndexByte(attrs[i:], quote)
		if rel < 0 {
			break
		}
		val := attrs[valStart : valStart+rel]
		i = valStart + rel + 1

		colon := bytes.IndexByte(key, ':')
		if requirePrefix && colon < 0 {
			continue
		}
		local := key
		if colon >= 0 {
			local = key[colon+1:]
		}
		if len(local) == len(target) && string(local) == target {
			return val, true
		}
	}
	return nil, false
}

func xmlAttr(attrs []byte, name string) string {
	val, ok := xmlAttrRaw(attrs, name, false)
	if !ok {
		return ""
	}
	return xmlUnescapeString(val)
}

func xmlAttrPrefixed(attrs []byte, name string) string {
	val, ok := xmlAttrRaw(attrs, name, true)
	if !ok {
		return ""
	}
	return xmlUnescapeString(val)
}

func xmlAttrInt(attrs []byte, name string) (int, bool) {
	val, ok := xmlAttrRaw(attrs, name, false)
	if !ok || len(val) == 0 {
		return 0, false
	}
	return parseBytesInt(val)
}

func parseBytesInt(b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	i := 0
	if b[0] == '-' {
		neg = true
		i = 1
	} else if b[0] == '+' {
		i = 1
	}
	if i >= len(b) {
		return 0, false
	}
	v := 0
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	if neg {
		v = -v
	}
	return v, true
}

func xmlUnescapeString(b []byte) string {
	if bytes.IndexByte(b, '&') < 0 {
		return string(b)
	}
	if len(b) <= 256 {
		var buf [256]byte
		return string(xmlAppendUnescaped(buf[:0], b))
	}
	var sb strings.Builder
	sb.Grow(len(b))
	xmlWriteUnescaped(&sb, b)
	return sb.String()
}

// scanCellAttrs parses r, s, and t attributes of a worksheet <c> tag in a single pass.
func scanCellAttrs(attrs []byte) (refBytes, tBytes []byte, styleID int) {
	i := 0
	n := len(attrs)
	for i < n {
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n {
			break
		}
		keyStart := i
		for i < n && attrs[i] != '=' && !isXMLSpace(attrs[i]) {
			i++
		}
		key := attrs[keyStart:i]
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n || attrs[i] != '=' {
			if i == keyStart {
				i++
			}
			continue
		}
		i++
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n {
			break
		}
		quote := attrs[i]
		if quote != '"' && quote != '\'' {
			break
		}
		i++
		valStart := i
		rel := bytes.IndexByte(attrs[i:], quote)
		if rel < 0 {
			break
		}
		val := attrs[valStart : valStart+rel]
		i = valStart + rel + 1

		if colon := bytes.IndexByte(key, ':'); colon >= 0 {
			key = key[colon+1:]
		}
		if len(key) == 1 {
			switch key[0] {
			case 'r':
				refBytes = val
			case 's':
				styleID, _ = parseBytesInt(val)
			case 't':
				tBytes = val
			}
		}
	}
	return refBytes, tBytes, styleID
}

// scanRelAttrs parses Id, Type, Target, and TargetMode of a <Relationship> tag in a single pass.
func scanRelAttrs(attrs []byte) (idBytes, typeBytes, targetBytes, modeBytes []byte) {
	i := 0
	n := len(attrs)
	for i < n {
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n {
			break
		}
		keyStart := i
		for i < n && attrs[i] != '=' && !isXMLSpace(attrs[i]) {
			i++
		}
		key := attrs[keyStart:i]
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n || attrs[i] != '=' {
			if i == keyStart {
				i++
			}
			continue
		}
		i++
		for i < n && isXMLSpace(attrs[i]) {
			i++
		}
		if i >= n {
			break
		}
		quote := attrs[i]
		if quote != '"' && quote != '\'' {
			break
		}
		i++
		valStart := i
		rel := bytes.IndexByte(attrs[i:], quote)
		if rel < 0 {
			break
		}
		val := attrs[valStart : valStart+rel]
		i = valStart + rel + 1

		if colon := bytes.IndexByte(key, ':'); colon >= 0 {
			key = key[colon+1:]
		}
		switch string(key) {
		case "Id":
			idBytes = val
		case "Type":
			typeBytes = val
		case "Target":
			targetBytes = val
		case "TargetMode":
			modeBytes = val
		}
	}
	return idBytes, typeBytes, targetBytes, modeBytes
}

func xmlWriteUnescaped(sb *strings.Builder, b []byte) {
	for len(b) > 0 {
		amp := bytes.IndexByte(b, '&')
		if amp < 0 {
			sb.Write(b)
			return
		}
		if amp > 0 {
			sb.Write(b[:amp])
		}
		semi := bytes.IndexByte(b[amp+1:], ';')
		if semi < 0 {
			sb.Write(b[amp:])
			return
		}
		ent := b[amp+1 : amp+1+semi]
		switch string(ent) {
		case "amp":
			sb.WriteByte('&')
		case "lt":
			sb.WriteByte('<')
		case "gt":
			sb.WriteByte('>')
		case "quot":
			sb.WriteByte('"')
		case "apos":
			sb.WriteByte('\'')
		default:
			if len(ent) >= 2 && ent[0] == '#' {
				var r uint64
				var err error
				if ent[1] == 'x' || ent[1] == 'X' {
					r, err = strconv.ParseUint(string(ent[2:]), 16, 32)
				} else {
					r, err = strconv.ParseUint(string(ent[1:]), 10, 32)
				}
				if err == nil && utf8.ValidRune(rune(r)) {
					sb.WriteRune(rune(r))
				} else {
					sb.Write(b[amp : amp+1+semi+1])
				}
			} else {
				sb.Write(b[amp : amp+1+semi+1])
			}
		}
		b = b[amp+1+semi+1:]
	}
}

func xmlAppendUnescaped(dst, b []byte) []byte {
	for len(b) > 0 {
		amp := bytes.IndexByte(b, '&')
		if amp < 0 {
			return append(dst, b...)
		}
		if amp > 0 {
			dst = append(dst, b[:amp]...)
		}
		semi := bytes.IndexByte(b[amp+1:], ';')
		if semi < 0 {
			return append(dst, b[amp:]...)
		}
		ent := b[amp+1 : amp+1+semi]
		switch string(ent) {
		case "amp":
			dst = append(dst, '&')
		case "lt":
			dst = append(dst, '<')
		case "gt":
			dst = append(dst, '>')
		case "quot":
			dst = append(dst, '"')
		case "apos":
			dst = append(dst, '\'')
		default:
			if len(ent) >= 2 && ent[0] == '#' {
				var r uint64
				var err error
				if ent[1] == 'x' || ent[1] == 'X' {
					r, err = strconv.ParseUint(string(ent[2:]), 16, 32)
				} else {
					r, err = strconv.ParseUint(string(ent[1:]), 10, 32)
				}
				if err == nil && utf8.ValidRune(rune(r)) {
					dst = utf8.AppendRune(dst, rune(r))
				} else {
					dst = append(dst, b[amp:amp+1+semi+1]...)
				}
			} else {
				dst = append(dst, b[amp:amp+1+semi+1]...)
			}
		}
		b = b[amp+1+semi+1:]
	}
	return dst
}

func equalFoldASCII(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range len(s) {
		a, c := b[i], s[i]
		if a == c {
			continue
		}
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if a != c {
			return false
		}
	}
	return true
}

func hasEditsForPart(edits Edits, part string) bool {
	if len(edits) == 0 {
		return false
	}
	n := len(part)
	for k := range edits {
		if len(k) > n && k[n] == '#' && k[:n] == part {
			return true
		}
	}
	return false
}
