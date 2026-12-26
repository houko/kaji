//go:build !js

package providers

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnRequest holds all inputs for running one turn on an agent provider.
type TurnRequest struct {
	SessionID      string
	TurnID         string
	Cwd            string
	Prompt         string
	Attachments    []protocol.SessionAttachment
	Model          string
	Mode           string
	ThinkingOption string
	SystemPrompt   string
	McpServers     map[string]protocol.McpServerConfig
	Env            map[string]string // extra environment for the provider process (KAJI_SESSION_ID, KAJI_SESSION_CWD, KAJI_WORKSPACE_ID)
	Resume         *protocol.SessionPersistenceHandle
	SteerCh        <-chan string // optional channel delivering mid-turn steer instructions (e.g. Codex turn/steer)
	AskPermission  func(ctx context.Context, req protocol.SessionPermissionRequest) (protocol.PermissionDecision, error)
	AskQuestion    func(ctx context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error)
	// Options are the agent's provider options (feature toggles and provider-specific keys), already deep-merged over the provider profile defaults.
	Options map[string]any
	// Launch carries a provider profile's command and environment overrides.
	Launch     LaunchOverride
	Background BackgroundReporter // optional agent-scoped reporter for background work and provider subagents
	// Detachable marks a turn whose caller can take it up again after a daemon restart, so it may run in a worker process. Such a caller calls TurnResult.Settle once the outcome is stored.
	Detachable bool
	// AskPermissionResponse is the optional detailed variant of AskPermission; see AskPermissionDetailed.
	AskPermissionResponse func(ctx context.Context, req protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error)
	// LaunchEnv and Wrap are plugin launch-only contributions (session.open.before) applied to the harness process.
	LaunchEnv map[string]string
	Wrap      []string
	// ReadOnly holds the turn to reading, whatever Mode says: the harness gets no tool that changes files and runs no command that could. A harness that cannot be told so still asks before such a call, and AskPermission refuses it.
	ReadOnly bool
}

// heldMode is the mode for a harness that has one for reading only.
func (r TurnRequest) heldMode() string {
	if r.ReadOnly {
		return protocol.SessionModePlan
	}
	return r.Mode
}

// questionNote is the text typed beside questions, for a provider that knows only answers to its questions. The provider gives it as the answer to those left without one, else adds it to the last answer.
func questionNote(questions []protocol.SessionQuestionItem, answers map[string]string) string {
	if slices.ContainsFunc(questions, func(q protocol.SessionQuestionItem) bool {
		return cmp.Or(q.Header, q.Question) == protocol.QuestionNotes
	}) {
		return ""
	}
	return strings.TrimSpace(answers[protocol.QuestionNotes])
}

// EventSink receives real-time normalized events from a provider during a turn.
type EventSink interface {
	OnReasoningDelta(text string)
	OnAssistantDelta(text string)
	OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail)
	OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail)
	OnTodos(todos []protocol.TodoItem)
	OnNotice(severity, text string)
	OnUsage(usage protocol.SessionUsage)
}

// TurnResult returns final turn metadata and updated persistence handle.
type TurnResult struct {
	Persistence *protocol.SessionPersistenceHandle
	Usage       *protocol.SessionUsage
	LastText    string
	// Model names the model that answered, for a provider whose model is not chosen in Kaji. It is empty when the agent's own model did.
	Model string
	// Compaction carries the context window tokens before and after that a provider reported for a compaction; only Compact sets it.
	Compaction *protocol.CompactionDetail
	// Undelivered holds the messages taken from TurnRequest.SteerCh that did not reach the provider's turn, oldest first.
	Undelivered []string `json:",omitempty"`
	// Settle, when set, tells the worker process that ran the turn that its outcome is stored, so the worker can forget it.
	Settle func() `json:"-"`
}

// Settled reports the turn's outcome as stored to the worker that ran it, if one did.
func (r TurnResult) Settled() {
	if r.Settle != nil {
		r.Settle()
	}
}

// Provider adapts an external or built-in coding agent harness.
type Provider interface {
	ID() string
	Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry
	Capabilities() protocol.AgentCapabilityFlags
	RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error)
	ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error)
}

