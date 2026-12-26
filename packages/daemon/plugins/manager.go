//go:build !js

package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// Manager manages installed Kaji/Paseo plugins: manifests, managed sources, long-running plugin processes, lifecycle hooks, slash commands and UI contributions.
type Manager struct {
	store *store.Store

	mu      sync.Mutex
	homeDir string
	host    Host
	global  bool
	procs   map[string]*pluginProcess
	logs    map[string]*logRing
	subs    map[string]subscription
	tunnels map[string]tunnelExposure
	tools   *toolRegistry
	notify  *notificationLimiter
	// providerIDs are the provider IDs currently registered from plugin processes.
	providerIDs map[string]bool
	// starting marks plugins whose process is between spawn and ready; stopGen counts stops per plugin so a start that raced a stop discards its process.
	starting map[string]bool
	stopGen  map[string]int

	// pluginsLoaded caches store.ListPlugins() in memory; invalidated on every Manager mutation.
	pluginsLoaded   bool
	pluginsGen      uint64 // counts invalidations, so a list read before one is not kept after it
	pluginsCache    []protocol.PluginManifest
	pluginsHooksDir []string
	pluginsByID     map[string]protocol.PluginManifest
	slashCmdsGlobal []protocol.SlashCommand
	slashCmdsLocal  []protocol.SlashCommand
}

func NewManager(st *store.Store) *Manager {
	return &Manager{
		store:    st,
		procs:    make(map[string]*pluginProcess),
		logs:     make(map[string]*logRing),
		subs:     make(map[string]subscription),
		tunnels:  make(map[string]tunnelExposure),
		tools:    newToolRegistry(),
		notify:   newNotificationLimiter(),
		starting: make(map[string]bool),
		stopGen:  make(map[string]int),
	}
}

// Configure wires the daemon home (managed sources live under $KAJI_HOME/plugins) and the host callbacks.
func (m *Manager) Configure(homeDir string, host Host) {
	m.mu.Lock()
	m.homeDir = homeDir
	m.host = host
	m.mu.Unlock()
}

func (m *Manager) getHost() Host {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.host
}

// GlobalEnabled reports DaemonConfig.PluginsEnabled as last applied.
func (m *Manager) GlobalEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.global
}

// InitGlobalEnabled records the configured pluginsEnabled value at startup without starting anything; StartAll starts the plugins.
func (m *Manager) InitGlobalEnabled(enabled bool) {
	m.mu.Lock()
	m.global = enabled
	m.mu.Unlock()
}

// SetGlobalEnabled applies the global pluginsEnabled switch: enabling starts every enabled installed plugin, disabling tears them all down. Built-in plugins are unaffected.
func (m *Manager) SetGlobalEnabled(enabled bool) {
	m.mu.Lock()
	changed := m.global != enabled
	m.global = enabled
	m.mu.Unlock()
	if !changed {
		return
	}
	if enabled {
		m.StartAll()
	} else {
		m.stopInstalled()
	}
	m.contributionsChanged()
}

func (m *Manager) invalidatePluginCache() {
	m.mu.Lock()
	m.pluginsLoaded = false
	m.pluginsGen++
	m.pluginsCache = nil
	m.pluginsHooksDir = nil
	m.pluginsByID = nil
	m.slashCmdsGlobal = nil
	m.slashCmdsLocal = nil
	m.mu.Unlock()
}

// listPluginsCached returns read-only cached slices of manifests and precomputed hooks/ paths.
func (m *Manager) listPluginsCached() ([]protocol.PluginManifest, []string, error) {
	for {
		m.mu.Lock()
		if m.pluginsLoaded {
			cached := m.pluginsCache
			hooksDirs := m.pluginsHooksDir
			m.mu.Unlock()
			return cached, hooksDirs, nil
		}
		gen := m.pluginsGen
		m.mu.Unlock()

		list, err := m.store.ListPlugins()
		if err != nil {
			return nil, nil, err
		}
		m.cachePlugins(list, gen)
	}
}

