//go:build !js

package scripts

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// Lifecycle and health probe tuning, matching Paseo's ScriptHealthMonitor and tree-kill defaults.
const (
	healthPollInterval   = 3 * time.Second
	healthProbeTimeout   = 500 * time.Millisecond
	healthGrace          = 5 * time.Second
	healthFailuresToFail = 2
	stopGraceTimeout     = 5 * time.Second
	stopForceTimeout     = 2 * time.Second
)

const (
	maxScriptOutputBytes = 32 * 1024
	maxScriptTailBytes   = 4000
	tailSlabSize         = 32 * 1024
)

type runningScript struct {
	mu           sync.Mutex
	status       protocol.ScriptStatus
	config       protocol.ScriptConfig
	outputBuf    []byte // slack buffer up to 2*maxScriptOutputBytes
	output       []byte // trailing <= maxScriptOutputBytes window into outputBuf
	written      int64  // bytes written so far, of which output holds the last
	tailRedactor *secrets.Redactor
	tailStream   *secrets.Stream
	// tailSlab is an append-only byte arena for immutable OutputTail snapshots;
	// previously appended bytes are never mutated after write, and rollover allocates a fresh slab.
	tailSlab  []byte
	tailDirty bool
	plain     bool // started in a directory without naming a workspace
	exited    chan struct{}
	stopOnce  sync.Once
	stopped   chan struct{} // closed once the process group is gone
	failures  int
	startedAt time.Time
	// adopted marks a script another daemon started and waits for (see Adopt).
	adopted bool
}

func (rs *runningScript) appendOutputLocked(p []byte) {
	rs.written += int64(len(p))
	if len(p) == 0 {
		return
	}
	if len(p) >= maxScriptOutputBytes {
		if cap(rs.outputBuf) < maxScriptOutputBytes {
			rs.outputBuf = make([]byte, maxScriptOutputBytes, 2*maxScriptOutputBytes)
		} else {
			rs.outputBuf = rs.outputBuf[:maxScriptOutputBytes]
		}
		copy(rs.outputBuf, p[len(p)-maxScriptOutputBytes:])
		rs.output = rs.outputBuf
		return
	}
	// Compact only when the slack buffer (2*maxScriptOutputBytes) would overflow,
	// turning 32 KiB memmove per write into amortized O(1).
	if len(rs.outputBuf)+len(p) > 2*maxScriptOutputBytes {
		copy(rs.outputBuf[:maxScriptOutputBytes], rs.output)
		rs.outputBuf = rs.outputBuf[:maxScriptOutputBytes]
	} else if cap(rs.outputBuf) == 0 {
		rs.outputBuf = make([]byte, 0, min(max(len(p)*2, 4096), 2*maxScriptOutputBytes))
	}
	rs.outputBuf = append(rs.outputBuf, p...)
	if len(rs.outputBuf) > maxScriptOutputBytes {
		rs.output = rs.outputBuf[len(rs.outputBuf)-maxScriptOutputBytes:]
	} else {
		rs.output = rs.outputBuf
	}
}

func appendImmutableTailBytes(slab []byte, src []byte) ([]byte, string) {
	if len(src) == 0 {
		return slab, immutableTailString(slab)
	}
	if len(src) >= maxScriptTailBytes {
		src = src[len(src)-maxScriptTailBytes:]
		need := max(tailSlabSize, len(src))
		if cap(slab)-len(slab) < len(src) {
			slab = make([]byte, 0, need)
		}
		slab = append(slab, src...)
		return slab, immutableTailString(slab)
	}
	if cap(slab)-len(slab) < len(src) {
		keep := min(len(slab), maxScriptTailBytes)
		next := make([]byte, keep, max(tailSlabSize, keep+len(src)))
		copy(next, slab[len(slab)-keep:])
		slab = next
	}
	slab = append(slab, src...)
	return slab, immutableTailString(slab)
}

func appendImmutableTailString(slab []byte, src string) ([]byte, string) {
	if len(src) == 0 {
		return slab, immutableTailString(slab)
	}
	if len(src) >= maxScriptTailBytes {
		src = src[len(src)-maxScriptTailBytes:]
		need := max(tailSlabSize, len(src))
		if cap(slab)-len(slab) < len(src) {
			slab = make([]byte, 0, need)
		}
		slab = append(slab, src...)
		return slab, immutableTailString(slab)
	}
	if cap(slab)-len(slab) < len(src) {
		keep := min(len(slab), maxScriptTailBytes)
		next := make([]byte, keep, max(tailSlabSize, keep+len(src)))
		copy(next, slab[len(slab)-keep:])
		slab = next
	}
	slab = append(slab, src...)
	return slab, immutableTailString(slab)
}