// Registry manages built-in, plugin, and custom ACP coding agent providers.
type Registry struct {
	practiceOnly bool
	mu           sync.RWMutex
	providers    map[string]Provider
	order        []string
	provsCache   []Provider
	regGen       uint64
	versionCache map[string]string
	invalid      []string
	// sessions runs provider sessions outside the daemon; nil keeps them in it.
	sessionHost SessionHost
	// shimDir holds the EveryAPI launch shims; shimErr is why there are none.
	shimDir string
	shimErr error
	// ctx bounds background catalog probes; Close cancels it when the registry is replaced or the daemon stops.
	ctx    context.Context
	cancel context.CancelFunc

	snapCacheMu sync.RWMutex
	snapCache   *registrySnapCache
}

type snapBinStamp struct {
	bin     string
	dev     uint64
	ino     uint64
	size    int64
	modNano int64
}

type registrySnapCache struct {
	regGen    uint64
	pathGen   uint64
	verGen    uint64
	updGen    uint64
	catGen    uint64
	fetchedAt string
	bins      []snapBinStamp
	entries   []protocol.ProviderSnapshotEntry
}

// builtinKinds lists the built-in provider adapters in display order.
var builtinKinds = []string{"claude", "codex", "opencode", "cursor", "kimi", "pi", "omp", "gemini", protocol.KajiAgentProviderID}

// IsBuiltinProvider reports whether id names a built-in provider adapter.
func IsBuiltinProvider(id string) bool {
	for _, k := range builtinKinds {
		if k == id {
			return true
		}
	}
	return false
}

// builtinProvider constructs the adapter for a built-in provider kind. home is the daemon's data directory.
func builtinProvider(kind string, conf protocol.ProviderUserConf, home string) Provider {
	switch kind {
	case protocol.KajiAgentProviderID:
		return NewKajiProvider(conf, home)
	case protocol.NSGoBotProviderID:
		return NewNSGoBotProvider(conf)
	case "claude":
		return NewClaudeProvider(conf)
	case "codex":
		return NewCodexProvider(conf)
	case "opencode":
		return NewOpenCodeProvider(conf)
	case "cursor":
		return NewACPProvider(ACPProviderSpec{
			ID:             "cursor",
			Label:          "Cursor Agent",
			Description:    "Cursor CLI coding agent via Agent Client Protocol",
			Command:        "cursor-agent",
			Args:           []string{"acp"},
			DocsURL:        "https://cursor.com",
			InstallCommand: "curl https://cursor.com/install -fsS | bash",
			Models: []protocol.AgentModelDefinition{
				{Provider: "cursor", ID: "auto", Label: "Auto", IsDefault: true, IsSelectable: true},
				{Provider: "cursor", ID: "sonnet-4.6", Label: "Claude Sonnet 4.6", IsSelectable: true},
				{Provider: "cursor", ID: "gpt-5", Label: "GPT-5", IsSelectable: true},
			},
		}, conf)
	case "kimi":
		return NewACPProvider(ACPProviderSpec{
			ID:             "kimi",
			Label:          "Kimi CLI",
			Description:    "Moonshot Kimi coding agent via Agent Client Protocol",
			Command:        "kimi",
			Args:           []string{"acp"},
			DocsURL:        "https://github.com/MoonshotAI/kimi-cli",
			InstallCommand: "uv tool install kimi-cli",
			Models: []protocol.AgentModelDefinition{
				{Provider: "kimi", ID: "kimi-k2-thinking", Label: "Kimi K2 Thinking", IsDefault: true, IsSelectable: true},
				{Provider: "kimi", ID: "kimi-k2", Label: "Kimi K2", IsSelectable: true},
			},
		}, conf)
	case "pi":
		p := NewPiRPCProvider(PiRPCProviderSpec{
			ID:             "pi",
			Label:          "Pi",
			Description:    "Local Pi JSONL-RPC coding agent",
			Command:        "pi",
			Args:           []string{"--mode", "rpc"},
			DocsURL:        "https://pi.dev",
			InstallCommand: "npm install -g @mariozechner/pi-coding-agent",
			SessionDirName: ".pi",
			Models: []protocol.AgentModelDefinition{
				{Provider: "pi", ID: "default", Label: "Pi Default", IsDefault: true, IsSelectable: true},
			},
		}, conf)
		p.sessionDir = optionString(conf.Options, "sessionDir")
		return p
	case "omp":
		p := NewPiRPCProvider(PiRPCProviderSpec{
			ID:             "omp",
			Label:          "Oh My Pi (OMP)",
			Description:    "OMP JSONL-RPC coding agent harness with subagents",
			Command:        "omp",
			Args:           []string{"--mode", "rpc"},
			DocsURL:        "https://github.com/can1357/oh-my-pi",
			InstallCommand: "npm install -g @oh-my-pi/omp",
			SessionDirName: ".omp",
			Extension:      newOMPExtension,
			Models: []protocol.AgentModelDefinition{
				{Provider: "omp", ID: "default", Label: "OMP Default", IsDefault: true, IsSelectable: true},
			},
		}, conf)
		p.sessionDir = optionString(conf.Options, "sessionDir")
		return p
	case "gemini":
		// Gemini CLI speaks ACP with --acp (https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/acp-mode.md).
		return NewACPProvider(ACPProviderSpec{
			ID:             "gemini",
			Label:          "Gemini CLI",
			Description:    "Google Gemini CLI coding agent via Agent Client Protocol",
			Command:        "gemini",
			Args:           []string{"--acp"},
			DocsURL:        "https://github.com/google-gemini/gemini-cli",
			InstallCommand: "npm install -g @google/gemini-cli",
			Models: []protocol.AgentModelDefinition{
				{Provider: "gemini", ID: "gemini-2.5-pro", Label: "Gemini 2.5 Pro", IsDefault: true, IsSelectable: true},
				{Provider: "gemini", ID: "gemini-2.5-flash", Label: "Gemini 2.5 Flash", IsSelectable: true},
			},
		}, conf)
	}
	return nil
}

