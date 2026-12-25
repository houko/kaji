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

	mu     sync.Mutex
	values map[string]string // by the name shown in place of the value
	added  *secrets.Redactor // nil until the values are needed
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
	m.values[key], m.added = value, nil
}

// text hides the values and shows every character that would not appear as itself as an escape, except those in keep: a control or bidirectional character could reorder or hide a part of a plan that a person is about to confirm.
func (m *mask) text(s, keep string) string {
	m.mu.Lock()
	if m.added == nil {
		m.added = secrets.NewRedactor(m.values)
	}
	added := m.added
	m.mu.Unlock()
	return printable(added.Redact(m.workspace().Redact(s)), keep)
}

func (m *mask) line(s string) string { return m.text(s, "\t") }

func (m *mask) lines(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		out = append(out, m.line(s))
	}
	return out
}

// output is line for what an app printed, which often holds colors.
func (m *mask) output(s string) string {
	s = m.line(ansi.Strip(strings.TrimRight(s, "\r\n")))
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
	out, err := json.Marshal(m.value(v))
	if err != nil {
		return nil
	}
	return out
}

func (m *mask) value(v any) any {
	switch v := v.(type) {
	case string:
		return m.text(v, "\n\t")
	case []any:
		for i := range v {
			v[i] = m.value(v[i])
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, x := range v {
			out[m.line(key)] = m.value(x)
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
		{deployer.ErrNotOwned, protocol.DeployErrNotOwned},
		{deployer.ErrUnhealthy, protocol.DeployErrUnhealthy},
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

func printable(s, keep string) string {
	hidden := func(r rune) bool { return !unicode.IsGraphic(r) && !strings.ContainsRune(keep, r) }
	if !strings.ContainsFunc(s, hidden) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if hidden(r) {
			b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