func immutableTailString(slab []byte) string {
	if len(slab) == 0 {
		return ""
	}
	start := 0
	if len(slab) > maxScriptTailBytes {
		start = len(slab) - maxScriptTailBytes
	}
	// Safe because tailSlab is strictly append-only; bytes in [start:len(slab)] are never overwritten.
	return unsafe.String(unsafe.SliceData(slab[start:]), len(slab)-start)
}

type discoverCacheEntry struct {
	paths     [4]string
	sigs      [4]fileSig
	sourceIdx int
	configs   []protocol.ScriptConfig
}

// Manager discovers workspace scripts (kaji.yaml / paseo.json / package.json) and runs them with service port allocation, peer service env, process-group shutdown and health probes.
type Manager struct {
	mu       sync.RWMutex
	running  map[string]*runningScript // key: scopeOf(workspace, directory) + ":" + scriptID
	ports    map[string]int            // reserved service ports, stable across restarts; same key as running
	onUpdate func(protocol.ScriptStatus)
	// servicePlans holds each scope's planned service ports (scope -> scriptID -> port), so peers see stable PASEO_SERVICE_* values.
	servicePlans map[string]map[string]int
	bindHost     string
	listenHost   string

	discoverMu    sync.RWMutex
	discoverCache map[string]*discoverCacheEntry

	monitorOnce sync.Once
	closeOnce   sync.Once
	done        chan struct{}
	probe       func(ctx context.Context, cfg protocol.ScriptConfig, port int) bool
	// redactor finds what masks a workspace's secrets in script output before it leaves the manager; nil passes output through.
	redactor func(workspaceID string) *secrets.Redactor
	// workspaceDir finds a workspace's directory, "" when there is none.
	workspaceDir func(workspaceID string) string
	// handedOver stops updates and redaction: another daemon shows the scripts now, and the store behind both is closed.
	handedOver atomic.Bool
}

// notify tells the daemon about a script's new state.
func (m *Manager) notify(st protocol.ScriptStatus) {
	if m.onUpdate != nil && !m.handedOver.Load() {
		m.onUpdate(st)
	}
}

// SetOutputRedactor installs the masking applied to every script's output. Call it before any script starts.
func (m *Manager) SetOutputRedactor(redactor func(workspaceID string) *secrets.Redactor) {
	m.redactor = redactor
}

// SetWorkspaceDir installs the lookup of a workspace's directory, without which no script of a directory is handed over to a workspace. Call it before any script starts.
func (m *Manager) SetWorkspaceDir(dir func(workspaceID string) string) { m.workspaceDir = dir }

// secretsOf is the redactor of the script's workspace, which passes text through when it is nil. The caller holds rs.mu.
func (m *Manager) secretsOf(rs *runningScript) *secrets.Redactor {
	if m.redactor == nil {
		return nil
	}
	return m.redactor(rs.status.WorkspaceID)
}

// outputTail is the end of a script's output as clients see it, secrets masked. The caller holds rs.mu.
func (m *Manager) outputTail(rs *runningScript) string {
	if m.handedOver.Load() {
		// Nobody sees it: the daemon that adopted the script reads the output itself and redacts it.
		return ""
	}
	red := m.secretsOf(rs)
	if red == nil {
		if !rs.tailDirty && rs.tailRedactor == nil && len(rs.tailSlab) > 0 {
			return immutableTailString(rs.tailSlab)
		}
		b := rs.output
		if len(b) > maxScriptTailBytes {
			b = b[len(b)-maxScriptTailBytes:]
		}
		return string(b)
	}
	if len(rs.output) == 0 {
		return ""
	}
	view := unsafe.String(unsafe.SliceData(rs.output), len(rs.output))
	return strings.Clone(tailString(red.Redact(view), maxScriptTailBytes))
}

