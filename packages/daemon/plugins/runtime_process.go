//go:build !js

package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Host receives plugin runtime output the daemon owns: client broadcasts, timeline writes, and registry re-syncs.
type Host interface {
	PluginNotification(n protocol.PluginNotification)
	PluginRPCEvent(owner string, ev protocol.PluginRPCEventPayload)
	PluginRPCClosed(owner string, ev protocol.PluginRPCClosedPayload)
	PluginTimelineAppend(req protocol.SessionTimelineAppendRequest) error
	// PluginSetWorkspaceLabels adds and removes a workspace's labels by name for a plugin, as the set_workspace_labels MCP tool does for a session.
	PluginSetWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error)
	// PluginContributionsChanged fires after a plugin starts, stops, reloads, or re-sends ready, so providers, usage sources and tunnel providers re-sync.
	PluginContributionsChanged()
}

type subscription struct {
	pluginID string
	owner    string
}

type tunnelExposure struct {
	pluginID   string
	providerID string
}

func (m *Manager) pluginsRoot() string {
	m.mu.Lock()
	home := m.homeDir
	m.mu.Unlock()
	if home == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			home = filepath.Join(dir, "kaji")
		} else {
			home = filepath.Join(os.TempDir(), "kaji")
		}
	}
	return filepath.Join(home, "plugins")
}

func (m *Manager) pluginDataDir(id string) string {
	dir := filepath.Join(filepath.Dir(m.pluginsRoot()), "plugin-data", id)
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// ownsPath reports whether path is a managed checkout below $KAJI_HOME/plugins.
func (m *Manager) ownsPath(path string) bool {
	root := m.pluginsRoot()
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func (m *Manager) logRing(id string) *logRing {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.logs[id]
	if r == nil {
		r = &logRing{}
		m.logs[id] = r
	}
	return r
}

// Logs returns a plugin's recent output tail. Reload, disable and process failure keep it; removal clears it.
func (m *Manager) Logs(id string, limit int) ([]protocol.PluginLogEntry, error) {
	if _, ok := m.get(id); !ok {
		return nil, fmt.Errorf("plugin %q not found", id)
	}
	return m.logRing(id).tail(limit), nil
}

func (m *Manager) process(id string) *pluginProcess {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.procs[id]; p != nil && p.alive() {
		return p
	}
	return nil
}

// running returns live plugin processes in plugin-ID order, the order hooks run in.
func (m *Manager) running() []*pluginProcess {
	m.mu.Lock()
	out := make([]*pluginProcess, 0, len(m.procs))
	for _, p := range m.procs {
		if p.alive() {
			out = append(out, p)
		}
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].pluginID < out[j].pluginID })
	return out
}

// StartAll starts the server process of every active plugin that declares one.
func (m *Manager) StartAll() {
	list, err := m.listPlugins()
	if err != nil {
		return
	}
	global := m.GlobalEnabled()
	for _, p := range list {
		if activeWithGlobal(p, global) {
			_ = m.startPlugin(p)
		}
	}
}

func (m *Manager) startPlugin(p protocol.PluginManifest) error {
	if p.Server == nil || len(p.Server.Command) == 0 || strings.TrimSpace(p.Path) == "" {
		return nil
	}
	m.mu.Lock()
	if cur := m.procs[p.ID]; (cur != nil && cur.alive()) || m.starting[p.ID] {
		m.mu.Unlock()
		return nil
	}
	m.starting[p.ID] = true
	gen := m.stopGen[p.ID]
	m.mu.Unlock()
	logs := m.logRing(p.ID)
	proc, err := startPluginProcess(m, p, logs)
	m.mu.Lock()
	delete(m.starting, p.ID)
	if m.stopGen[p.ID] != gen {
		// The plugin was stopped, disabled or removed while starting: discard this process.
		m.mu.Unlock()
		if proc != nil {
			proc.stop()
		}
		return nil
	}
	if err != nil {
		m.procs[p.ID] = failedProcess(p.ID, err)
		m.mu.Unlock()
		logs.add("stderr", err.Error())
		return err
	}
	m.procs[p.ID] = proc
	m.mu.Unlock()
	m.contributionsChanged()
	return nil
}