// derivedProvider builds a fresh adapter for a providers.<id> entry that sets `extends`.
func derivedProvider(id string, conf protocol.ProviderUserConf, home string) (Provider, string, error) {
	kind := strings.TrimSpace(conf.Extends)
	if !ValidProviderID(id) {
		return nil, "", fmt.Errorf("provider id %q must match ^[a-z][a-z0-9-]*$", id)
	}
	if kind == "acp" {
		if len(conf.Command) == 0 || strings.TrimSpace(conf.Command[0]) == "" {
			return nil, "", fmt.Errorf("provider %q extends acp but has no command", id)
		}
		label := conf.Label
		if label == "" {
			label = id
		}
		return NewACPProvider(ACPProviderSpec{
			ID:          id,
			Label:       label,
			Description: "Custom ACP provider (" + strings.Join(conf.Command, " ") + ")",
			Command:     conf.Command[0],
			Args:        append([]string(nil), conf.Command[1:]...),
			Source:      "custom",
		}, conf), kind, nil
	}
	base := builtinProvider(kind, conf, home)
	if base == nil {
		return nil, "", fmt.Errorf("provider %q extends unknown provider %q", id, kind)
	}
	return base, kind, nil
}

// NewPracticeRegistry keeps only the bundled rehearsal provider, including after plugin updates.
func NewPracticeRegistry() *Registry {
	ctx, cancel := context.WithCancel(context.Background())
	mock := NewMockProvider()
	return &Registry{practiceOnly: true, ctx: ctx, cancel: cancel, providers: map[string]Provider{"demo": mock}, order: []string{"demo"}, provsCache: []Provider{mock}, versionCache: make(map[string]string)}
}

// NewRegistry creates the provider registry: built-in providers (Claude, Codex, OpenCode, Cursor, Kimi, Pi, OMP, Gemini, Kaji) with their providers.<id> overrides, legacy custom ACP entries, provider profiles declared with `extends`, and the Demo provider.
func NewRegistry(cfg protocol.DaemonConfig) *Registry {
	return NewRegistryWithSessions(cfg, "", nil)
}