// cachePlugins keeps list, read from the store at generation gen, unless the plugins changed since.
func (m *Manager) cachePlugins(list []protocol.PluginManifest, gen uint64) {
	byID := make(map[string]protocol.PluginManifest, len(list))
	hooksDirs := make([]string, len(list))
	var slashGlobal, slashLocal []protocol.SlashCommand
	for i, p := range list {
		byID[p.ID] = p
		if p.Source != "builtin" && strings.TrimSpace(p.Path) != "" {
			hooksDirs[i] = filepath.Join(p.Path, "hooks")
		}
		if p.Enabled && len(p.Commands) > 0 {
			for _, cmd := range p.Commands {
				cmd.Source = "plugin"
				slashGlobal = append(slashGlobal, cmd)
				if p.Source == "builtin" {
					slashLocal = append(slashLocal, cmd)
				}
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pluginsGen != gen {
		return
	}
	m.pluginsCache = list
	m.pluginsHooksDir = hooksDirs
	m.pluginsByID = byID
	m.slashCmdsGlobal = slashGlobal
	m.slashCmdsLocal = slashLocal
	m.pluginsLoaded = true
}

// listPlugins returns a read-only snapshot of installed plugin manifests from the in-memory cache, loading from store on first access or after any mutation.
func (m *Manager) listPlugins() ([]protocol.PluginManifest, error) {
	list, _, err := m.listPluginsCached()
	return list, err
}

// active reports whether a plugin's contributions should run: built-ins follow their own toggle, installed plugins also need the global switch.
func (m *Manager) active(p protocol.PluginManifest) bool {
	if !p.Enabled {
		return false
	}
	if p.Source == "builtin" {
		return true
	}
	return m.GlobalEnabled()
}

func activeWithGlobal(p protocol.PluginManifest, global bool) bool {
	if !p.Enabled {
		return false
	}
	if p.Source == "builtin" {
		return true
	}
	return global
}

func (m *Manager) List() ([]protocol.PluginManifest, error) {
	cached, hooksDirs, err := m.listPluginsCached()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	global := m.global
	hasProcs := len(m.procs) > 0
	var procsCopy map[string]*pluginProcess
	if hasProcs {
		procsCopy = make(map[string]*pluginProcess, len(m.procs))
		for id, proc := range m.procs {
			procsCopy[id] = proc
		}
	}
	m.mu.Unlock()

	list := make([]protocol.PluginManifest, len(cached))
	copy(list, cached)
	for i := range list {
		p := &list[i]
		var proc *pluginProcess
		if hasProcs {
			proc = procsCopy[p.ID]
		}
		if !p.Enabled || (p.Source != "builtin" && !global) {
			p.Status, p.StatusError = protocol.PluginStatusDisabled, ""
			continue
		}
		if p.Server != nil && len(p.Server.Command) > 0 {
			if proc == nil {
				p.Status, p.StatusError = protocol.PluginStatusStopped, ""
			} else {
				p.Status, p.StatusError = proc.currentStatus()
			}
		}
		if proc != nil && !proc.alive() {
			proc = nil
		}
		p.ActiveHooks = activeHooksResolvedPtr(p, hooksDirs[i], proc)
	}
	return list, nil
}

func (m *Manager) get(id string) (protocol.PluginManifest, bool) {
	m.mu.Lock()
	if m.pluginsLoaded {
		p, ok := m.pluginsByID[id]
		m.mu.Unlock()
		return p, ok
	}
	m.mu.Unlock()
	p, ok, err := m.store.GetPlugin(id)
	if err != nil {
		return protocol.PluginManifest{}, false
	}
	return p, ok
}

// Get returns one installed plugin with its runtime status.
func (m *Manager) Get(id string) (protocol.PluginManifest, bool) {
	p, ok := m.get(id)
	if ok {
		global := m.GlobalEnabled()
		p.Status, p.StatusError = m.statusWithGlobal(p, global)
		p.ActiveHooks = m.activeHooksWithGlobal(p, global)
	}
	return p, ok
}

func (m *Manager) status(p protocol.PluginManifest) (string, string) {
	return m.statusWithGlobal(p, m.GlobalEnabled())
}

func (m *Manager) statusWithGlobal(p protocol.PluginManifest, global bool) (string, string) {
	if !activeWithGlobal(p, global) {
		return protocol.PluginStatusDisabled, ""
	}
	if p.Server == nil || len(p.Server.Command) == 0 {
		return "", ""
	}
	m.mu.Lock()
	proc := m.procs[p.ID]
	m.mu.Unlock()
	if proc == nil {
		return protocol.PluginStatusStopped, ""
	}
	return proc.currentStatus()
}

// loadManifest reads kaji-plugin.yaml / plugin.yaml, then paseo-plugin.json / manifest.json / package.json from dir.
func loadManifest(abs string) (protocol.PluginManifest, error) {
	var manifest protocol.PluginManifest
	for _, candidate := range []string{"kaji-plugin.yaml", "plugin.yaml"} {
		if b, err := os.ReadFile(filepath.Join(abs, candidate)); err == nil {
			if err := yaml.Unmarshal(b, &manifest); err != nil {
				return protocol.PluginManifest{}, fmt.Errorf("%s: %w", candidate, err)
			}
			return manifest, nil
		}
	}
	for _, candidate := range []string{"paseo-plugin.json", "manifest.json", "package.json"} {
		if b, err := os.ReadFile(filepath.Join(abs, candidate)); err == nil {
			if err := json.Unmarshal(b, &manifest); err != nil {
				return protocol.PluginManifest{}, fmt.Errorf("%s: %w", candidate, err)
			}
			return manifest, nil
		}
	}
	return protocol.PluginManifest{
		ID:          filepath.Base(abs),
		Name:        filepath.Base(abs),
		Version:     "0.1.0",
		Description: "Local directory plugin",
	}, nil
}

// validateBuildSteps rejects shell strings and empty argv arrays in manifest.build.
func validateBuildSteps(steps [][]string) error {
	for i, step := range steps {
		if len(step) == 0 {
			return fmt.Errorf("build step %d must be a non-empty argv array", i+1)
		}
		for _, arg := range step {
			if strings.TrimSpace(arg) == "" {
				return fmt.Errorf("build step %d contains an empty argument", i+1)
			}
		}
	}
	return nil
}

// InstallFromDirectory inspects a local plugin directory for kaji-plugin.yaml or paseo-plugin.json and registers it.
func (m *Manager) InstallFromDirectory(dir string) (protocol.PluginManifest, error) {
	return m.installDirectory(dir, "", &protocol.PluginInstallation{Kind: "directory"}, true)
}

func (m *Manager) installDirectory(dir, idOverride string, inst *protocol.PluginInstallation, enabled bool) (protocol.PluginManifest, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return protocol.PluginManifest{}, fmt.Errorf("plugin directory %q does not exist", dir)
	}
	manifest, err := loadManifest(abs)
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	if err := validateBuildSteps(manifest.Build); err != nil {
		return protocol.PluginManifest{}, err
	}
	if id := strings.TrimSpace(idOverride); id != "" {
		manifest.ID = id
	}
	if manifest.ID == "" {
		manifest.ID = filepath.Base(abs)
	}
	if !validPluginID(manifest.ID) {
		return protocol.PluginManifest{}, fmt.Errorf("invalid plugin id %q", manifest.ID)
	}
	if isBuiltinID(manifest.ID) {
		return protocol.PluginManifest{}, fmt.Errorf("plugin id %q is reserved by a built-in plugin", manifest.ID)
	}
	if manifest.Name == "" {
		manifest.Name = manifest.ID
	}
	manifest.Path = abs
	manifest.Source = "directory"
	if inst != nil && inst.Kind != "" && inst.Kind != "directory" {
		manifest.Source = inst.Kind
	}
	if inst != nil {
		if inst.InstalledAt.IsZero() {
			inst.InstalledAt = time.Now().UTC()
		}
		manifest.Installation = inst
	}
	manifest.Enabled = enabled
	manifest.Status, manifest.StatusError = "", ""
	// Reinstalling an existing id replaces its running process.
	m.stopPlugin(manifest.ID)
	if err := m.store.SavePlugin(manifest); err != nil {
		return protocol.PluginManifest{}, err
	}
	m.invalidatePluginCache()
	m.logRing(manifest.ID).add("kaji", "installed ("+manifest.Source+")")
	if m.active(manifest) {
		_ = m.startPlugin(manifest)
	}
	m.contributionsChanged()
	manifest.Status, manifest.StatusError = m.status(manifest)
	return manifest, nil
}

func validPluginID(id string) bool {
	if id == "" || len(id) > 128 || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		ok := r == '-' || r == '_' || r == '.' || r == '@' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return false
		}
	}
	return true
}