// failedProcess records a start failure so status reports it until the next start.
func failedProcess(id string, err error) *pluginProcess {
	p := &pluginProcess{pluginID: id, status: protocol.PluginStatusFailed, lastErr: err.Error(), done: make(chan struct{}), ready: make(chan struct{})}
	p.dead.Store(true)
	close(p.done)
	return p
}

func (m *Manager) stopPlugin(id string) {
	m.mu.Lock()
	proc := m.procs[id]
	delete(m.procs, id)
	m.stopGen[id]++
	m.mu.Unlock()
	if proc != nil && proc.cmd != nil {
		proc.stop()
	}
	m.releasePlugin(id)
}

// releasePlugin drops everything a stopped plugin owned: subscriptions, tool attachments, tunnels, and notification limits.
func (m *Manager) releasePlugin(id string) {
	m.notify.reset(id)
	m.tools.dropPlugin(id)
	m.mu.Lock()
	var closed []string
	owners := map[string]string{}
	for subID, s := range m.subs {
		if s.pluginID == id {
			closed = append(closed, subID)
			owners[subID] = s.owner
			delete(m.subs, subID)
		}
	}
	for expID, t := range m.tunnels {
		if t.pluginID == id {
			delete(m.tunnels, expID)
		}
	}
	host := m.host
	m.mu.Unlock()
	if host != nil {
		for _, subID := range closed {
			host.PluginRPCClosed(owners[subID], protocol.PluginRPCClosedPayload{SubscriptionID: subID, PluginID: id, Error: "plugin stopped"})
		}
	}
}

func (m *Manager) stopInstalled() {
	list, err := m.listPlugins()
	if err != nil {
		return
	}
	for _, p := range list {
		if p.Source != "builtin" {
			m.stopPlugin(p.ID)
		}
	}
}

// Close stops every plugin process.
func (m *Manager) Close() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.procs))
	for id := range m.procs {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.stopPlugin(id)
	}
}

// Reload stops the plugin, re-reads its manifest from disk and starts it again. A failed reload stays failed; the old code is not restored.
func (m *Manager) Reload(id string) (protocol.PluginManifest, error) {
	p, ok := m.get(id)
	if !ok {
		return protocol.PluginManifest{}, fmt.Errorf("plugin %q not found", id)
	}
	if p.Source == "builtin" {
		return protocol.PluginManifest{}, fmt.Errorf("built-in plugin %q cannot be reloaded", id)
	}
	m.logRing(id).add("kaji", "reloading")
	m.stopPlugin(id)
	fresh, err := loadManifest(p.Path)
	if err != nil {
		m.mu.Lock()
		m.procs[id] = failedProcess(id, err)
		m.mu.Unlock()
		m.logRing(id).add("stderr", "reload failed: "+err.Error())
		m.contributionsChanged()
		return p, err
	}
	fresh.ID = p.ID
	fresh.Path = p.Path
	fresh.Source = p.Source
	fresh.Enabled = p.Enabled
	fresh.Installation = p.Installation
	if fresh.Name == "" {
		fresh.Name = fresh.ID
	}
	if err := m.store.SavePlugin(fresh); err != nil {
		return p, err
	}
	m.invalidatePluginCache()
	var startErr error
	if m.active(fresh) {
		startErr = m.startPlugin(fresh)
	}
	m.contributionsChanged()
	fresh.Status, fresh.StatusError = m.status(fresh)
	return fresh, startErr
}

func (m *Manager) processExited(proc *pluginProcess) {
	m.mu.Lock()
	current := m.procs[proc.pluginID] == proc
	m.mu.Unlock()
	if current {
		m.releasePlugin(proc.pluginID)
	}
	m.contributionsChanged()
}

func (m *Manager) contributionsChanged() {
	if h := m.getHost(); h != nil {
		h.PluginContributionsChanged()
	}
}

// ProcessContributions returns the current contributions of every running plugin process, keyed by plugin ID.
func (m *Manager) ProcessContributions() map[string]Contributions {
	out := map[string]Contributions{}
	for _, p := range m.running() {
		out[p.pluginID] = p.contributions()
	}
	return out
}

