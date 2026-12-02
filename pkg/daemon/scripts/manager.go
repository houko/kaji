//go:build !js

package scripts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yldm/kaji/pkg/daemon/worktree"
	"github.com/yldm/kaji/pkg/protocol"
	"go.yaml.in/yaml/v3"
)

type runningScript struct {
	mu     sync.Mutex
	status protocol.ScriptStatus
	cancel context.CancelFunc
	output bytes.Buffer
}

// Manager discovers workspace scripts (kaji.yaml / paseo.json / package.json) and runs them with service port allocation.
type Manager struct {
	mu       sync.RWMutex
	running  map[string]*runningScript // key: workspaceID + ":" + scriptID
	onUpdate func(protocol.ScriptStatus)
	// servicePlans holds each workspace's planned service ports (workspaceID -> scriptID -> port), so peers see stable PASEO_SERVICE_* values.
	servicePlans map[string]map[string]int
	bindHost     string
}

func NewManager(onUpdate func(protocol.ScriptStatus)) *Manager {
	return &Manager{
		running:      make(map[string]*runningScript),
		onUpdate:     onUpdate,
		servicePlans: make(map[string]map[string]int),
		bindHost:     "127.0.0.1",
	}
}

// SetServiceBindHost sets the HOST exported to service scripts (see worktree.ResolveServiceBindHost).
func (m *Manager) SetServiceBindHost(host string) {
	m.mu.Lock()
	m.bindHost = host
	m.mu.Unlock()
}