// outputTailIncremental updates the cached immutable tail slab with the newly written chunk p instead of allocating 4 KiB per Write. The caller holds rs.mu.
func (m *Manager) outputTailIncremental(rs *runningScript, p []byte) string {
	if m.handedOver.Load() {
		return ""
	}
	red := m.secretsOf(rs)
	if red == nil {
		if rs.tailRedactor != nil || rs.tailDirty {
			rs.tailRedactor = nil
			rs.tailStream = nil
			rs.tailSlab = nil
			rs.tailDirty = false
			var tail string
			rs.tailSlab, tail = appendImmutableTailBytes(nil, rs.output)
			return tail
		}
		if len(rs.tailSlab) == 0 && len(rs.output) > 0 {
			var tail string
			rs.tailSlab, tail = appendImmutableTailBytes(nil, rs.output)
			return tail
		}
		var tail string
		rs.tailSlab, tail = appendImmutableTailBytes(rs.tailSlab, p)
		return tail
	}
	if rs.tailRedactor != red || rs.tailStream == nil || rs.tailDirty {
		rs.tailRedactor = red
		rs.tailStream = red.NewStream()
		rs.tailSlab = nil
		rs.tailDirty = false
		if len(rs.output) > 0 {
			var tail string
			rs.tailStream.WriteTo(rs.output, func(chunk string) {
				rs.tailSlab, tail = appendImmutableTailString(rs.tailSlab, chunk)
			})
			return tail
		}
		return ""
	}
	if len(p) > 0 {
		var tail string
		emitted := false
		rs.tailStream.WriteTo(p, func(chunk string) {
			rs.tailSlab, tail = appendImmutableTailString(rs.tailSlab, chunk)
			emitted = true
		})
		if emitted {
			return tail
		}
	}
	return immutableTailString(rs.tailSlab)
}

// scopeOf is what a script ID is unique in: the workspace, or the directory for one that is no workspace.
func scopeOf(workspaceID, cwd string) string {
	if workspaceID != "" || cwd == "" {
		return workspaceID
	}
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		return real
	}
	return filepath.Clean(cwd)
}

// workspaceScope is scopeOf for a request. Scripts started in a directory before it became this workspace are handed over to it, or nobody could see or stop them anymore. A request may also name a workspace and a directory that is not the workspace's; the scripts of that directory stay its own.
func (m *Manager) workspaceScope(workspaceID, cwd string) string {
	scope, dir := scopeOf(workspaceID, cwd), scopeOf("", cwd)
	if scope == dir || dir == "" || m.workspaceDir == nil || scopeOf("", m.workspaceDir(workspaceID)) != dir {
		return scope
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, rs := range m.running {
		id, ok := strings.CutPrefix(key, dir+":")
		if !ok || rs.config.ID != id {
			continue
		}
		if own := m.running[scope+":"+id]; own != nil && own.alive() {
			continue
		}
		rs.mu.Lock()
		rs.status.WorkspaceID, rs.status.Cwd = workspaceID, ""
		rs.mu.Unlock()
		delete(m.running, key)
		m.running[scope+":"+id] = rs
		if port, ok := m.ports[key]; ok {
			delete(m.ports, key)
			m.ports[scope+":"+id] = port
		}
	}
	if plan := m.servicePlans[dir]; plan != nil && m.servicePlans[scope] == nil {
		delete(m.servicePlans, dir)
		m.servicePlans[scope] = plan
	}
	return scope
}

func (rs *runningScript) alive() bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.status.Running
}

func NewManager(onUpdate func(protocol.ScriptStatus)) *Manager {
	return &Manager{
		running:      make(map[string]*runningScript),
		ports:        make(map[string]int),
		onUpdate:     onUpdate,
		servicePlans: make(map[string]map[string]int),
		bindHost:     "127.0.0.1",
		done:         make(chan struct{}),
		probe:        probeService,
	}
}

// SetServiceBindHost sets the HOST exported to service scripts (see worktree.ResolveServiceBindHost).
func (m *Manager) SetServiceBindHost(host string) {
	m.mu.Lock()
	m.bindHost = host
	m.mu.Unlock()
}

// SetListenHost records the daemon listen host; services bind to 0.0.0.0 (HOST env) when the daemon is reachable off-host.
func (m *Manager) SetListenHost(host string) {
	m.mu.Lock()
	m.listenHost = host
	m.mu.Unlock()
}

