//go:build !js

package agent

import (
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AppendVisualTimeline appends a published visual's card to an agent's timeline, in its active turn, and streams it to clients. The page itself is already stored at protocol.VisualPath(visualID) in the agent's workspace.
func (m *Manager) AppendVisualTimeline(agentID, visualID, title string, height int) (protocol.TimelineRow, error) {
	if strings.TrimSpace(visualID) == "" {
		return protocol.TimelineRow{}, errors.New("visualId is required")
	}
	return m.appendLiveTimelineItem(agentID, protocol.TimelineItem{
		Type:         protocol.TimelineVisual,
		ID:           "visual-" + visualID,
		Title:        strings.TrimSpace(title),
		VisualID:     visualID,
		VisualHeight: protocol.ClampVisualHeight(height),
	})
}