// Discover reads script definitions from kaji.yaml, paseo.json, or package.json inside cwd.
func (m *Manager) Discover(cwd string) []protocol.ScriptConfig {
	if cwd == "" {
		return nil
	}
	// 1. kaji.yaml
	if b, err := os.ReadFile(filepath.Join(cwd, "kaji.yaml")); err == nil {
		var cfg struct {
			Scripts []protocol.ScriptConfig `yaml:"scripts"`
		}
		if yaml.Unmarshal(b, &cfg) == nil && len(cfg.Scripts) > 0 {
			return normalizeScripts(cfg.Scripts)
		}
	}
	// 2. paseo.json
	if b, err := os.ReadFile(filepath.Join(cwd, "paseo.json")); err == nil {
		var cfg struct {
			Scripts map[string]any `json:"scripts"`
		}
		if json.Unmarshal(b, &cfg) == nil && len(cfg.Scripts) > 0 {
			var out []protocol.ScriptConfig
			for name, raw := range cfg.Scripts {
				switch v := raw.(type) {
				case string:
					out = append(out, protocol.ScriptConfig{ID: name, Name: name, Command: v})
				case map[string]any:
					cmdStr, _ := v["command"].(string)
					if cmdStr != "" {
						sc := protocol.ScriptConfig{ID: name, Name: name, Command: cmdStr}
						if t, _ := v["type"].(string); t == "service" {
							sc.Type = "service"
							if port, ok := v["port"].(float64); ok && port > 0 && port <= 65535 {
								sc.ServicePort = int(port)
							}
						}
						out = append(out, sc)
					}
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	// 3. package.json fallback
	if b, err := os.ReadFile(filepath.Join(cwd, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(b, &pkg) == nil {
			var out []protocol.ScriptConfig
			for _, preferred := range []string{"dev", "start", "test", "build", "lint"} {
				if cmd, ok := pkg.Scripts[preferred]; ok && cmd != "" {
					out = append(out, protocol.ScriptConfig{ID: preferred, Name: preferred, Command: "npm run " + preferred})
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	// 4. go.mod fallback
	if _, err := os.Stat(filepath.Join(cwd, "go.mod")); err == nil {
		return []protocol.ScriptConfig{
			{ID: "test", Name: "go test", Command: "go test ./..."},
			{ID: "vet", Name: "go vet", Command: "go vet ./..."},
		}
	}
	return nil
}

func normalizeScripts(in []protocol.ScriptConfig) []protocol.ScriptConfig {
	for i := range in {
		if in[i].ID == "" {
			in[i].ID = in[i].Name
		}
		if in[i].Name == "" {
			in[i].Name = in[i].ID
		}
	}
	return in
}

func (m *Manager) ListStatuses(workspaceID, cwd string) []protocol.ScriptStatus {
	configs := m.Discover(cwd)
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]protocol.ScriptStatus, 0, len(configs))
	for _, sc := range configs {
		key := workspaceID + ":" + sc.ID
		if rs, ok := m.running[key]; ok {
			rs.mu.Lock()
			st := rs.status
			st.OutputTail = tailString(rs.output.String(), 4000)
			rs.mu.Unlock()
			out = append(out, st)
			continue
		}
		out = append(out, protocol.ScriptStatus{
			ScriptID:    sc.ID,
			WorkspaceID: workspaceID,
			Name:        sc.Name,
			Command:     sc.Command,
		})
	}
	return out
}

func (m *Manager) Start(workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error) {
	return m.StartWithEnv(workspaceID, cwd, scriptID, nil)
}

func (m *Manager) StartWithEnv(workspaceID, cwd, scriptID string, extraEnv map[string]string) (protocol.ScriptStatus, error) {
	configs := m.Discover(cwd)
	var target *protocol.ScriptConfig
	for i := range configs {
		if configs[i].ID == scriptID {
			target = &configs[i]
			break
		}
	}
	if target == nil {
		return protocol.ScriptStatus{}, fmt.Errorf("script %q not found", scriptID)
	}
	_ = m.Stop(workspaceID, scriptID)

	var serviceEnv map[string]string
	port := target.ServicePort
	if target.Type == "service" {
		var err error
		port, serviceEnv, err = m.planServicePort(workspaceID, cwd, target.ID, configs, extraEnv)
		if err != nil {
			return protocol.ScriptStatus{}, err
		}
	} else if port == 0 {
		port = allocateFreePort()
	}
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", target.Command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", target.Command)
	}
	cmd.Dir = cwd
	if target.Cwd != "" {
		cmd.Dir = filepath.Join(cwd, target.Cwd)
	}
	env := append(os.Environ(), fmt.Sprintf("PORT=%d", port), fmt.Sprintf("KAJI_PORT=%d", port))
	for k, v := range extraEnv {
		if k != "" {
			env = append(env, k+"="+v)
		}
	}
	for k, v := range serviceEnv {
		env = append(env, k+"="+v)
	}
	for k, v := range target.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env

	rs := &runningScript{
		cancel: cancel,
		status: protocol.ScriptStatus{
			ScriptID:    target.ID,
			WorkspaceID: workspaceID,
			Name:        target.Name,
			Command:     target.Command,
			Running:     true,
			Port:        port,
			StartedAt:   &now,
		},
	}
	writer := &scriptLogWriter{rs: rs, onUpdate: m.onUpdate}
	cmd.Stdout = writer
	cmd.Stderr = writer

	if err := cmd.Start(); err != nil {
		cancel()
		return protocol.ScriptStatus{}, err
	}
	rs.status.PID = cmd.Process.Pid

	key := workspaceID + ":" + scriptID
	m.mu.Lock()
	m.running[key] = rs
	m.mu.Unlock()
	if m.onUpdate != nil {
		m.onUpdate(rs.status)
	}

	go func() {
		err := cmd.Wait()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		rs.mu.Lock()
		rs.status.Running = false
		rs.status.ExitCode = &code
		rs.status.OutputTail = tailString(rs.output.String(), 4000)
		st := rs.status
		rs.mu.Unlock()
		if m.onUpdate != nil {
			m.onUpdate(st)
		}
	}()

	return rs.status, nil
}

func (m *Manager) Stop(workspaceID, scriptID string) error {
	key := workspaceID + ":" + scriptID
	m.mu.RLock()
	rs, ok := m.running[key]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	rs.mu.Lock()
	cancel := rs.cancel
	rs.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// StopWorkspace stops every running script of a workspace and forgets its service port plan.
func (m *Manager) StopWorkspace(workspaceID string) {
	prefix := workspaceID + ":"
	m.mu.Lock()
	var list []*runningScript
	for key, rs := range m.running {
		if strings.HasPrefix(key, prefix) {
			list = append(list, rs)
		}
	}
	delete(m.servicePlans, workspaceID)
	m.mu.Unlock()
	for _, rs := range list {
		rs.mu.Lock()
		if rs.cancel != nil {
			rs.cancel()
		}
		rs.mu.Unlock()
	}
}

// planServicePort returns the service's port and its peer env. Every service script of the workspace gets a planned port on first use (Paseo ensureWorkspaceServicePortPlan); a planned port that is no longer free is re-allocated (refreshWorkspaceServicePort).
func (m *Manager) planServicePort(workspaceID, cwd, scriptID string, configs []protocol.ScriptConfig, extraEnv map[string]string) (int, map[string]string, error) {
	wtCfg, err := worktree.Load(cwd)
	if err != nil {
		return 0, nil, err
	}
	var services []protocol.ScriptConfig
	names := make([]string, 0, len(configs))
	for _, sc := range configs {
		if sc.Type == "service" {
			services = append(services, sc)
			names = append(names, sc.Name)
		}
	}
	if err := worktree.CheckServiceEnvCollisions(names); err != nil {
		return 0, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	plan := m.servicePlans[workspaceID]
	if plan == nil {
		plan = make(map[string]int)
		m.servicePlans[workspaceID] = plan
	}
	reserved := func(except string) map[int]bool {
		out := make(map[int]bool, len(plan))
		for id, p := range plan {
			if id != except {
				out[p] = true
			}
		}
		return out
	}
	allocate := func(sc protocol.ScriptConfig) (int, error) {
		if sc.ServicePort > 0 {
			return sc.ServicePort, nil
		}
		return worktree.AllocateServicePort(worktree.PortRequest{
			Allocation:  wtCfg.ServicePorts,
			Cwd:         cwd,
			ScriptName:  sc.Name,
			WorkspaceID: workspaceID,
			Branch:      extraEnv["PASEO_BRANCH_NAME"],
			Reserved:    reserved(sc.ID),
		})
	}
	for _, sc := range services {
		if _, ok := plan[sc.ID]; ok {
			continue
		}
		p, err := allocate(sc)
		if err != nil {
			return 0, nil, err
		}
		plan[sc.ID] = p
	}
	if p := plan[scriptID]; p > 0 && !worktree.PortAvailable(p) {
		for _, sc := range services {
			if sc.ID == scriptID && sc.ServicePort == 0 {
				np, err := allocate(sc)
				if err != nil {
					return 0, nil, err
				}
				plan[scriptID] = np
			}
		}
	}
	peers := make(map[string]int, len(services))
	for _, sc := range services {
		peers[sc.Name] = plan[sc.ID]
	}
	var self string
	for _, sc := range services {
		if sc.ID == scriptID {
			self = sc.Name
		}
	}
	env, err := worktree.ServiceEnv(self, m.bindHost, peers)
	if err != nil {
		return 0, nil, err
	}
	return plan[scriptID], env, nil
}

func (m *Manager) StopAll() {
	m.mu.RLock()
	list := make([]*runningScript, 0, len(m.running))
	for _, rs := range m.running {
		list = append(list, rs)
	}
	m.mu.RUnlock()
	for _, rs := range list {
		rs.mu.Lock()
		if rs.cancel != nil {
			rs.cancel()
		}
		rs.mu.Unlock()
	}
}

type scriptLogWriter struct {
	rs       *runningScript
	onUpdate func(protocol.ScriptStatus)
}

func (w *scriptLogWriter) Write(p []byte) (int, error) {
	w.rs.mu.Lock()
	w.rs.output.Write(p)
	if w.rs.output.Len() > 32*1024 {
		w.rs.output.Next(w.rs.output.Len() - 32*1024)
	}
	w.rs.status.OutputTail = tailString(w.rs.output.String(), 4000)
	st := w.rs.status
	w.rs.mu.Unlock()
	if w.onUpdate != nil {
		w.onUpdate(st)
	}
	return len(p), nil
}

func tailString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[len(s)-maxLen:]
}

func allocateFreePort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0
	}
	defer ln.Close()
	if addr, ok := ln.Addr().(*net.TCPAddr); ok {
		return addr.Port
	}
	return 0
}
