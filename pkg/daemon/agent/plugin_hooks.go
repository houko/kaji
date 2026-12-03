//go:build !js

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm/kaji/pkg/daemon/providers"
	"github.com/yldm/kaji/pkg/protocol"
)

// OpenLaunch is the launch-only contribution plugins make when an agent's harness starts.
type OpenLaunch struct {
	Env                map[string]string
	Wrap               []string
	AppendSystemPrompt []string
	McpServers         map[string]protocol.McpServerConfig
}

// LifecycleHooks connects agent lifecycle positions to plugin hooks. The daemon implements it over the plugin manager.
type LifecycleHooks interface {
	// BeforeCreate may rewrite the create request (config except cwd/workspace) and returns env for the initial launch only.
	BeforeCreate(ctx context.Context, req *protocol.CreateAgentRequest) (map[string]string, error)
	AfterCreate(snap protocol.AgentSnapshot)
	// BeforeOpen runs each time the harness starts; reason is "create" for the first launch and "resume" after.
	BeforeOpen(ctx context.Context, snap protocol.AgentSnapshot, reason string, env map[string]string) (OpenLaunch, error)
	TurnStarted(snap protocol.AgentSnapshot, turnID string)
	TurnFinished(snap protocol.AgentSnapshot, turnID string, outcome map[string]any)
	Archived(snap protocol.AgentSnapshot)
}

// SetLifecycleHooks installs plugin lifecycle hooks; nil removes them.
func (m *Manager) SetLifecycleHooks(h LifecycleHooks) {
	m.mu.Lock()
	m.lifecycle = h
	m.mu.Unlock()
}

func (m *Manager) lifecycleHooks() LifecycleHooks {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lifecycle
}

// openLaunch runs agent.open.before for one harness start and fails closed when the provider cannot honor the result.
func (m *Manager) openLaunch(ctx context.Context, la *liveAgent, snap protocol.AgentSnapshot, prov providers.Provider) (OpenLaunch, error) {
	h := m.lifecycleHooks()
	la.mu.Lock()
	createEnv := la.createEnv
	la.createEnv = nil
	reason := "resume"
	if !la.opened && snap.Persistence == nil {
		reason = "create"
	}
	la.opened = true
	la.mu.Unlock()
	if h == nil {
		return OpenLaunch{Env: createEnv}, nil
	}
	launch, err := h.BeforeOpen(ctx, snap, reason, createEnv)
	if err != nil {
		return OpenLaunch{}, err
	}
	if len(launch.Wrap) > 0 && !providers.SupportsLaunchWrap(prov) {
		return OpenLaunch{}, fmt.Errorf("launch_wrap_unsupported: provider %q cannot run behind a plugin launch wrap", snap.Provider)
	}
	if len(launch.McpServers) > 0 && !prov.Capabilities().SupportsMcpServers {
		return OpenLaunch{}, fmt.Errorf("provider %q does not support MCP servers", snap.Provider)
	}
	return launch, nil
}

// applyOpenLaunch merges a launch contribution into the turn request.
func applyOpenLaunch(req *providers.TurnRequest, launch OpenLaunch) {
	req.LaunchEnv = launch.Env
	req.Wrap = launch.Wrap
	if len(launch.AppendSystemPrompt) > 0 {
		parts := []string{}
		if strings.TrimSpace(req.SystemPrompt) != "" {
			parts = append(parts, req.SystemPrompt)
		}
		parts = append(parts, launch.AppendSystemPrompt...)
		req.SystemPrompt = strings.Join(parts, "\n\n")
	}
	if len(launch.McpServers) > 0 {
		merged := make(map[string]protocol.McpServerConfig, len(req.McpServers)+len(launch.McpServers))
		for k, v := range req.McpServers {
			merged[k] = v
		}
		for k, v := range launch.McpServers {
			merged[k] = v
		}
		req.McpServers = merged
	}
}

// turnOutcome describes how a turn ended for agent.turn.after.
func turnOutcome(err error) map[string]any {
	switch {
	case err == nil:
		return map[string]any{"kind": "completed"}
	case errors.Is(err, context.Canceled):
		return map[string]any{"kind": "canceled", "reason": "interrupted"}
	default:
		return map[string]any{"kind": "failed", "error": map[string]any{"message": err.Error()}}
	}
}

// AppendPluginTimeline appends a plugin card to an agent's timeline and streams it to clients.
func (m *Manager) AppendPluginTimeline(req protocol.AgentTimelineAppendRequest) (protocol.TimelineRow, error) {
	if strings.TrimSpace(req.PluginID) == "" {
		return protocol.TimelineRow{}, errors.New("pluginId is required")
	}
	if strings.TrimSpace(req.Title) == "" && strings.TrimSpace(req.Text) == "" {
		return protocol.TimelineRow{}, errors.New("a plugin timeline item needs a title or text")
	}
	return m.appendLiveTimelineItem(req.AgentID, protocol.TimelineItem{
		Type:       protocol.TimelinePlugin,
		ID:         "plugin-" + uuid.NewString()[:8],
		PluginID:   req.PluginID,
		Title:      req.Title,
		Text:       req.Text,
		PluginData: req.Data,
	})
}

// appendLiveTimelineItem appends an item outside the provider's own stream to an agent's timeline, in its active turn, and streams it to clients.
func (m *Manager) appendLiveTimelineItem(agentID string, item protocol.TimelineItem) (protocol.TimelineRow, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.TimelineRow{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	item.TurnID = snap.ActiveTurnID
	row, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, item)
	if err != nil {
		return protocol.TimelineRow{}, err
	}
	la.mu.Lock()
	if row.Sequence > la.snap.LastSequence {
		la.snap.LastSequence = row.Sequence
	}
	saved, serr := m.store.SaveAgent(la.snap)
	if serr == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if serr == nil {
		m.broadcastUpdate(saved)
	}
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   snap.ID,
		TurnID:    snap.ActiveTurnID,
		Row:       &row,
		Timestamp: time.Now().UTC(),
	})
	return row, nil
}