// NewRegistryWithSessions is NewRegistry for the daemon whose data directory is home, with the sessions of the providers that support it running on host.
func NewRegistryWithSessions(cfg protocol.DaemonConfig, home string, host SessionHost) *Registry {
	r := &Registry{
		sessionHost:  host,
		providers:    make(map[string]Provider),
		versionCache: make(map[string]string),
	}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.shimDir, r.shimErr = everyAPIShims(home)
	for _, kind := range builtinKinds {
		conf := cfg.Providers[kind]
		r.Register(r.newProfile(kind, kind, builtinProvider(kind, conf, home), conf))
	}
	for _, e := range everyAPIProfiles {
		// An entry that sets `extends` defines a profile of its own under this id.
		if conf := cfg.Providers[e.id]; conf.Extends == "" {
			r.Register(r.newEveryAPIProfile(e, conf))
		}
	}

	for _, custom := range cfg.CustomACP {
		if custom.ID == "" || custom.Command == "" {
			continue
		}
		conf := cfg.Providers[custom.ID]
		// The settings screen keeps `~` unexpanded because this daemon may run on another host than the app; resolve it against this host's home, as a shell would.
		args := make([]string, len(custom.Args))
		for i, a := range custom.Args {
			args[i] = expandHome(a)
		}
		r.Register(r.newProfile(custom.ID, "acp", NewACPProvider(ACPProviderSpec{
			ID:          custom.ID,
			Label:       custom.Label,
			Description: "Custom ACP provider (" + custom.Command + ")",
			Command:     expandHome(custom.Command),
			Args:        args,
			Env:         custom.Env,
			Source:      "custom",
		}, conf), conf))
	}

	type profileEntry struct {
		id   string
		conf protocol.ProviderUserConf
	}
	var profiles []profileEntry
	for id, conf := range cfg.Providers {
		if conf.Extends == "" || IsBuiltinProvider(id) {
			continue
		}
		if _, exists := r.Get(id); exists {
			continue
		}
		profiles = append(profiles, profileEntry{id: id, conf: conf})
	}
	sort.Slice(profiles, func(i, j int) bool {
		if profiles[i].conf.Order != profiles[j].conf.Order {
			return profiles[i].conf.Order < profiles[j].conf.Order
		}
		return profiles[i].id < profiles[j].id
	})
	for _, entry := range profiles {
		base, kind, err := derivedProvider(entry.id, entry.conf, home)
		if err != nil {
			r.invalid = append(r.invalid, err.Error())
			continue
		}
		r.Register(r.newProfile(entry.id, kind, base, entry.conf))
	}

	// Built-in deterministic Demo/Mock provider for instant exploration & offline testing.
	r.Register(r.newProfile("demo", "demo", NewMockProvider(), cfg.Providers["demo"]))
	return r
}

func (r *Registry) newProfile(id, kind string, base Provider, conf protocol.ProviderUserConf) *profileProvider {
	p := newProfileProvider(id, kind, base, conf)
	p.turns = r.hosted(base)
	p.ctx = r.ctx
	if everyAPINeedsShim(everyAPITool(p.launch.Command)) {
		p.launch.ShimDir, p.launchErr = r.shimDir, r.shimErr
	}
	return p
}

// hosted returns p with its turns running on the registry's session host, or p itself where there is no host or p has to run in the daemon.
func (r *Registry) hosted(p Provider) Provider {
	if r.sessionHost == nil {
		return p
	}
	adapter, ok := adapterOf(p)
	if !ok {
		return p
	}
	return r.sessionHost.Wrap(p, adapter)
}

// helperStopper is implemented by providers that keep helper processes alive beyond a single call (Claude's per-agent sessions). With force every helper stops now; without it helpers still in use stop once released.
type helperStopper interface {
	stopHelpers(force bool)
}

// registryProbeStopTimeout bounds how long Close waits for canceled catalog probes to stop their processes.
const registryProbeStopTimeout = 5 * time.Second

// Close shuts the registry down with the daemon: it cancels background catalog probes, waits for them to stop their processes, and kills every helper process its providers keep, so none outlives the daemon.
func (r *Registry) Close() {
	r.shutdown(true)
}

// Retire stops a registry that a newer one replaced: background probes are canceled and helper processes stop once the turns still running on them finish.
func (r *Registry) Retire() {
	r.shutdown(false)
}

func (r *Registry) shutdown(force bool) {
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.RLock()
	provs := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		provs = append(provs, p)
	}
	r.mu.RUnlock()
	var refreshes []chan struct{}
	for _, p := range provs {
		if pp, ok := p.(*profileProvider); ok {
			if done := pp.pendingRefresh(); done != nil {
				refreshes = append(refreshes, done)
			}
		}
	}
	if force {
		deadline := time.After(registryProbeStopTimeout)
	wait:
		for _, done := range refreshes {
			select {
			case <-done:
			case <-deadline:
				break wait
			}
		}
	}
	for _, p := range provs {
		base := p
		if pp, ok := p.(*profileProvider); ok {
			base = pp.base
		}
		if hs, ok := base.(helperStopper); ok {
			hs.stopHelpers(force)
		}
	}
}