// Discover reads script definitions from kaji.yaml, paseo.json, or package.json inside cwd. A kaji.yaml that does not parse or declares an unusable script is an error, never a reason to guess from the other files.
func (m *Manager) Discover(cwd string) ([]protocol.ScriptConfig, error) {
	if cwd == "" {
		return nil, nil
	}
	m.discoverMu.RLock()
	cached := m.discoverCache[cwd]
	m.discoverMu.RUnlock()
	if cached != nil {
		hit := true
		for i := 0; i <= cached.sourceIdx; i++ {
			if statFileSig(cached.paths[i]) != cached.sigs[i] {
				hit = false
				break
			}
		}
		if hit {
			return slices.Clone(cached.configs), nil
		}
	}
	paths := [4]string{
		filepath.Join(cwd, "kaji.yaml"),
		filepath.Join(cwd, "paseo.json"),
		filepath.Join(cwd, "package.json"),
		filepath.Join(cwd, "go.mod"),
	}
	var sigs [4]fileSig
	configs, sourceIdx, err := discoverUncached(cwd, paths, &sigs)
	if err != nil {
		return nil, err
	}
	m.discoverMu.Lock()
	if m.discoverCache == nil {
		m.discoverCache = make(map[string]*discoverCacheEntry, 8)
	} else if len(m.discoverCache) >= 128 {
		clear(m.discoverCache)
	}
	m.discoverCache[cwd] = &discoverCacheEntry{
		paths:     paths,
		sigs:      sigs,
		sourceIdx: sourceIdx,
		configs:   slices.Clone(configs),
	}
	m.discoverMu.Unlock()
	return configs, nil
}

func discoverUncached(cwd string, paths [4]string, sigs *[4]fileSig) ([]protocol.ScriptConfig, int, error) {
	// 1. kaji.yaml
	sigs[0] = statFileSig(paths[0])
	if sigs[0].exists {
		if list, err := kajiYAMLScripts(cwd); err != nil || len(list) > 0 {
			return list, 0, err
		}
	}
	// 2. paseo.json
	sigs[1] = statFileSig(paths[1])
	if sigs[1].exists {
		if b, err := os.ReadFile(paths[1]); err == nil {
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
						if cmdStr == "" {
							continue
						}
						sc := protocol.ScriptConfig{ID: name, Name: name, Command: cmdStr}
						sc.Type, _ = v["type"].(string)
						if port, ok := v["port"].(float64); ok && port > 0 && port <= 65535 {
							sc.ServicePort = int(port)
						}
						out = append(out, sc)
					}
				}
				if len(out) > 0 {
					sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
					return out, 1, nil
				}
			}
		}
	}
	// 3. package.json fallback
	sigs[2] = statFileSig(paths[2])
	if sigs[2].exists {
		if b, err := os.ReadFile(paths[2]); err == nil {
			var pkg struct {
				Scripts map[string]string `json:"scripts"`
			}
			if json.Unmarshal(b, &pkg) == nil {
				var out []protocol.ScriptConfig
				for _, preferred := range []string{"dev", "start", "test", "build", "lint"} {
					if cmd, ok := pkg.Scripts[preferred]; ok && cmd != "" {
						sc := protocol.ScriptConfig{ID: preferred, Name: preferred, Command: "npm run " + preferred}
						if preferred == "dev" {
							sc.Type = "service"
						}
						out = append(out, sc)
					}
				}
				if len(out) > 0 {
					return out, 2, nil
				}
			}
		}
	}
	// 4. go.mod fallback
	sigs[3] = statFileSig(paths[3])
	if sigs[3].exists {
		return []protocol.ScriptConfig{
			{ID: "test", Name: "go test", Command: "go test ./..."},
			{ID: "vet", Name: "go vet", Command: "go vet ./..."},
		}, 3, nil
	}
	return nil, 3, nil
}

// kajiScript is one entry of kaji.yaml's scripts section.
type kajiScript struct {
	protocol.ScriptConfig `yaml:",inline"`
	// The all-lowercase spellings were once the only ones read, so files written that way keep working.
	LowerServicePort int    `yaml:"serviceport"`
	LowerHealthURL   string `yaml:"healthurl"`
}

