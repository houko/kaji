//go:build !js

package session

import (
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AppendVisualTimeline appends a published visual's card to a session's timeline, in its active turn, and streams it to clients. The page itself is already stored at protocol.VisualPath(visualID) in the session's workspace.
func (m *Manager) AppendVisualTimeline(sessionID, visualID, title string, height int) (protocol.TimelineRow, error) {
	if strings.TrimSpace(visualID) == "" {
		return protocol.TimelineRow{}, errors.New("visualId is required")
	}
	return m.appendLiveTimelineItem(sessionID, protocol.TimelineItem{
		Type:         protocol.TimelineVisual,
		ID:           "visual-" + visualID,
		Title:        strings.TrimSpace(title),
		VisualID:     visualID,
		VisualHeight: protocol.ClampVisualHeight(height),
	})
}