// InvokeContext dispatches plugin RPC: built-in settings/status methods, then the plugin process's invoke handler.
func (m *Manager) InvokeContext(ctx context.Context, pluginID, method string, params map[string]any) (map[string]any, error) {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "settings.read", "get_settings", "settings.write", "set_settings", "status":
		return m.Invoke(pluginID, method, params)
	}
	proc := m.process(pluginID)
	if proc == nil {
		return m.Invoke(pluginID, method, params)
	}
	if params == nil {
		params = map[string]any{}
	}
	out, err := proc.call(ctx, map[string]any{"type": "invoke", "method": method, "input": params})
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if len(out) > 0 && json.Unmarshal(out, &obj) == nil && obj != nil {
		return obj, nil
	}
	var anyVal any
	if len(out) > 0 {
		_ = json.Unmarshal(out, &anyVal)
	}
	return map[string]any{"result": anyVal}, nil
}

// SettingsChanged tells a running plugin its settings changed.
func (m *Manager) SettingsChanged(pluginID string) {
	if proc := m.process(pluginID); proc != nil {
		vals, _ := m.GetSettings(pluginID)
		_ = proc.send(map[string]any{"type": "settings.changed", "settingsId": pluginID, "settings": vals})
	}
}

// Subscribe opens a plugin RPC subscription owned by owner (a client session). Events are routed only to that owner.
func (m *Manager) Subscribe(ctx context.Context, owner, pluginID, method string, input json.RawMessage) (string, error) {
	proc := m.process(pluginID)
	if proc == nil {
		return "", fmt.Errorf("plugin %q is not running", pluginID)
	}
	subID := "sub-" + uuid.NewString()[:12]
	m.mu.Lock()
	m.subs[subID] = subscription{pluginID: pluginID, owner: owner}
	m.mu.Unlock()
	var in any = map[string]any{}
	if len(input) > 0 {
		in = input
	}
	if _, err := proc.call(ctx, map[string]any{"type": "subscribe", "subscriptionId": subID, "method": method, "input": in}); err != nil {
		m.mu.Lock()
		delete(m.subs, subID)
		m.mu.Unlock()
		return "", err
	}
	return subID, nil
}

// Unsubscribe ends one subscription. Only its owner may end it.
func (m *Manager) Unsubscribe(owner, subID string) error {
	m.mu.Lock()
	s, ok := m.subs[subID]
	if ok && s.owner == owner {
		delete(m.subs, subID)
	}
	m.mu.Unlock()
	if !ok || s.owner != owner {
		return fmt.Errorf("subscription %q not found", subID)
	}
	if proc := m.process(s.pluginID); proc != nil {
		_ = proc.send(map[string]any{"type": "unsubscribe", "subscriptionId": subID})
	}
	return nil
}

// ReleaseOwner ends every subscription a disconnected client owned.
func (m *Manager) ReleaseOwner(owner string) {
	m.mu.Lock()
	var ended []subscription
	var ids []string
	for id, s := range m.subs {
		if s.owner == owner {
			ended = append(ended, s)
			ids = append(ids, id)
			delete(m.subs, id)
		}
	}
	m.mu.Unlock()
	for i, s := range ended {
		if proc := m.process(s.pluginID); proc != nil {
			_ = proc.send(map[string]any{"type": "unsubscribe", "subscriptionId": ids[i]})
		}
	}
}

func (m *Manager) subscriptionEvent(pluginID, subID string, event json.RawMessage) {
	m.mu.Lock()
	s, ok := m.subs[subID]
	host := m.host
	m.mu.Unlock()
	if !ok || s.pluginID != pluginID || host == nil {
		return
	}
	host.PluginRPCEvent(s.owner, protocol.PluginRPCEventPayload{SubscriptionID: subID, PluginID: pluginID, Event: event})
}