var builtinIDSet = func() map[string]struct{} {
	cat := BuiltinCatalog()
	set := make(map[string]struct{}, len(cat))
	for _, b := range cat {
		set[b.ID] = struct{}{}
	}
	return set
}()

func isBuiltinID(id string) bool {
	_, ok := builtinIDSet[id]
	return ok
}

func (m *Manager) SetEnabled(id string, enabled bool) (protocol.PluginManifest, error) {
	p, ok := m.get(id)
	if !ok {
		return protocol.PluginManifest{}, fmt.Errorf("plugin %q not found", id)
	}
	p.Enabled = enabled
	p.Status, p.StatusError = "", ""
	if err := m.store.SavePlugin(p); err != nil {
		return p, err
	}
	m.invalidatePluginCache()
	if m.active(p) {
		_ = m.startPlugin(p)
	} else {
		m.stopPlugin(id)
	}
	m.contributionsChanged()
	p.Status, p.StatusError = m.status(p)
	return p, nil
}

// Remove stops the plugin, clears its log tail and configuration, and deletes a managed (git/npm) checkout it owns. A directory source is never deleted.
func (m *Manager) Remove(id string) error {
	p, ok := m.get(id)
	m.stopPlugin(id)
	if err := m.store.DeletePlugin(id); err != nil {
		return err
	}
	m.invalidatePluginCache()
	m.mu.Lock()
	delete(m.logs, id)
	m.mu.Unlock()
	if ok && p.Installation != nil && p.Installation.Root != "" && m.ownsPath(p.Installation.Root) {
		_ = os.RemoveAll(p.Installation.Root)
	}
	m.contributionsChanged()
	return nil
}