// kajiYAMLScripts reads the scripts section of cwd's kaji.yaml; both results are nil when the file or the section is absent.
func kajiYAMLScripts(cwd string) ([]protocol.ScriptConfig, error) {
	b, err := os.ReadFile(filepath.Join(cwd, "kaji.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read kaji.yaml: %w", err)
	}
	var cfg struct {
		Scripts []kajiScript `yaml:"scripts"`
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse kaji.yaml: %w", err)
	}
	out := make([]protocol.ScriptConfig, 0, len(cfg.Scripts))
	seen := make(map[string]bool, len(cfg.Scripts))
	for i, raw := range cfg.Scripts {
		sc := raw.ScriptConfig
		sc.ID = cmp.Or(sc.ID, sc.Name)
		sc.Name = cmp.Or(sc.Name, sc.ID)
		sc.ServicePort = cmp.Or(sc.ServicePort, raw.LowerServicePort)
		sc.HealthURL = cmp.Or(sc.HealthURL, raw.LowerHealthURL)
		switch {
		case sc.ID == "":
			return nil, fmt.Errorf("kaji.yaml: script %d has no id", i+1)
		case strings.TrimSpace(sc.Command) == "":
			return nil, fmt.Errorf("kaji.yaml: script %q has no command", sc.ID)
		case seen[sc.ID]:
			return nil, fmt.Errorf("kaji.yaml: more than one script has the id %q", sc.ID)
		}
		seen[sc.ID] = true
		out = append(out, sc)
	}
	return out, nil
}

// IsService reports whether a script is a long-running service: explicitly typed, or with a fixed port or health URL.
func IsService(sc protocol.ScriptConfig) bool {
	return sc.Type == "service" || sc.ServicePort > 0 || sc.HealthURL != ""
}

// ListStatuses lists the workspace's scripts with their state. When they cannot be read it returns the error along with the scripts still running, so those can be watched and stopped while the file is broken.
func (m *Manager) ListStatuses(workspaceID, cwd string) ([]protocol.ScriptStatus, error) {
	configs, err := m.Discover(cwd)
	scope := m.workspaceScope(workspaceID, cwd)
	m.mu.RLock()
	defer m.mu.RUnlock()
	status := func(rs *runningScript) protocol.ScriptStatus {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		st := rs.status
		st.OutputTail = m.outputTail(rs)
		return st
	}
	out := make([]protocol.ScriptStatus, 0, len(configs))
	if err != nil {
		for _, rs := range m.running {
			if st := status(rs); st.Running && scopeOf(st.WorkspaceID, st.Cwd) == scope {
				out = append(out, st)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ScriptID < out[j].ScriptID })
		return out, err
	}
	for _, sc := range configs {
		key := scope + ":" + sc.ID
		if rs, ok := m.running[key]; ok {
			out = append(out, status(rs))
			continue
		}
		out = append(out, protocol.ScriptStatus{
			ScriptID:    sc.ID,
			WorkspaceID: workspaceID,
			Name:        sc.Name,
			Command:     sc.Command,
			Service:     IsService(sc),
		})
	}
	return out, nil
}

func (m *Manager) Start(workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error) {
	return m.StartWithEnv(workspaceID, cwd, scriptID, nil)
}

