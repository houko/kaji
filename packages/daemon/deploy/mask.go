//go:build !js

package deploy

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/charmbracelet/x/ansi"
	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo-deployer/platform/dockerhost"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxLineBytes cuts a log line that would not be read by anyone.
const maxLineBytes = 64 << 10

// mask makes text from project files, platforms and apps fit to leave the daemon. The values it hides are the workspace's secrets and what was added, which can be credentials that Kaji does not store.
//
// The names of the app, its targets and its releases do not go through it, as a client sends them back, and neither does the destination: a person has to see which server a plan changes, and two of them must not look the same. None of these is a credential, although a secret such as a user's name can have the same value. They are only made printable.
type mask struct {
	// workspace is asked every time, as a secret can be added while an app's logs are followed.
	workspace func() *secrets.Redactor

	mu       sync.Mutex
	values   map[string]string // by the name shown in place of the value
	hasAdded atomic.Bool
	added    atomic.Pointer[secrets.Redactor] // nil until the values are needed
}

func (s *Service) newMask(workspaceID string) *mask {
	return &mask{workspace: func() *secrets.Redactor { return s.Redactor(workspaceID) }, values: map[string]string{}}
}

// add hides value, also after another one of the same name was added, such as a login's next token. Logs are read line by line, so the lines of a key are hidden one by one too.
func (m *mask) add(name, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addValue(name, value)
	if strings.Contains(value, "\n") {
		for line := range strings.Lines(value) {
			if line = strings.TrimSpace(line); len(line) >= 8 && !strings.HasPrefix(line, "-----") {
				m.addValue(name, line)
			}
		}
	}
}

func (m *mask) addValue(name, value string) {
	name = strings.ToUpper(name)
	key := name
	for i := 2; ; i++ {
		known, taken := m.values[key]
		if known == value {
			return
		}
		if !taken {
			break
		}
		key = name + "_" + strconv.Itoa(i)
	}
	m.values[key] = value
	m.added.Store(nil)
	m.hasAdded.Store(true)
}

func (m *mask) addedRedactor() *secrets.Redactor {
	if !m.hasAdded.Load() {
		return nil
	}
	added := m.added.Load()
	if added != nil {
		return added
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	added = m.added.Load()
	if added == nil {
		added = secrets.NewRedactor(m.values)
		m.added.Store(added)
	}
	return added
}

func redactAndPrint(ws, added *secrets.Redactor, s, keep string) string {
	s = ws.Redact(s)
	if added != nil {
		s = added.Redact(s)
	}
	return printable(s, keep)
}

// text hides the values and shows every character that would not appear as itself as an escape, except those in keep: a control or bidirectional character could reorder or hide a part of a plan that a person is about to confirm.
func (m *mask) text(s, keep string) string {
	return redactAndPrint(m.workspace(), m.addedRedactor(), s, keep)
}

func (m *mask) line(s string) string { return m.text(s, "\t") }

func (m *mask) lines(in []string) []string {
	if len(in) == 0 {
		return make([]string, 0)
	}
	ws, added := m.workspace(), m.addedRedactor()
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = redactAndPrint(ws, added, s, "\t")
	}
	return out
}

const (
	swarOnes  = 0x0101010101010101
	swarHigh  = 0x8080808080808080
	swarSpace = 0x2020202020202020
	swarESC   = 0x1b1b1b1b1b1b1b1b
	swarDEL   = 0x7f7f7f7f7f7f7f7f
)

func needsANSIStrip(s string) bool {
	n := len(s)
	i := 0
	if n >= 8 {
		b := unsafe.Slice(unsafe.StringData(s), n)
		for ; i+8 <= n; i += 8 {
			w := binary.LittleEndian.Uint64(b[i : i+8])
			if w&swarHigh != 0 {
				return true
			}
			x := w ^ swarESC
			if (x-swarOnes)&^x&swarHigh != 0 {
				return true
			}
		}
	}
	for ; i < n; i++ {
		if c := s[i]; c == 0x1b || c >= 0x80 {
			return true
		}
	}
	return false
}

