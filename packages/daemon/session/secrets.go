//go:build !js

package session

import (
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SecretSource supplies a workspace's secrets: the values a provider process gets in its environment and the redactor that masks them in everything the session's turn records (Amp's secret redaction).
type SecretSource interface {
	SecretEnv(workspaceID string) map[string]string
	SecretRedactor(workspaceID string) *secrets.Redactor
}

// SetSecretSource installs the secrets sessions get and have masked; without one sessions get none.
func (m *Manager) SetSecretSource(src SecretSource) { m.secrets.Store(&src) }

func (m *Manager) secretSource() SecretSource {
	if p := m.secrets.Load(); p != nil {
		return *p
	}
	return nil
}

// redactorFor is the redactor of a workspace's secrets, nil when there are none.
func (m *Manager) redactorFor(workspaceID string) *secrets.Redactor {
	if src := m.secretSource(); src != nil {
		return src.SecretRedactor(workspaceID)
	}
	return nil
}

// withSecretEnv layers the workspace's secrets over the session's configured environment: a configured variable cannot override a secret of the same name.
func (m *Manager) withSecretEnv(workspaceID string, configured map[string]string) map[string]string {
	src := m.secretSource()
	if src == nil {
		return configured
	}
	sec := src.SecretEnv(workspaceID)
	if len(sec) == 0 {
		return configured
	}
	out := make(map[string]string, len(configured)+len(sec))
	for k, v := range configured {
		out[k] = v
	}
	for k, v := range sec {
		out[k] = v
	}
	return out
}

// reasoning and assistant are the sink's streams over the turn's reasoning and reply text, created on first use.
func (s *managerSink) reasoning() *secrets.Stream {
	if s.reasoningStream == nil {
		s.reasoningStream = s.red.NewStream()
	}
	return s.reasoningStream
}

func (s *managerSink) assistant() *secrets.Stream {
	if s.assistantStream == nil {
		s.assistantStream = s.red.NewStream()
	}
	return s.assistantStream
}

// flushStreamsLocked writes the reasoning and reply text the streams held back, and passes everything on, at a tool call and when the turn ends.
func (s *managerSink) flushStreamsLocked() {
	s.flushSecretBuffersLocked()
	s.passOnTextLocked(true)
}

func (s *managerSink) flushSecretBuffersLocked() {
	if s.reasoningStream != nil {
		s.appendReasoningLocked(s.reasoningStream.Flush())
	}
	if s.assistantStream != nil {
		s.appendAssistantLocked(s.assistantStream.Flush())
	}
}

func (s *managerSink) redactTodos(todos []protocol.TodoItem) []protocol.TodoItem {
	if s.red == nil {
		return todos
	}
	out := make([]protocol.TodoItem, len(todos))
	for i, t := range todos {
		t.Content = s.red.Redact(t.Content)
		out[i] = t
	}
	return out
}

// redactPermission masks secrets in a permission request's texts and tool input.
func (s *managerSink) redactPermission(req protocol.SessionPermissionRequest) protocol.SessionPermissionRequest {
	if s == nil || s.red == nil {
		return req
	}
	req.Title = s.red.Redact(req.Title)
	req.Description = s.red.Redact(req.Description)
	req.Command = s.red.Redact(req.Command)
	req.FilePath = s.red.Redact(req.FilePath)
	req.Input = s.red.RedactMap(req.Input)
	return req
}