func (m *Manager) StartWithEnv(workspaceID, cwd, scriptID string, extraEnv map[string]string) (protocol.ScriptStatus, error) {
	configs, err := m.Discover(cwd)
	if err != nil {
		return protocol.ScriptStatus{}, err
	}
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
	// A restart must release the old process group (and its port) before the new one binds.
	scope := m.workspaceScope(workspaceID, cwd)
	<-m.stop(scope, scriptID)

	// Typed services get Paseo's planned ports and PASEO_* peer env first, so the generic port plan below reuses those ports.
	var paseoEnv map[string]string
	if target.Type == "service" {
		var err error
		if _, paseoEnv, err = m.planServicePort(workspaceID, cwd, target.ID, configs, extraEnv); err != nil {
			return protocol.ScriptStatus{}, err
		}
	}
	m.mu.Lock()
	ports := m.planPortsLocked(scope, configs)
	listenHost := m.listenHost
	m.mu.Unlock()
	port := ports[target.ID]
	serviceEnv, err := buildServiceEnv(*target, configs, ports, listenHost)
	if err != nil {
		return protocol.ScriptStatus{}, err
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", target.Command)
	} else {
		cmd = exec.Command("sh", "-c", target.Command)
	}
	setProcessGroup(cmd)
	// Bound the wait for stdout/stderr when a detached grandchild keeps the pipes open after the group is gone.
	cmd.WaitDelay = stopForceTimeout
	cmd.Dir = cwd
	if target.Cwd != "" {
		cmd.Dir = filepath.Join(cwd, target.Cwd)
	}
	env := append(os.Environ(), fmt.Sprintf("PORT=%d", port), fmt.Sprintf("KAJI_PORT=%d", port))
	for _, k := range sortedKeys(serviceEnv) {
		env = append(env, k+"="+serviceEnv[k])
	}
	for k, v := range extraEnv {
		if k != "" {
			env = append(env, k+"="+v)
		}
	}
	for _, k := range sortedKeys(paseoEnv) {
		env = append(env, k+"="+paseoEnv[k])
	}
	for k, v := range target.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env

	now := time.Now().UTC()
	rs := &runningScript{
		config:    *target,
		exited:    make(chan struct{}),
		stopped:   make(chan struct{}),
		startedAt: now,
		plain:     workspaceID == "",
		status: protocol.ScriptStatus{
			ScriptID:    target.ID,
			WorkspaceID: workspaceID,
			Name:        target.Name,
			Command:     target.Command,
			Running:     true,
			Port:        port,
			StartedAt:   &now,
			Service:     IsService(*target),
		},
	}
	if IsService(*target) && port > 0 {
		rs.status.Health = protocol.ScriptHealthPending
	}
	writer := &scriptLogWriter{m: m, rs: rs}
	cmd.Stdout = writer
	cmd.Stderr = writer

	if err := cmd.Start(); err != nil {
		return protocol.ScriptStatus{}, err
	}
	rs.status.PID = cmd.Process.Pid

	if workspaceID == "" {
		rs.status.Cwd = scope
	}
	key := scope + ":" + scriptID
	m.mu.Lock()
	m.running[key] = rs
	m.mu.Unlock()
	m.notify(rs.status)
	if rs.status.Health != "" {
		m.monitorOnce.Do(func() { go m.monitor() })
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
		close(rs.exited)
		rs.mu.Lock()
		rs.status.Running = false
		rs.status.Healthy = false
		rs.status.Health = ""
		rs.status.ExitCode = &code
		rs.status.OutputTail = m.outputTail(rs)
		st := rs.status
		rs.mu.Unlock()
		m.notify(st)
	}()

	rs.mu.Lock()
	st := rs.status
	rs.mu.Unlock()
	return st, nil
}

// planPortsLocked assigns every service of the scope a port before any of them starts, so each one can be told its peers' ports (Paseo's planned service ports).
func (m *Manager) planPortsLocked(scope string, configs []protocol.ScriptConfig) map[string]int {
	out := make(map[string]int, len(configs))
	used := make(map[int]bool)
	for _, sc := range configs {
		if sc.ServicePort > 0 {
			out[sc.ID] = sc.ServicePort
			used[sc.ServicePort] = true
		}
	}
	plan := m.servicePlans[scope]
	for _, sc := range configs {
		if _, ok := out[sc.ID]; ok {
			continue
		}
		key := scope + ":" + sc.ID
		if p := plan[sc.ID]; p > 0 && !used[p] {
			m.ports[key] = p
			out[sc.ID] = p
			used[p] = true
			continue
		}
		if p, ok := m.ports[key]; ok && p > 0 && !used[p] {
			out[sc.ID] = p
			used[p] = true
			continue
		}
		p := allocateFreePort()
		for i := 0; i < 8 && used[p]; i++ {
			p = allocateFreePort()
		}
		m.ports[key] = p
		out[sc.ID] = p
		used[p] = true
	}
	return out
}

// ServiceEnvName normalizes a script ID into the KAJI_SERVICE_<NAME>_* env var segment.
func ServiceEnvName(scriptID string) string {
	var buf [64]byte
	out := buf[:0]
	if len(scriptID) > len(buf) {
		out = make([]byte, 0, len(scriptID))
	}
	needSep := false
	for i := 0; i < len(scriptID); i++ {
		c := scriptID[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			if needSep && len(out) > 0 {
				out = append(out, '_')
			}
			out = append(out, c)
			needSep = false
		} else {
			needSep = true
		}
	}
	return string(out)
}

