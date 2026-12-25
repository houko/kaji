//go:build !js

package terminal

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrActivityForbidden rejects an activity report whose terminal or token does not match.
var ErrActivityForbidden = errors.New("terminal activity report rejected")

func (m *Manager) lookup(id string) (*session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	return s, ok
}

// Get returns a terminal's info.
func (m *Manager) Get(id string) (protocol.TerminalInfo, bool) {
	s, ok := m.lookup(id)
	if !ok {
		return protocol.TerminalInfo{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info, true
}

// Rename sets a terminal's title, which then no longer follows the titles its shell sets (Paseo terminal.rename.request).
func (m *Manager) Rename(id, title string) (protocol.TerminalInfo, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return protocol.TerminalInfo{}, errors.New("terminal title is required")
	}
	s, ok := m.lookup(id)
	if !ok {
		return protocol.TerminalInfo{}, fmt.Errorf("terminal %q not found", id)
	}
	s.mu.Lock()
	s.pendingTitle = ""
	if s.titleTimer != nil {
		s.titleTimer.Stop()
	}
	s.info.Title, s.info.Named = title, true
	info := s.info
	metaPath := ""
	if s.proc != nil {
		metaPath = s.proc.MetaPath
	}
	s.mu.Unlock()
	if metaPath != "" {
		updateWorkerMeta(metaPath, func(meta *workerMeta) {
			meta.Info.Title = title
			meta.ManualTitle = true
		})
	}
	if m.onUpdate != nil {
		m.onUpdate(info)
	}
	return info, nil
}

// ReportActivity applies a hook state (running, idle or needs-input) reported with the terminal's activity token.
func (m *Manager) ReportActivity(id, token, hookState string) error {
	state, ok := hookStateToActivity(hookState)
	if !ok {
		return fmt.Errorf("unknown terminal activity state %q", hookState)
	}
	s, found := m.lookup(id)
	if !found {
		return ErrActivityForbidden
	}
	s.mu.Lock()
	valid := s.token != "" && subtle.ConstantTimeCompare([]byte(s.token), []byte(token)) == 1 && !s.closed
	s.mu.Unlock()
	if !valid {
		return ErrActivityForbidden
	}
	m.updateActivity(s, func(a *activityTracker) bool { return a.set(state) })
	return nil
}

// ClearAttention drops a terminal's finished or needs-input attention, as when a client focuses it; it reports whether there was any.
func (m *Manager) ClearAttention(id string) (bool, error) {
	s, ok := m.lookup(id)
	if !ok {
		return false, fmt.Errorf("terminal %q not found", id)
	}
	return m.updateActivity(s, func(a *activityTracker) bool { return a.clearAttention() }), nil
}

// updateActivity applies fn to the session's tracker and, when the snapshot changed, publishes the terminal and the transition.
func (m *Manager) updateActivity(s *session, fn func(a *activityTracker) bool) bool {
	s.mu.Lock()
	previous := s.info.Activity
	if !fn(&s.activity) {
		s.mu.Unlock()
		return false
	}
	s.info.Activity = s.activity.snapshot()
	s.info.Busy = s.info.Activity != nil && s.info.Activity.State == protocol.TerminalActivityWorking
	info := s.info
	s.mu.Unlock()

	m.mu.RLock()
	listener := m.onActivity
	m.mu.RUnlock()
	if m.onUpdate != nil {
		m.onUpdate(info)
	}
	if listener != nil {
		listener(info, previous)
	}
	return true
}

// CaptureLines returns a terminal's scrollback and screen as lines, from the emulator's screen where it runs and the raw output otherwise, selected as Paseo's terminal capture.
func (m *Manager) CaptureLines(req protocol.TerminalCaptureRequest) (protocol.TerminalCaptureResult, error) {
	s, ok := m.lookup(req.TerminalID)
	if !ok {
		return protocol.TerminalCaptureResult{}, fmt.Errorf("terminal %q not found", req.TerminalID)
	}
	s.mu.Lock()
	if s.emu != nil {
		lines := s.emu.Lines(req.Ansi)
		s.mu.Unlock()
		selected := selectCaptureLines(lines, req.Start, req.End)
		return protocol.TerminalCaptureResult{
			Output:     strings.Join(selected, "\n"),
			Lines:      selected,
			TotalLines: len(lines),
		}, nil
	}
	n := s.scrollback.Len()
	if n == 0 {
		s.mu.Unlock()
		return protocol.TerminalCaptureResult{
			Output:     "",
			Lines:      []string{},
			TotalLines: 0,
		}, nil
	}
	rawBP, rawBuf := getCaptureScratch(n)
	s.scrollback.copyTo(rawBuf)
	s.mu.Unlock()
	defer putCaptureScratch(rawBP, rawBuf)

	output, selected, totalLines := captureRawLines(rawBuf, req.Ansi, req.Start, req.End)
	return protocol.TerminalCaptureResult{
		Output:     output,
		Lines:      selected,
		TotalLines: totalLines,
	}, nil
}