func (m *Manager) subscriptionClosed(subID, errMsg string) {
	m.mu.Lock()
	s, ok := m.subs[subID]
	delete(m.subs, subID)
	host := m.host
	m.mu.Unlock()
	if ok && host != nil {
		host.PluginRPCClosed(s.owner, protocol.PluginRPCClosedPayload{SubscriptionID: subID, PluginID: s.pluginID, Error: errMsg})
	}
}

func (m *Manager) timelineAppend(req protocol.SessionTimelineAppendRequest) error {
	h := m.getHost()
	if h == nil {
		return errors.New("timeline append is unavailable")
	}
	return h.PluginTimelineAppend(req)
}

func (m *Manager) setWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error) {
	h := m.getHost()
	if h == nil {
		return protocol.WorkspaceLabelsEditResponse{}, errors.New("workspace labels are unavailable")
	}
	return h.PluginSetWorkspaceLabels(req)
}

// UsageSnapshots fetches every plugin-contributed usage source. Failures become error snapshots so one plugin cannot hide the others.
func (m *Manager) UsageSnapshots(ctx context.Context) []protocol.UsageSnapshot {
	var out []protocol.UsageSnapshot
	for _, proc := range m.running() {
		for _, src := range proc.contributions().UsageSources {
			snap := protocol.UsageSnapshot{Provider: src.ID, Label: src.Label, FetchedAt: time.Now().UTC()}
			fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			raw, err := proc.call(fctx, map[string]any{"type": "usage.fetch", "sourceId": src.ID, "input": map[string]any{}})
			cancel()
			if err != nil {
				snap.Status = "error"
				snap.Error = err.Error()
			} else if err := json.Unmarshal(raw, &snap); err != nil {
				snap.Status = "error"
				snap.Error = "invalid usage snapshot: " + err.Error()
			}
			if snap.Provider == "" {
				snap.Provider = src.ID
			}
			if snap.Label == "" {
				snap.Label = src.Label
			}
			if snap.Status == "" {
				snap.Status = "ok"
			}
			if snap.FetchedAt.IsZero() {
				snap.FetchedAt = time.Now().UTC()
			}
			out = append(out, snap)
		}
	}
	return out
}

// TunnelProvider is a running plugin's tunnel provider, adapted for the tunnels manager.
type TunnelProvider struct {
	mgr        *Manager
	pluginID   string
	providerID string
	label      string
	exposureID string
}

// TunnelProviders lists tunnel providers contributed by running plugins.
func (m *Manager) TunnelProviders() []*TunnelProvider {
	var out []*TunnelProvider
	for _, proc := range m.running() {
		for _, tp := range proc.contributions().TunnelProviders {
			out = append(out, &TunnelProvider{mgr: m, pluginID: proc.pluginID, providerID: tp.ID, label: tp.Label})
		}
	}
	return out
}

func (t *TunnelProvider) ID() string    { return t.providerID }
func (t *TunnelProvider) Label() string { return t.label }

// Open exposes target through the plugin and returns the public URL.
func (t *TunnelProvider) Open(ctx context.Context, target string) (string, error) {
	proc := t.mgr.process(t.pluginID)
	if proc == nil {
		return "", fmt.Errorf("plugin %q is not running", t.pluginID)
	}
	expID := "exp-" + uuid.NewString()[:12]
	t.mgr.mu.Lock()
	t.mgr.tunnels[expID] = tunnelExposure{pluginID: t.pluginID, providerID: t.providerID}
	t.mgr.mu.Unlock()
	octx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	url, err := proc.openTunnel(octx, t.providerID, expID, target)
	if err != nil {
		t.mgr.tunnelClosed(expID)
		return "", err
	}
	t.exposureID = expID
	return url, nil
}

// Close stops the exposure opened by Open.
func (t *TunnelProvider) Close() error {
	if t.exposureID == "" {
		return nil
	}
	expID := t.exposureID
	t.exposureID = ""
	t.mgr.tunnelClosed(expID)
	if proc := t.mgr.process(t.pluginID); proc != nil {
		return proc.closeTunnel(expID)
	}
	return nil
}

func (m *Manager) tunnelClosed(exposureID string) {
	m.mu.Lock()
	delete(m.tunnels, exposureID)
	m.mu.Unlock()
}