// SlashCommands aggregates all slash commands contributed by enabled plugins.
func (m *Manager) SlashCommands() []protocol.SlashCommand {
	if _, _, err := m.listPluginsCached(); err != nil {
		return nil
	}
	m.mu.Lock()
	var src []protocol.SlashCommand
	if m.global {
		src = m.slashCmdsGlobal
	} else {
		src = m.slashCmdsLocal
	}
	m.mu.Unlock()
	if len(src) == 0 {
		return nil
	}
	return slices.Clone(src)
}

// HookResult records the outcome of running one plugin's lifecycle hook script.
type HookResult struct {
	PluginID string `json:"pluginId"`
	Hook     string `json:"hook"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	ExitCode int    `json:"exitCode"`
	Error    string `json:"error,omitempty"`
}

// RunHook executes all enabled directory plugins that register hookName (via manifest.Hooks
// or a convention script under <pluginDir>/hooks/<hookName>.{sh,js,mjs,py}).
func (m *Manager) RunHook(ctx context.Context, hookName, cwd string, payload map[string]any) []HookResult {
	list, err := m.listPlugins()
	if err != nil {
		return nil
	}
	global := m.GlobalEnabled()
	var results []HookResult
	for _, p := range list {
		if !activeWithGlobal(p, global) || strings.TrimSpace(p.Path) == "" {
			continue
		}
		scriptRel := scriptHookPath(p, hookName)
		if scriptRel == "" {
			continue
		}
		stdout, stderr, code, execErr := runPluginScript(ctx, p, scriptRel, cwd, "", hookName, payload)
		hr := HookResult{
			PluginID: p.ID,
			Hook:     hookName,
			Stdout:   stdout,
			Stderr:   stderr,
			ExitCode: code,
		}
		if execErr != nil {
			hr.Error = execErr.Error()
		}
		results = append(results, hr)
	}
	return results
}

type cachedHookDir struct {
	modTimeNano int64
	scripts     map[string]string
	activeHooks []protocol.PluginHook
}

var (
	hookDirCacheMu sync.RWMutex
	hookDirCache   = make(map[string]cachedHookDir)
	hookExts       = []string{".sh", ".js", ".mjs", ".py"}
)

// hookDirScripts returns the convention hook scripts (<pluginDir>/hooks/<hookName>.{sh,js,mjs,py})
// cached by the hooks/ directory's modification time.
func hookDirScripts(pluginPath string) map[string]string {
	if strings.TrimSpace(pluginPath) == "" {
		return nil
	}
	scripts, _ := hookDirCachedAt(filepath.Join(pluginPath, "hooks"))
	return scripts
}

// hookDirSettleTime is how long a hooks folder must have gone unchanged before its scripts are cached. File systems stamp changes with a clock that moves in steps of up to some milliseconds, so a second change right after the look can leave the same time.
const hookDirSettleTime = 100 * time.Millisecond

func hookDirScriptsAt(hooksDir string) map[string]string {
	scripts, _ := hookDirCachedAt(hooksDir)
	return scripts
}

func hookDirCachedAt(hooksDir string) (map[string]string, []protocol.PluginHook) {
	if hooksDir == "" {
		return nil, nil
	}
	mt, isDir := statDirModTime(hooksDir)
	if !isDir {
		hookDirCacheMu.RLock()
		_, existed := hookDirCache[hooksDir]
		hookDirCacheMu.RUnlock()
		if existed {
			hookDirCacheMu.Lock()
			delete(hookDirCache, hooksDir)
			hookDirCacheMu.Unlock()
		}
		return nil, nil
	}
	hookDirCacheMu.RLock()
	cached, ok := hookDirCache[hooksDir]
	hookDirCacheMu.RUnlock()
	if ok && cached.modTimeNano == mt {
		return cached.scripts, cached.activeHooks
	}

	entries, err := os.ReadDir(hooksDir)
	if err != nil {
		return nil, nil
	}
	present := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			if fi, serr := os.Stat(filepath.Join(hooksDir, e.Name())); serr != nil || fi.IsDir() {
				continue
			}
		}
		present[e.Name()] = true
	}
	scripts := make(map[string]string)
	for _, ext := range hookExts {
		for name := range present {
			if strings.HasSuffix(name, ext) {
				hookName := strings.TrimSuffix(name, ext)
				if _, already := scripts[hookName]; !already {
					scripts[hookName] = filepath.Join("hooks", name)
				}
			}
		}
	}
	var active []protocol.PluginHook
	if len(scripts) > 0 {
		for _, name := range lifecycleHookNames {
			if scripts[name] != "" {
				active = append(active, protocol.PluginHook{Name: name, Priority: protocol.DefaultPluginHookPriority})
			}
		}
	}
	if time.Since(time.Unix(0, mt)) < hookDirSettleTime {
		return scripts, active
	}
	hookDirCacheMu.Lock()
	hookDirCache[hooksDir] = cachedHookDir{modTimeNano: mt, scripts: scripts, activeHooks: active}
	hookDirCacheMu.Unlock()
	return scripts, active
}

// scriptHookPath finds a plugin's script for hookName via manifest.Hooks or the <pluginDir>/hooks/<hookName>.{sh,js,mjs,py} convention.
func scriptHookPath(p protocol.PluginManifest, hookName string) string {
	if p.Hooks != nil {
		if rel := strings.TrimSpace(p.Hooks[hookName]); rel != "" {
			return rel
		}
	}
	if scripts := hookDirScripts(p.Path); scripts != nil {
		return scripts[hookName]
	}
	return ""
}

func scriptHookPathAt(p protocol.PluginManifest, hooksDir, hookName string) string {
	return scriptHookPathAtPtr(&p, hooksDir, hookName)
}

func scriptHookPathAtPtr(p *protocol.PluginManifest, hooksDir, hookName string) string {
	if p.Hooks != nil {
		if rel := strings.TrimSpace(p.Hooks[hookName]); rel != "" {
			return rel
		}
	}
	if hooksDir != "" {
		if scripts := hookDirScriptsAt(hooksDir); scripts != nil {
			return scripts[hookName]
		}
	}
	return ""
}

// ExecuteCommand executes a slash command contributed by an enabled plugin (either via
// a confined script entrypoint in cmd.Exec or prompt template expansion in cmd.Template).
func (m *Manager) ExecuteCommand(ctx context.Context, commandName, args, cwd string) (protocol.PluginCommandResult, error) {
	want := strings.TrimPrefix(strings.TrimSpace(commandName), "/")
	if want == "" {
		return protocol.PluginCommandResult{}, errors.New("command name is required")
	}
	list, err := m.listPlugins()
	if err != nil {
		return protocol.PluginCommandResult{}, err
	}
	global := m.GlobalEnabled()
	for _, p := range list {
		if !activeWithGlobal(p, global) {
			continue
		}
		for _, cmd := range p.Commands {
			if strings.TrimPrefix(cmd.Name, "/") != want {
				continue
			}
			res := protocol.PluginCommandResult{
				PluginID: p.ID,
				Command:  want,
			}
			if strings.TrimSpace(cmd.Template) != "" {
				res.Prompt = strings.ReplaceAll(cmd.Template, "{{args}}", args)
			}
			if strings.TrimSpace(cmd.Exec) != "" && strings.TrimSpace(p.Path) != "" {
				stdout, stderr, code, execErr := runPluginScript(ctx, p, cmd.Exec, cwd, args, "command:"+want, map[string]any{
					"command": want,
					"args":    args,
					"cwd":     cwd,
				})
				res.Stdout = stdout
				res.Stderr = stderr
				res.ExitCode = code
				if res.Prompt == "" && strings.TrimSpace(stdout) != "" {
					res.Prompt = strings.TrimSpace(stdout)
				}
				if said := strings.TrimSpace(stderr + "\n" + stdout); execErr != nil && said != "" {
					// Callers get either a result or an error, so the error has to carry what the script said.
					execErr = fmt.Errorf("%w: %s", execErr, said)
				}
				return res, execErr
			}
			return res, nil
		}
	}
	return protocol.PluginCommandResult{}, fmt.Errorf("plugin slash command %q not found", commandName)
}

// ScriptTimeout stops a hook or command script whose caller sets no deadline of its own.
const ScriptTimeout = 15 * time.Second

func runPluginScript(ctx context.Context, p protocol.PluginManifest, relScript, cwd, args, hookName string, payload any) (string, string, int, error) {
	root, err := filepath.Abs(p.Path)
	if err != nil {
		return "", "", 1, err
	}
	clean := filepath.Clean(filepath.FromSlash(relScript))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", "", 1, fmt.Errorf("plugin script %q escapes plugin root", relScript)
	}
	full := filepath.Join(root, clean)
	relCheck, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", "", 1, fmt.Errorf("plugin script %q escapes plugin root", relScript)
	}
	if _, err := os.Stat(full); err != nil {
		return "", "", 1, fmt.Errorf("plugin script %q not found: %w", relScript, err)
	}

	runCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, ScriptTimeout)
		defer cancel()
	}
	deadline, _ := runCtx.Deadline()
	limit := time.Until(deadline)

	var cmd *exec.Cmd
	ext := strings.ToLower(filepath.Ext(full))
	switch ext {
	case ".js", ".mjs", ".cjs":
		cmd = exec.CommandContext(runCtx, "node", full)
	case ".py":
		cmd = exec.CommandContext(runCtx, "python3", full)
	case ".sh":
		cmd = exec.CommandContext(runCtx, "/bin/sh", full)
	default:
		cmd = exec.CommandContext(runCtx, full)
	}
	if strings.TrimSpace(cwd) != "" {
		cmd.Dir = cwd
	} else {
		cmd.Dir = root
	}
	cmd.Env = append(os.Environ(),
		"KAJI_PLUGIN_ID="+p.ID,
		"KAJI_PLUGIN_DIR="+root,
		"KAJI_HOOK="+hookName,
		"KAJI_CWD="+cmd.Dir,
		"KAJI_ARGS="+args,
	)
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			cmd.Stdin = bytes.NewReader(b)
		}
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	// A script killed at its deadline may leave children holding its output pipes; stop waiting for them shortly after, so a hook's timeout holds.
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("the script was stopped at its time limit of %s", limit.Round(100*time.Millisecond))
		}
	}
	return strings.TrimSpace(outBuf.String()), strings.TrimSpace(errBuf.String()), exitCode, err
}