// buildServiceEnv exposes the script's own URL plus every sibling service's port and URL (Paseo's workspace-service-env).
func buildServiceEnv(self protocol.ScriptConfig, configs []protocol.ScriptConfig, ports map[string]int, listenHost string) (map[string]string, error) {
	env := map[string]string{"HOST": serviceBindHost(listenHost)}
	if p := ports[self.ID]; p > 0 {
		env["KAJI_URL"] = localServiceURL(p)
	}
	seen := make(map[string]string)
	var collisions []string
	for _, sc := range configs {
		if !IsService(sc) && sc.ID != self.ID {
			continue
		}
		name := ServiceEnvName(sc.ID)
		if prev, ok := seen[name]; ok {
			collisions = append(collisions, fmt.Sprintf("%s (%s, %s)", name, prev, sc.ID))
			continue
		}
		seen[name] = sc.ID
		if p := ports[sc.ID]; p > 0 && name != "" {
			env["KAJI_SERVICE_"+name+"_PORT"] = strconv.Itoa(p)
			env["KAJI_SERVICE_"+name+"_URL"] = localServiceURL(p)
		}
	}
	if len(collisions) > 0 {
		return nil, fmt.Errorf("service env name collision: %s", strings.Join(collisions, "; "))
	}
	return env, nil
}

func localServiceURL(port int) string { return fmt.Sprintf("http://localhost:%d", port) }

func serviceBindHost(listenHost string) string {
	host := strings.ToLower(strings.TrimSpace(listenHost))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	switch strings.Trim(host, "[]") {
	case "", "localhost", "127.0.0.1", "::1":
		return "127.0.0.1"
	}
	return "0.0.0.0"
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Stop requests graceful termination (SIGTERM to the process group, SIGKILL after a grace period) and returns without waiting.
func (m *Manager) Stop(workspaceID, cwd, scriptID string) error {
	if workspaceID == "" && cwd == "" {
		return m.stopPlain(scriptID)
	}
	scope := m.workspaceScope(workspaceID, cwd)
	m.mu.RLock()
	_, ok := m.running[scope+":"+scriptID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("script %q has not been started in this workspace", scriptID)
	}
	m.stop(scope, scriptID)
	return nil
}

// stopPlain stops a script started without a workspace for a request that does not say in which directory, as the command line up to 0.1.1 sends it.
func (m *Manager) stopPlain(scriptID string) error {
	var found []*runningScript
	m.mu.RLock()
	for _, rs := range m.running {
		if rs.plain && rs.config.ID == scriptID && rs.alive() {
			found = append(found, rs)
		}
	}
	m.mu.RUnlock()
	switch len(found) {
	case 0:
		return fmt.Errorf("script %q has not been started in this workspace", scriptID)
	case 1:
		found[0].terminate()
		return nil
	}
	return fmt.Errorf("script %q runs in %d directories; name the directory to stop it in", scriptID, len(found))
}

// StopRun targets the captured process instance. An old log view cannot stop a newer invocation with the same script ID.
func (m *Manager) StopRun(workspaceID, cwd, scriptID string, started time.Time) error {
	scope := m.workspaceScope(workspaceID, cwd)
	m.mu.RLock()
	rs := m.running[scope+":"+scriptID]
	m.mu.RUnlock()
	if rs == nil {
		return fmt.Errorf("script %q is no longer running", scriptID)
	}
	rs.mu.Lock()
	match := rs.status.Running && rs.status.StartedAt != nil && rs.status.StartedAt.Equal(started)
	rs.mu.Unlock()
	if !match {
		return fmt.Errorf("script %q changed since it was selected", scriptID)
	}
	rs.terminate()
	return nil
}

// stop begins terminating a script and returns a channel closed once its process group is gone.
func (m *Manager) stop(scope, scriptID string) <-chan struct{} {
	m.mu.RLock()
	rs, ok := m.running[scope+":"+scriptID]
	m.mu.RUnlock()
	if !ok {
		done := make(chan struct{})
		close(done)
		return done
	}
	return rs.terminate()
}

// terminate mirrors Paseo's terminateWithTreeKill: graceful signal to the group, wait, then force-kill the group.
func (rs *runningScript) terminate() <-chan struct{} {
	rs.stopOnce.Do(func() {
		rs.mu.Lock()
		pid := rs.status.PID
		rs.mu.Unlock()
		go func() {
			defer close(rs.stopped)
			terminateGroup(pid)
			if waitGroupExit(pid, rs.exited, stopGraceTimeout) {
				return
			}
			killGroup(pid)
			waitGroupExit(pid, rs.exited, stopForceTimeout)
		}()
	})
	return rs.stopped
}

// waitGroupExit polls until the launcher has exited and no process remains in its group, or the timeout passes.
func waitGroupExit(pid int, exited <-chan struct{}, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-exited:
			if !groupAlive(pid) {
				return true
			}
		default:
		}
		select {
		case <-deadline.C:
			return false
		case <-tick.C:
		}
	}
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
	for key := range m.ports {
		if strings.HasPrefix(key, prefix) {
			delete(m.ports, key)
		}
	}
	m.mu.Unlock()
	for _, rs := range list {
		rs.terminate()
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
	scope := scopeOf(workspaceID, cwd)
	plan := m.servicePlans[scope]
	if plan == nil {
		plan = make(map[string]int)
		m.servicePlans[scope] = plan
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

// StopAll terminates every running script and waits for their process groups to exit.
func (m *Manager) StopAll() { m.stopMatching(func(*runningScript) bool { return true }) }

// StopOwn is StopAll for the scripts this manager started, leaving adopted ones to the daemon that adopted them next.
func (m *Manager) StopOwn() { m.stopMatching(func(rs *runningScript) bool { return !rs.adopted }) }

func (m *Manager) stopMatching(match func(*runningScript) bool) {
	m.mu.RLock()
	list := make([]*runningScript, 0, len(m.running))
	for _, rs := range m.running {
		if match(rs) {
			list = append(list, rs)
		}
	}
	m.mu.RUnlock()
	waits := make([]<-chan struct{}, 0, len(list))
	for _, rs := range list {
		waits = append(waits, rs.terminate())
	}
	for _, w := range waits {
		<-w
	}
}

// Close stops all scripts and the health monitor.
func (m *Manager) Close() {
	m.closeOnce.Do(func() { close(m.done) })
	m.StopAll()
}

// monitor probes running services every few seconds: pending until the first probe after a grace period, healthy on success, unhealthy after consecutive failures.
func (m *Manager) monitor() {
	t := time.NewTicker(healthPollInterval)
	defer t.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-t.C:
			m.pollHealth()
		}
	}
}