// output is line for what an app printed, which often holds colors.
func (m *mask) output(s string) string {
	end := len(s)
	for end > 0 && (s[end-1] == '\r' || s[end-1] == '\n') {
		end--
	}
	s = s[:end]
	if needsANSIStrip(s) {
		s = ansi.Strip(s)
	}
	s = m.line(s)
	if len(s) <= maxLineBytes {
		return s
	}
	cut := maxLineBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// json is text for every key and value of a JSON document. One that is none has no answer.
func (m *mask) json(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	ws, added := m.workspace(), m.addedRedactor()
	if out, ok := maskJSONFast(ws, added, raw); ok {
		return out
	}
	return maskJSONFallback(ws, added, raw)
}

func maskJSONFallback(ws, added *secrets.Redactor, raw json.RawMessage) json.RawMessage {
	in := json.NewDecoder(bytes.NewReader(raw))
	in.UseNumber()
	var v any
	if in.Decode(&v) != nil {
		return nil
	}
	out, err := json.Marshal(maskValue(ws, added, v))
	if err != nil {
		return nil
	}
	return out
}

type maskJSONKV struct {
	key   string
	start int
	end   int
}

type maskJSONState struct {
	out     []byte
	valBuf  []byte
	kvPool  []maskJSONKV
	strPool []byte
}

var maskJSONPool = sync.Pool{
	New: func() any {
		return &maskJSONState{
			out:     make([]byte, 0, 1024),
			valBuf:  make([]byte, 0, 1024),
			kvPool:  make([]maskJSONKV, 0, 32),
			strPool: make([]byte, 0, 256),
		}
	},
}

const jsonHexDigits = "0123456789abcdef"

var jsonSafeASCII = func() [256]bool {
	var t [256]bool
	for c := 0x20; c < 0x80; c++ {
		t[c] = true
	}
	t['"'] = false
	t['\\'] = false
	t['<'] = false
	t['>'] = false
	t['&'] = false
	return t
}()

func appendMaskedJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if jsonSafeASCII[c] {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch c {
			case '"', '\\':
				dst = append(dst, '\\', c)
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', jsonHexDigits[c>>4], jsonHexDigits[c&0x0f])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, '\\', 'u', '2', '0', '2', jsonHexDigits[r&0x0f])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return append(dst, '"')
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	return i
}

// scanFastMaskString scans an ASCII JSON string (plain or basic single-char escapes); falls back on \u or non-ASCII.
func (st *maskJSONState) scanString(b []byte, i int) (s string, next int, ok bool) {
	if i >= len(b) || b[i] != '"' {
		return "", i, false
	}
	i++
	start := i
	escaped := false
	for i < len(b) {
		c := b[i]
		if c == '"' {
			if !escaped {
				return unsafe.String(unsafe.SliceData(b[start:i]), i-start), i + 1, true
			}
			// Unescape into st.strPool.
			base := len(st.strPool)
			for j := start; j < i; j++ {
				ch := b[j]
				if ch != '\\' {
					st.strPool = append(st.strPool, ch)
					continue
				}
				j++
				switch b[j] {
				case '"', '\\', '/':
					st.strPool = append(st.strPool, b[j])
				case 'b':
					st.strPool = append(st.strPool, '\b')
				case 'f':
					st.strPool = append(st.strPool, '\f')
				case 'n':
					st.strPool = append(st.strPool, '\n')
				case 'r':
					st.strPool = append(st.strPool, '\r')
				case 't':
					st.strPool = append(st.strPool, '\t')
				default:
					return "", i, false
				}
			}
			sub := st.strPool[base:]
			if len(sub) == 0 {
				return "", i + 1, true
			}
			return unsafe.String(unsafe.SliceData(sub), len(sub)), i + 1, true
		}
		if c == '\\' {
			if i+1 >= len(b) {
				return "", i, false
			}
			switch b[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				escaped = true
				i += 2
				continue
			default:
				return "", i, false
			}
		}
		if c < 0x20 || c >= 0x80 {
			return "", i, false
		}
		i++
	}
	return "", i, false
}

func scanJSONNumber(b []byte, i int) (int, bool) {
	n := len(b)
	if i < n && b[i] == '-' {
		i++
	}
	if i >= n {
		return i, false
	}
	if b[i] == '0' {
		i++
	} else if b[i] >= '1' && b[i] <= '9' {
		i++
		for i < n && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	} else {
		return i, false
	}
	if i < n && b[i] == '.' {
		i++
		dStart := i
		for i < n && b[i] >= '0' && b[i] <= '9' {
			i++
		}
		if i == dStart {
			return i, false
		}
	}
	if i < n && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < n && (b[i] == '+' || b[i] == '-') {
			i++
		}
		dStart := i
		for i < n && b[i] >= '0' && b[i] <= '9' {
			i++
		}
		if i == dStart {
			return i, false
		}
	}
	return i, true
}

func (st *maskJSONState) maskValueInto(dst []byte, ws, added *secrets.Redactor, raw []byte, i int, inValBuf bool) ([]byte, int, bool) {
	i = skipJSONWS(raw, i)
	if i >= len(raw) {
		return dst, i, false
	}
	switch raw[i] {
	case '"':
		s, next, ok := st.scanString(raw, i)
		if !ok {
			return dst, i, false
		}
		masked := redactAndPrint(ws, added, s, "\n\t")
		return appendMaskedJSONString(dst, masked), next, true
	case '{':
		i = skipJSONWS(raw, i+1)
		if i < len(raw) && raw[i] == '}' {
			return append(dst, '{', '}'), i + 1, true
		}
		kvBase := len(st.kvPool)
		if inValBuf {
			st.valBuf = dst
		}
		valBase := len(st.valBuf)
		for {
			kRaw, next, ok := st.scanString(raw, i)
			if !ok {
				st.kvPool = st.kvPool[:kvBase]
				st.valBuf = st.valBuf[:valBase]
				return dst, i, false
			}
			kMasked := redactAndPrint(ws, added, kRaw, "\t")
			i = skipJSONWS(raw, next)
			if i >= len(raw) || raw[i] != ':' {
				st.kvPool = st.kvPool[:kvBase]
				st.valBuf = st.valBuf[:valBase]
				return dst, i, false
			}
			vStart := len(st.valBuf)
			var vok bool
			st.valBuf, i, vok = st.maskValueInto(st.valBuf, ws, added, raw, i+1, true)
			if !vok {
				st.kvPool = st.kvPool[:kvBase]
				st.valBuf = st.valBuf[:valBase]
				return dst, i, false
			}
			vEnd := len(st.valBuf)
			st.kvPool = append(st.kvPool, maskJSONKV{key: kMasked, start: vStart, end: vEnd})
			i = skipJSONWS(raw, i)
			if i >= len(raw) {
				st.kvPool = st.kvPool[:kvBase]
				st.valBuf = st.valBuf[:valBase]
				return dst, i, false
			}
			if raw[i] == ',' {
				i = skipJSONWS(raw, i+1)
				continue
			}
			if raw[i] == '}' {
				i++
				break
			}
			st.kvPool = st.kvPool[:kvBase]
			st.valBuf = st.valBuf[:valBase]
			return dst, i, false
		}
		entries := st.kvPool[kvBase:]
		if len(entries) > 1 {
			// Check if already strictly sorted (common case); otherwise stable-sort and keep last on duplicate keys.
			sorted := true
			for j := 1; j < len(entries); j++ {
				if entries[j-1].key >= entries[j].key {
					sorted = false
					break
				}
			}
			if !sorted {
				slices.SortStableFunc(entries, func(a, b maskJSONKV) int {
					return strings.Compare(a.key, b.key)
				})
				w := 0
				for j := 0; j < len(entries); j++ {
					if j+1 < len(entries) && entries[j].key == entries[j+1].key {
						continue
					}
					entries[w] = entries[j]
					w++
				}
				entries = entries[:w]
			}
		}
		if !inValBuf {
			dst = append(dst, '{')
			for j, kv := range entries {
				if j > 0 {
					dst = append(dst, ',')
				}
				dst = appendMaskedJSONString(dst, kv.key)
				dst = append(dst, ':')
				dst = append(dst, st.valBuf[kv.start:kv.end]...)
			}
			dst = append(dst, '}')
			st.kvPool = st.kvPool[:kvBase]
			st.valBuf = st.valBuf[:valBase]
			return dst, i, true
		}
		emitStart := len(st.valBuf)
		st.valBuf = append(st.valBuf, '{')
		for j, kv := range entries {
			if j > 0 {
				st.valBuf = append(st.valBuf, ',')
			}
			st.valBuf = appendMaskedJSONString(st.valBuf, kv.key)
			st.valBuf = append(st.valBuf, ':')
			st.valBuf = append(st.valBuf, st.valBuf[kv.start:kv.end]...)
		}
		st.valBuf = append(st.valBuf, '}')
		emitLen := len(st.valBuf) - emitStart
		copy(st.valBuf[valBase:valBase+emitLen], st.valBuf[emitStart:])
		st.valBuf = st.valBuf[:valBase+emitLen]
		st.kvPool = st.kvPool[:kvBase]
		return st.valBuf, i, true
	case '[':
		i = skipJSONWS(raw, i+1)
		if i < len(raw) && raw[i] == ']' {
			return append(dst, '[', ']'), i + 1, true
		}
		dst = append(dst, '[')
		first := true
		for {
			if !first {
				dst = append(dst, ',')
			}
			first = false
			var vok bool
			dst, i, vok = st.maskValueInto(dst, ws, added, raw, i, inValBuf)
			if !vok {
				return dst, i, false
			}
			i = skipJSONWS(raw, i)
			if i >= len(raw) {
				return dst, i, false
			}
			if raw[i] == ',' {
				i = skipJSONWS(raw, i+1)
				continue
			}
			if raw[i] == ']' {
				return append(dst, ']'), i + 1, true
			}
			return dst, i, false
		}
	case 't':
		if i+4 <= len(raw) && string(raw[i:i+4]) == "true" {
			return append(dst, "true"...), i + 4, true
		}
		return dst, i, false
	case 'f':
		if i+5 <= len(raw) && string(raw[i:i+5]) == "false" {
			return append(dst, "false"...), i + 5, true
		}
		return dst, i, false
	case 'n':
		if i+4 <= len(raw) && string(raw[i:i+4]) == "null" {
			return append(dst, "null"...), i + 4, true
		}
		return dst, i, false
	default:
		end, ok := scanJSONNumber(raw, i)
		if !ok {
			return dst, i, false
		}
		return append(dst, raw[i:end]...), end, true
	}
}

func maskJSONFast(ws, added *secrets.Redactor, raw json.RawMessage) (json.RawMessage, bool) {
	st := maskJSONPool.Get().(*maskJSONState)
	st.out = st.out[:0]
	st.valBuf = st.valBuf[:0]
	st.kvPool = st.kvPool[:0]
	st.strPool = st.strPool[:0]
	defer func() {
		clear(st.kvPool[:cap(st.kvPool)])
		if cap(st.out) <= 256<<10 && cap(st.valBuf) <= 256<<10 && cap(st.strPool) <= 64<<10 {
			maskJSONPool.Put(st)
		}
	}()
	out, next, ok := st.maskValueInto(st.out, ws, added, raw, 0, false)
	st.out = out
	if !ok {
		return nil, false
	}
	if skipJSONWS(raw, next) != len(raw) {
		return nil, false
	}
	return bytes.Clone(out), true
}

func maskValue(ws, added *secrets.Redactor, v any) any {
	switch v := v.(type) {
	case string:
		return redactAndPrint(ws, added, v, "\n\t")
	case []any:
		for i := range v {
			v[i] = maskValue(ws, added, v[i])
		}
	case map[string]any:
		needsRename := false
		for key := range v {
			if redactAndPrint(ws, added, key, "\t") != key {
				needsRename = true
				break
			}
		}
		if !needsRename {
			for key, x := range v {
				v[key] = maskValue(ws, added, x)
			}
			return v
		}
		out := make(map[string]any, len(v))
		for key, x := range v {
			out[redactAndPrint(ws, added, key, "\t")] = maskValue(ws, added, x)
		}
		return out
	}
	return v
}

// error turns err into what a client gets, a *protocol.DeployError.
func (m *mask) error(err error) error {
	if err == nil {
		return nil
	}
	return m.wire(err)
}

func (m *mask) wire(err error) *protocol.DeployError {
	if known, ok := errors.AsType[*protocol.DeployError](err); ok {
		return known
	}
	code := protocol.DeployErrFailed
	for _, sentinel := range []struct {
		err  error
		code string
	}{
		{deployer.ErrStale, protocol.DeployErrStale},
		{deployer.ErrAdoptable, protocol.DeployErrAdoptable}, // is an ErrNotOwned as well
		{deployer.ErrNotOwned, protocol.DeployErrNotOwned},
		{deployer.ErrUnhealthy, protocol.DeployErrUnhealthy},
		{deployer.ErrReleaseCommand, protocol.DeployErrCommand},
		{deployer.ErrPending, protocol.DeployErrPending},
		{deployer.ErrPlanUsed, protocol.DeployErrPlanUsed},
		{deployer.ErrNoRelease, protocol.DeployErrNoRelease},
		{context.Canceled, protocol.DeployErrCanceled},
	} {
		if errors.Is(err, sentinel.err) {
			code = sentinel.code
			break
		}
	}
	text := err.Error()
	if key, ok := errors.AsType[*dockerhost.HostKeyError](err); ok && !key.Known {
		text += fmt.Sprintf("\nIf that is the fingerprint of your server, add this to the dockerhost settings of the target:\n  hostKey: %q", key.Key)
	}
	return &protocol.DeployError{Code: code, Message: m.text(text, "\n\t")}
}

func keepByte(c byte, keep string) bool {
	for i := 0; i < len(keep); i++ {
		if keep[i] == c {
			return true
		}
	}
	return false
}

func printable(s, keep string) string {
	// Fast scan: check if s is already completely printable without allocating.
	// 8-byte SWAR scan skips contiguous printable ASCII [0x20..0x7e] runs.
	n := len(s)
	firstBad := -1
	i := 0
	if n >= 8 {
		b := unsafe.Slice(unsafe.StringData(s), n)
		for i < n {
			for i+8 <= n {
				w := binary.LittleEndian.Uint64(b[i : i+8])
				// Reject any byte < 0x20, >= 0x80, or == 0x7f.
				if (w|(w-swarSpace))&swarHigh != 0 {
					break
				}
				xd := w ^ swarDEL
				if (xd-swarOnes)&^xd&swarHigh != 0 {
					break
				}
				i += 8
			}
			// Inspect the triggering 8-byte chunk (or tail) without re-running SWAR on every byte.
			limit := min(i+8, n)
			for i < limit {
				c := s[i]
				if c < utf8.RuneSelf {
					if (c >= 0x20 && c <= 0x7e) || keepByte(c, keep) {
						i++
						continue
					}
					firstBad = i
					goto foundBad
				}
				r, size := utf8.DecodeRuneInString(s[i:])
				if !unicode.IsGraphic(r) && !strings.ContainsRune(keep, r) {
					firstBad = i
					goto foundBad
				}
				i += size
			}
		}
	} else {
		for i < n {
			c := s[i]
			if c < utf8.RuneSelf {
				if (c >= 0x20 && c <= 0x7e) || keepByte(c, keep) {
					i++
					continue
				}
				firstBad = i
				break
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsGraphic(r) && !strings.ContainsRune(keep, r) {
				firstBad = i
				break
			}
			i += size
		}
	}
foundBad:
	if firstBad < 0 {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 16)
	b.WriteString(s[:firstBad])
	var qbuf [16]byte
	cleanStart := firstBad
	for i := firstBad; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if (c >= 0x20 && c <= 0x7e) || keepByte(c, keep) {
				i++
				continue
			}
			if i > cleanStart {
				b.WriteString(s[cleanStart:i])
			}
			q := strconv.AppendQuoteRune(qbuf[:0], rune(c))
			b.Write(q[1 : len(q)-1])
			i++
			cleanStart = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsGraphic(r) && !strings.ContainsRune(keep, r) {
			if i > cleanStart {
				b.WriteString(s[cleanStart:i])
			}
			q := strconv.AppendQuoteRune(qbuf[:0], r)
			b.Write(q[1 : len(q)-1])
			i += size
			cleanStart = i
			continue
		}
		i += size
	}
	if cleanStart < len(s) {
		b.WriteString(s[cleanStart:])
	}
	return b.String()
}