// Sessions returns the host that runs provider sessions outside the daemon, or nil.
func (r *Registry) SessionHost() SessionHost { return r.sessionHost }

// InvalidProfiles lists providers.<id> entries that could not be registered and why.
func (r *Registry) InvalidProfiles() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.invalid...)
}

func (r *Registry) rebuildProvsLocked() {
	provs := make([]Provider, len(r.order))
	for i, id := range r.order {
		provs[i] = r.providers[id]
	}
	r.provsCache = provs
	r.regGen++
}

func (r *Registry) Register(p Provider) {
	if r.practiceOnly {
		return
	}
	if _, ok := p.(*profileProvider); !ok {
		p = r.hosted(p)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id := p.ID()
	if _, exists := r.providers[id]; !exists {
		r.order = append(r.order, id)
	}
	r.providers[id] = p
	r.rebuildProvsLocked()
}

func (r *Registry) Unregister(id string) {
	if r.practiceOnly {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[id]; !exists {
		return
	}
	delete(r.providers, id)
	next := r.order[:0]
	for _, k := range r.order {
		if k != id {
			next = append(next, k)
		}
	}
	r.order = next
	r.rebuildProvsLocked()
}

func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	return p, ok
}

func providerIsSnapshotCacheable(p Provider) bool {
	pp, ok := p.(*profileProvider)
	if !ok {
		return false
	}
	switch pp.base.(type) {
	case *ClaudeProvider, *CodexProvider, *OpenCodeProvider, *ACPProvider, *PiRPCProvider, *KajiProvider, *MockProvider:
		return true
	default:
		return false
	}
}

func snapBinsUnchanged(bins []snapBinStamp) bool {
	for i := range bins {
		b := &bins[i]
		meta := fastStat(b.bin)
		if !meta.exists || meta.dev != b.dev || meta.ino != b.ino || meta.size != b.size || meta.modNano != b.modNano {
			return false
		}
	}
	return true
}

func (r *Registry) Snapshots(ctx context.Context) []protocol.ProviderSnapshotEntry {
	pathGen, endBatch := beginPathLookupBatch()
	defer endBatch()

	r.mu.RLock()
	provs := r.provsCache
	regGen := r.regGen
	if len(provs) != len(r.order) {
		provs = make([]Provider, len(r.order))
		for i, id := range r.order {
			provs[i] = r.providers[id]
		}
	}
	r.mu.RUnlock()

	autoRefresh := autoRefreshEnabled()
	verGen := verCacheGen.Load()
	updGen := updateCacheGen.Load()
	catGen := catalogCacheGen.Load()

	if !autoRefresh {
		r.snapCacheMu.RLock()
		sc := r.snapCache
		r.snapCacheMu.RUnlock()
		if sc != nil &&
			sc.regGen == regGen &&
			sc.pathGen == pathGen &&
			sc.verGen == verGen &&
			sc.updGen == updGen &&
			sc.catGen == catGen &&
			snapBinsUnchanged(sc.bins) {
			out := make([]protocol.ProviderSnapshotEntry, len(sc.entries))
			copy(out, sc.entries)
			if now := nowISO(); now != sc.fetchedAt {
				for i := range out {
					out[i].FetchedAt = now
				}
			}
			return out
		}
	}

	out := make([]protocol.ProviderSnapshotEntry, len(provs))
	cacheable := !autoRefresh
	for i, p := range provs {
		if cacheable && !providerIsSnapshotCacheable(p) {
			cacheable = false
		}
		snap := p.Snapshot(ctx)
		if pp, ok := p.(*profileProvider); ok {
			markSteering(p, &snap)
			decorateWithKind(pp.kind, &snap)
		} else {
			r.decorate(&snap)
		}
		out[i] = snap
	}

	if cacheable {
		var seenBins [16]string
		seenCount := 0
		var bins []snapBinStamp
		for i := range out {
			bin := out[i].BinaryPath
			if bin == "" {
				continue
			}
			dup := false
			for j := 0; j < seenCount; j++ {
				if seenBins[j] == bin {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			if seenCount < len(seenBins) {
				seenBins[seenCount] = bin
				seenCount++
			}
			meta := fastStat(bin)
			if meta.exists {
				bins = append(bins, snapBinStamp{
					bin:     bin,
					dev:     meta.dev,
					ino:     meta.ino,
					size:    meta.size,
					modNano: meta.modNano,
				})
			}
		}
		cached := make([]protocol.ProviderSnapshotEntry, len(out))
		copy(cached, out)
		fetchedAt := ""
		if len(out) > 0 {
			fetchedAt = out[0].FetchedAt
		}
		r.snapCacheMu.Lock()
		r.snapCache = &registrySnapCache{
			regGen:    regGen,
			pathGen:   pathGen,
			verGen:    verGen,
			updGen:    updGen,
			catGen:    catGen,
			fetchedAt: fetchedAt,
			bins:      bins,
			entries:   cached,
		}
		r.snapCacheMu.Unlock()
	}
	return out
}

// InstallProvider executes a provider's advertised install command safely and returns output.
func (r *Registry) InstallProvider(ctx context.Context, providerID string) (string, error) {
	p, ok := r.Get(providerID)
	if !ok {
		return "", fmt.Errorf("unknown provider %q", providerID)
	}
	snap := p.Snapshot(ctx)
	if snap.InstallCommand == "" {
		return "", fmt.Errorf("provider %q has no automated install command", providerID)
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(tctx, "sh", "-c", snap.InstallCommand)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("install %s: %s (%w)", providerID, strings.TrimSpace(string(out)), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Registry) ListAllSessions(ctx context.Context, cwd string) []protocol.ProviderSessionSummary {
	r.mu.RLock()
	provs := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		provs = append(provs, r.providers[id])
	}
	r.mu.RUnlock()

	var out []protocol.ProviderSessionSummary
	for _, p := range provs {
		list, err := p.ListProviderSessions(ctx, cwd)
		if err == nil && len(list) > 0 {
			out = append(out, list...)
		}
	}
	return out
}

type pathDirStamp struct {
	dir     string
	exists  bool
	modNano int64
}

type lookPathEntry struct {
	path string
	ok   bool
}

var (
	pathCacheMu     sync.RWMutex
	pathCacheEnv    string
	pathCacheDirs   []pathDirStamp
	pathCacheByName = make(map[string]lookPathEntry)
	pathBatchDepth  atomic.Int32
	pathCacheGen    atomic.Uint64
	verCacheGen     atomic.Uint64
	updateCacheGen  atomic.Uint64
	catalogCacheGen atomic.Uint64

	batchStampMu    sync.RWMutex
	batchStampMap   = make(map[string]string)
	batchStampDirty atomic.Bool
)

// dirSettleTime is how long a folder must have gone unchanged before its modification time vouches for a cached look at it. File systems stamp changes with a clock that moves in steps of up to some milliseconds, so a second change right after the look can leave the same time.
const dirSettleTime = 100 * time.Millisecond

// settledModNano is modNano, or 0, which matches no folder, when the folder changed too recently to tell the next change by its time.
func settledModNano(modNano int64) int64 {
	if time.Since(time.Unix(0, modNano)) < dirSettleTime {
		return 0
	}
	return modNano
}

func scanPathDirStamps(pathEnv string) []pathDirStamp {
	rawDirs := filepath.SplitList(pathEnv)
	stamps := make([]pathDirStamp, 0, len(rawDirs))
	seen := make(map[string]bool, len(rawDirs))
	for _, d := range rawDirs {
		if d == "" {
			d = "."
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		meta := fastStat(d)
		if meta.exists && meta.isDir {
			stamps = append(stamps, pathDirStamp{dir: d, exists: true, modNano: settledModNano(meta.modNano)})
		} else {
			stamps = append(stamps, pathDirStamp{dir: d, exists: false})
		}
	}
	return stamps
}

func pathDirsUnchanged(dirs []pathDirStamp) bool {
	for _, d := range dirs {
		meta := fastStat(d.dir)
		exists := meta.exists && meta.isDir
		if exists != d.exists {
			return false
		}
		if exists && meta.modNano != d.modNano {
			return false
		}
	}
	return true
}

// validatePathCache ensures pathCacheByName matches the current PATH and every PATH directory's modification time.
func validatePathCache(pathEnv string) uint64 {
	pathCacheMu.RLock()
	sameEnv := pathCacheEnv == pathEnv && pathCacheDirs != nil
	dirs := pathCacheDirs
	gen := pathCacheGen.Load()
	pathCacheMu.RUnlock()

	if sameEnv && pathDirsUnchanged(dirs) {
		return gen
	}
	freshDirs := scanPathDirStamps(pathEnv)
	pathCacheMu.Lock()
	pathCacheEnv = pathEnv
	pathCacheDirs = freshDirs
	clear(pathCacheByName)
	gen = pathCacheGen.Add(1)
	pathCacheMu.Unlock()
	return gen
}

// beginPathLookupBatch validates PATH directory timestamps once for a batch of provider lookups (such as Registry.Snapshots).
func beginPathLookupBatch() (uint64, func()) {
	refreshPath()
	gen := validatePathCache(os.Getenv("PATH"))
	if pathBatchDepth.Add(1) == 1 && batchStampDirty.Swap(false) {
		batchStampMu.Lock()
		clear(batchStampMap)
		batchStampMu.Unlock()
	}
	return gen, func() {
		if pathBatchDepth.Add(-1) == 0 && batchStampDirty.Swap(false) {
			batchStampMu.Lock()
			clear(batchStampMap)
			batchStampMu.Unlock()
		}
	}
}

func lookPathCached(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	if strings.ContainsRune(name, '/') || strings.ContainsRune(name, filepath.Separator) {
		p, err := exec.LookPath(name)
		return p, err == nil
	}
	if pathBatchDepth.Load() == 0 {
		refreshPath()
	}
	pathEnv := os.Getenv("PATH")
	if pathBatchDepth.Load() > 0 {
		pathCacheMu.RLock()
		if pathCacheEnv == pathEnv {
			if e, hit := pathCacheByName[name]; hit {
				pathCacheMu.RUnlock()
				return e.path, e.ok
			}
		}
		pathCacheMu.RUnlock()
	} else {
		validatePathCache(pathEnv)
		pathCacheMu.RLock()
		if pathCacheEnv == pathEnv {
			if e, hit := pathCacheByName[name]; hit {
				pathCacheMu.RUnlock()
				if !e.ok {
					return "", false
				}
				if fi, err := os.Stat(e.path); err == nil && !fi.IsDir() {
					return e.path, true
				}
			} else {
				pathCacheMu.RUnlock()
			}
		} else {
			pathCacheMu.RUnlock()
		}
	}

	p, err := exec.LookPath(name)
	entry := lookPathEntry{path: p, ok: err == nil}
	pathCacheMu.Lock()
	if pathCacheEnv != pathEnv {
		pathCacheEnv = pathEnv
		pathCacheDirs = scanPathDirStamps(pathEnv)
		clear(pathCacheByName)
	}
	pathCacheByName[name] = entry
	pathCacheMu.Unlock()
	return entry.path, entry.ok
}

func lookupBinary(preferred, fallback string) (string, bool) {
	if preferred != "" {
		if path, ok := lookPathCached(preferred); ok {
			return path, true
		}
	}
	if fallback == "" {
		return "", false
	}
	if path, ok := lookPathCached(fallback); ok {
		return path, true
	}
	return "", false
}

type cachedBinaryStamp struct {
	dev     uint64
	ino     uint64
	size    int64
	modNano int64
	stamp   string
}

var (
	verCacheMu     sync.RWMutex
	verCache       = make(map[string]string)
	verProbing     = make(map[string]bool)
	binaryStampMu  sync.RWMutex
	binaryStampMap = make(map[string]cachedBinaryStamp)
)

// binaryStamp identifies the installed file behind bin by its resolved path and modification time, so a version cached under it does not outlive an upgrade made outside Kaji.
func binaryStamp(bin string) string {
	inBatch := pathBatchDepth.Load() > 0
	if inBatch {
		batchStampMu.RLock()
		if s, ok := batchStampMap[bin]; ok {
			batchStampMu.RUnlock()
			return s
		}
		batchStampMu.RUnlock()
	}
	meta := fastStat(bin)
	if !meta.exists {
		return bin
	}
	binaryStampMu.RLock()
	cached, ok := binaryStampMap[bin]
	binaryStampMu.RUnlock()
	if ok && cached.dev == meta.dev && cached.ino == meta.ino && cached.size == meta.size && cached.modNano == meta.modNano {
		if inBatch {
			batchStampMu.Lock()
			batchStampMap[bin] = cached.stamp
			batchStampDirty.Store(true)
			batchStampMu.Unlock()
		}
		return cached.stamp
	}
	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return bin
	}
	st, err := os.Stat(real)
	if err != nil {
		return bin
	}
	stamp := bin + "\x00" + real + "\x00" + st.ModTime().String()
	binaryStampMu.Lock()
	binaryStampMap[bin] = cachedBinaryStamp{
		dev:     meta.dev,
		ino:     meta.ino,
		size:    meta.size,
		modNano: meta.modNano,
		stamp:   stamp,
	}
	binaryStampMu.Unlock()
	if inBatch {
		batchStampMu.Lock()
		batchStampMap[bin] = stamp
		batchStampDirty.Store(true)
		batchStampMu.Unlock()
	}
	return stamp
}

// probeBinaryVersion returns a cached binary version immediately without blocking RPC responses,
// and warms the cache asynchronously in the background on first encounter.
func probeBinaryVersion(_ context.Context, bin string) string {
	if bin == "" {
		return ""
	}
	key := binaryStamp(bin)
	verCacheMu.RLock()
	v, ok := verCache[key]
	probing := verProbing[key]
	verCacheMu.RUnlock()
	if ok {
		return v
	}
	if !probing {
		verCacheMu.Lock()
		if !verProbing[key] {
			verProbing[key] = true
			go func(path string) {
				tctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				ver := ""
				if out, err := versionOutput(exec.CommandContext(tctx, path, "--version")); err == nil {
					line := firstLine(out)
					if len(line) > 48 {
						line = line[:48]
					}
					ver = line
				}
				verCacheMu.Lock()
				verCache[key] = ver
				delete(verProbing, key)
				verCacheGen.Add(1)
				verCacheMu.Unlock()
			}(bin)
		}
		verCacheMu.Unlock()
	}
	return ""
}

var defaultSessionModes = []protocol.SessionMode{
	{ID: "default", Label: "Default", Description: "Ask before running risky tools"},
	{ID: "plan", Label: "Plan", Description: "Read-only exploration and planning"},
	autoMode,
	{ID: "full-access", Label: "Full access", Description: "Auto-approve edits and commands"},
}

func defaultModes() []protocol.SessionMode {
	return defaultSessionModes
}

type cachedISOSecond struct {
	sec int64
	str string
}

var lastISOSecond atomic.Pointer[cachedISOSecond]

func nowISO() string {
	now := time.Now().UTC()
	sec := now.Unix()
	if c := lastISOSecond.Load(); c != nil && c.sec == sec {
		return c.str
	}
	s := now.Format(time.RFC3339)
	lastISOSecond.Store(&cachedISOSecond{sec: sec, str: s})
	return s
}

func appendAttachmentsToPrompt(prompt string, attachments []protocol.SessionAttachment) string {
	if len(attachments) == 0 {
		return prompt
	}
	var b strings.Builder
	b.WriteString(prompt)
	// Forge issues and change requests carry their content inline, and quoted responses and session references are reference blocks, so they render as text instead of file references.
	var files []protocol.SessionAttachment
	for _, a := range attachments {
		if protocol.IsForgeAttachment(a) {
			b.WriteString("\n\n")
			b.WriteString(protocol.RenderForgeAttachment(a))
			continue
		}
		if protocol.IsContextAttachment(a) {
			b.WriteString("\n\n")
			b.WriteString(protocol.RenderContextAttachment(a))
			continue
		}
		files = append(files, a)
	}
	if len(files) == 0 {
		return b.String()
	}
	b.WriteString("\n\n<attachments>\n")
	for _, a := range files {
		name := a.Name
		if name == "" {
			name = a.Path
		}
		fmt.Fprintf(&b, "- %s (%s)", name, a.MimeType)
		// A PR context attachment's Path is a dedupe key, not a file; its text follows in a <context> block.
		if a.Path != "" && a.Type != protocol.AttachmentPRContext {
			fmt.Fprintf(&b, " path=%q", a.Path)
		}
		b.WriteByte('\n')
	}
	b.WriteString("</attachments>")
	for _, a := range attachments {
		// Pull request comments, threads and checks attached from the PR panel carry their text inline.
		if a.Type == protocol.AttachmentPRContext && strings.TrimSpace(a.Data) != "" {
			fmt.Fprintf(&b, "\n\n<context name=%q>\n%s\n</context>", a.Name, strings.TrimSpace(a.Data))
		}
	}
	return b.String()
}