func (m *Manager) pollHealth() {
	m.mu.RLock()
	list := make([]*runningScript, 0, len(m.running))
	for _, rs := range m.running {
		list = append(list, rs)
	}
	m.mu.RUnlock()

	var wg sync.WaitGroup
	for _, rs := range list {
		rs.mu.Lock()
		eligible := rs.status.Running && rs.status.Health != "" && time.Since(rs.startedAt) >= healthGrace
		cfg, port := rs.config, rs.status.Port
		rs.mu.Unlock()
		if !eligible {
			continue
		}
		wg.Add(1)
		go func(rs *runningScript) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), healthProbeTimeout*2)
			ok := m.probe(ctx, cfg, port)
			cancel()
			if st, changed := rs.recordProbe(ok); changed {
				m.notify(st)
			}
		}(rs)
	}
	wg.Wait()
}

// recordProbe applies one probe result and reports whether the visible health changed.
func (rs *runningScript) recordProbe(ok bool) (protocol.ScriptStatus, bool) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if !rs.status.Running {
		return rs.status, false
	}
	prev := rs.status.Health
	if ok {
		rs.failures = 0
		rs.status.Health = protocol.ScriptHealthHealthy
	} else {
		rs.failures++
		if rs.failures >= healthFailuresToFail {
			rs.status.Health = protocol.ScriptHealthUnhealthy
		}
	}
	rs.status.Healthy = rs.status.Health == protocol.ScriptHealthHealthy
	return rs.status, rs.status.Health != prev
}

// probeService checks HealthURL with an HTTP GET when configured, otherwise a TCP connect to the service port.
func probeService(ctx context.Context, cfg protocol.ScriptConfig, port int) bool {
	if cfg.HealthURL != "" {
		url := strings.ReplaceAll(cfg.HealthURL, "${PORT}", strconv.Itoa(port))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return false
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode < 500
	}
	if port <= 0 {
		return false
	}
	d := net.Dialer{Timeout: healthProbeTimeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

type scriptLogWriter struct {
	m  *Manager
	rs *runningScript
}

func (w *scriptLogWriter) Write(p []byte) (int, error) {
	if w.m.onUpdate == nil || w.m.handedOver.Load() {
		w.rs.mu.Lock()
		w.rs.appendOutputLocked(p)
		w.rs.tailDirty = true
		w.rs.mu.Unlock()
		return len(p), nil
	}
	w.rs.mu.Lock()
	w.rs.appendOutputLocked(p)
	w.rs.status.OutputTail = w.m.outputTailIncremental(w.rs, p)
	st := w.rs.status
	w.rs.mu.Unlock()
	w.m.notify(st)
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
