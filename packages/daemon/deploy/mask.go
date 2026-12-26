//go:build !js

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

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

func needsANSIStrip(s string) bool {
	for i := 0; i < len(s); i++ {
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
	in := json.NewDecoder(bytes.NewReader(raw))
	in.UseNumber()
	var v any
	if in.Decode(&v) != nil {
		return nil
	}
	ws, added := m.workspace(), m.addedRedactor()
	out, err := json.Marshal(maskValue(ws, added, v))
	if err != nil {
		return nil
	}
	return out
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
	firstBad := -1
	for i := 0; i < len(s); {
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
