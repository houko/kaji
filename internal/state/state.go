package state

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/localdaemon"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
	"github.com/yldm/kaji/pkg/relay"
)

// NavSection identifies the active top-level screen.
type NavSection string

const (
	NavWorkspace NavSection = "workspace"
	NavProjects  NavSection = "projects"
	NavSessions  NavSection = "sessions"
	NavSchedules NavSection = "schedules"
	NavPlugins   NavSection = "plugins"
	NavSettings  NavSection = "settings"
)

// PaneKind identifies the type of content inside a workspace tab/pane.
type PaneKind string

const (
	PaneChat     PaneKind = "chat"
	PaneTerminal PaneKind = "terminal"
	PaneEditor   PaneKind = "editor"
	PaneDiff     PaneKind = "diff"
	PaneGit      PaneKind = "git"
	PaneBrowser  PaneKind = "browser"
	PaneScripts  PaneKind = "scripts"
)

// HostEntry describes a configured local or remote Kaji/Paseo daemon host.
type HostEntry struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Token    string `json:"token,omitempty"`
	Color    string `json:"color,omitempty"`
	IsLocal  bool   `json:"isLocal,omitempty"`
	RelayURL string `json:"relayUrl,omitempty"`
	PubKey   string `json:"pubKey,omitempty"`
}

// ReviewDraftComment stores a workspace-scoped inline code review comment on a diff line.
type ReviewDraftComment struct {
	ID   string
	File string
	Line int
	Body string
}

// LiveTerminal holds an attached NSGo terminal.Terminal backed by a daemon TerminalConn.
type LiveTerminal struct {
	Info    protocol.TerminalInfo
	Conn    *client.TerminalConn
	Session *terminal.Terminal
}

// BootOptions configures how AppState initializes (used by both production main and nsgotest).
type BootOptions struct {
	DaemonURL       string // if set, connects directly without spawning an embedded daemon
	AutoStartLocal  bool   // if true on desktop and DaemonURL=="", starts an embedded daemon
	LocalHomeDir    string
	LocalListenAddr string
	SeedDemo        bool
}

// AppState is the central reactive state graph for the entire Kaji NSGo app.
type AppState struct {
	Scope  *core.Scope
	Toasts *ui.Toaster
	opts   BootOptions

	// Preferences (persisted via NSGo Storage)
	AppearancePref *core.Persisted[string] // "system" | "light" | "dark"
	LanguagePref   *core.Persisted[string] // "" | "en" | "zh-Hans" | "ja"
	InterfaceSize  *core.Persisted[int]
	CodeSize       *core.Persisted[int]
	EnterToSend    *core.Persisted[bool]

	// Shell & Navigation
	ActiveNav        *core.Signal[NavSection]
	SidebarOpen      *core.Signal[bool]
	ExplorerOpen     *core.Signal[bool]
	ExplorerTab      *core.Signal[string] // "files" | "changes" | "scripts"
	SidebarFilter    *core.Signal[string]
	SelectedLabelID  *core.Signal[string]
	ShowArchived     *core.Signal[bool]
	CommandOpen      *core.Signal[bool]
	NewWorkspaceOpen *core.Signal[bool]
	AddHostOpen      *core.Signal[bool]
	PairDialogOpen   *core.Signal[bool]
	NewScheduleOpen  *core.Signal[bool]
	ArchiveConfirmWS *core.Signal[*protocol.Workspace]
	SettingsSection  *core.Signal[string]
	SelectedProjID   *core.Signal[string]

	// Host & Connection
	Hosts         *core.Signal[[]HostEntry]
	ActiveHostID  *core.Signal[string]
	ConnStatus    *core.Signal[string] // "connected" | "connecting" | "disconnected" | "error"
	ConnError     *core.Signal[string]
	ServerInfo    *core.Signal[protocol.ServerInfoPayload]
	DaemonConfig  *core.Signal[protocol.DaemonConfig]
	PairingOffer  *core.Signal[*protocol.PairingOffer]
	PairingLink   *core.Signal[string]

	// Core Domain Data (synced from active daemon)
	Projects   *core.Signal[[]protocol.Project]
	Workspaces *core.Signal[[]protocol.Workspace]
	Labels     *core.Signal[[]protocol.WorkspaceLabel]
	Agents     *core.Signal[[]protocol.AgentSnapshot]
	Providers  *core.Signal[[]protocol.ProviderSnapshotEntry]
	Commands   *core.Signal[[]protocol.SlashCommand]
	Schedules  *core.Signal[[]protocol.Schedule]
	Plugins    *core.Signal[[]protocol.PluginManifest]
	Sessions   *core.Signal[[]protocol.ProviderSessionSummary]

	// Active Workspace State
	SelectedWorkspaceID *core.Signal[string]
	SelectedAgentID     *core.Signal[string]
	ActivePane          *core.Signal[PaneKind]
	SplitPane           *core.Signal[PaneKind] // "" when single pane, else right split pane
	ComposerDraft       *core.Signal[string]
	ComposerProvider    *core.Signal[string]
	ComposerModel       *core.Signal[string]
	ComposerMode        *core.Signal[string]
	ComposerThinking    *core.Signal[string]
	VoiceRecording      *core.Signal[bool]

	// Workspace Explorer / Editor / Diff / Git / Browser / Scripts / Terminals
	WorkspaceFiles    *core.Signal[[]protocol.FileEntry]
	OpenFilePath      *core.Signal[string]
	OpenFileLang      *core.Signal[string]
	OpenFileContent   *core.Signal[string]
	OpenFileOriginal  *core.Signal[string]
	CheckoutStatus    *core.Signal[*protocol.CheckoutStatus]
	DiffMode          *core.Signal[protocol.CheckoutDiffMode]
	DiffUnified       *core.Signal[bool]
	DiffFiles         *core.Signal[[]protocol.CheckoutDiffFile]
	SelectedDiffPath  *core.Signal[string]
	ReviewComments    *core.Signal[[]ReviewDraftComment]
	GitCommits        *core.Signal[[]protocol.GitCommit]
	GitBranches       *core.Signal[[]string]
	BrowserURL        *core.Signal[string]
	BrowserMobileMode *core.Signal[bool]
	WorkspaceScripts  *core.Signal[[]protocol.ScriptStatus]
	Terminals         *core.Signal[[]protocol.TerminalInfo]
	ActiveTerminalID  *core.Signal[string]
	ScheduleRuns      *core.Signal[[]protocol.ScheduleRun]

	// Per-agent timelines & live PTY sessions
	mu          sync.Mutex
	timelines   map[string]*core.Signal[[]protocol.TimelineRow]
	liveTerms   map[string]*LiveTerminal
	client      *client.Client
	localDaemon *localdaemon.Handle
}

// NewAppState initializes reactive signals, binds preferences, and starts connection bootstrap.
func NewAppState(cx *core.Scope, opts BootOptions) *AppState {
	s := &AppState{
		Scope:               cx,
		Toasts:              ui.NewToaster(cx),
		opts:                opts,
		AppearancePref:      core.NewPersisted(cx, "kaji.appearance", "system", core.PersistOptions{}),
		LanguagePref:        core.NewPersisted(cx, "kaji.language", "", core.PersistOptions{}),
		InterfaceSize:       core.NewPersisted(cx, "kaji.interfaceSize", 14, core.PersistOptions{}),
		CodeSize:            core.NewPersisted(cx, "kaji.codeSize", 13, core.PersistOptions{}),
		EnterToSend:         core.NewPersisted(cx, "kaji.enterToSend", true, core.PersistOptions{}),
		ActiveNav:           core.NewSignal(cx, NavWorkspace),
		SidebarOpen:         core.NewSignal(cx, true),
		ExplorerOpen:        core.NewSignal(cx, true),
		ExplorerTab:         core.NewSignal(cx, "files"),
		SidebarFilter:       core.NewSignal(cx, ""),
		SelectedLabelID:     core.NewSignal(cx, ""),
		ShowArchived:        core.NewSignal(cx, false),
		CommandOpen:         core.NewSignal(cx, false),
		NewWorkspaceOpen:    core.NewSignal(cx, false),
		AddHostOpen:         core.NewSignal(cx, false),
		PairDialogOpen:      core.NewSignal(cx, false),
		NewScheduleOpen:     core.NewSignal(cx, false),
		ArchiveConfirmWS:    core.NewSignal[*protocol.Workspace](cx, nil),
		SettingsSection:     core.NewSignal(cx, "general"),
		SelectedProjID:      core.NewSignal(cx, ""),
		Hosts:               core.NewSignalFunc(cx, []HostEntry{{ID: "local", Name: "Local", URL: opts.DaemonURL, Color: "indigo", IsLocal: true}}, nil),
		ActiveHostID:        core.NewSignal(cx, "local"),
		ConnStatus:          core.NewSignal(cx, "connecting"),
		ConnError:           core.NewSignal(cx, ""),
		ServerInfo:          core.NewSignal(cx, protocol.ServerInfoPayload{}),
		DaemonConfig:        core.NewSignalFunc(cx, protocol.DaemonConfig{}, nil),
		PairingOffer:        core.NewSignal[*protocol.PairingOffer](cx, nil),
		PairingLink:         core.NewSignal(cx, ""),
		Projects:            core.NewSignalFunc(cx, []protocol.Project(nil), nil),
		Workspaces:          core.NewSignalFunc(cx, []protocol.Workspace(nil), nil),
		Labels:              core.NewSignalFunc(cx, []protocol.WorkspaceLabel(nil), nil),
		Agents:              core.NewSignalFunc(cx, []protocol.AgentSnapshot(nil), nil),
		Providers:           core.NewSignalFunc(cx, []protocol.ProviderSnapshotEntry(nil), nil),
		Commands:            core.NewSignalFunc(cx, []protocol.SlashCommand(nil), nil),
		Schedules:           core.NewSignalFunc(cx, []protocol.Schedule(nil), nil),
		Plugins:             core.NewSignalFunc(cx, []protocol.PluginManifest(nil), nil),
		Sessions:            core.NewSignalFunc(cx, []protocol.ProviderSessionSummary(nil), nil),
		SelectedWorkspaceID: core.NewSignal(cx, ""),
		SelectedAgentID:     core.NewSignal(cx, ""),
		ActivePane:          core.NewSignal(cx, PaneChat),
		SplitPane:           core.NewSignal(cx, PaneKind("")),
		ComposerDraft:       core.NewSignal(cx, ""),
		ComposerProvider:    core.NewSignal(cx, "demo"),
		ComposerModel:       core.NewSignal(cx, ""),
		ComposerMode:        core.NewSignal(cx, "default"),
		ComposerThinking:    core.NewSignal(cx, "medium"),
		VoiceRecording:      core.NewSignal(cx, false),
		WorkspaceFiles:      core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil),
		OpenFilePath:        core.NewSignal(cx, ""),
		OpenFileLang:        core.NewSignal(cx, "plaintext"),
		OpenFileContent:     core.NewSignal(cx, ""),
		OpenFileOriginal:    core.NewSignal(cx, ""),
		CheckoutStatus:      core.NewSignal[*protocol.CheckoutStatus](cx, nil),
		DiffMode:            core.NewSignal(cx, protocol.DiffModeWorkingTree),
		DiffUnified:         core.NewSignal(cx, false),
		DiffFiles:           core.NewSignalFunc(cx, []protocol.CheckoutDiffFile(nil), nil),
		SelectedDiffPath:    core.NewSignal(cx, ""),
		ReviewComments:      core.NewSignalFunc(cx, []ReviewDraftComment(nil), nil),
		GitCommits:          core.NewSignalFunc(cx, []protocol.GitCommit(nil), nil),
		GitBranches:         core.NewSignalFunc(cx, []string(nil), nil),
		BrowserURL:          core.NewSignal(cx, "https://paseo.sh"),
		BrowserMobileMode:   core.NewSignal(cx, false),
		WorkspaceScripts:    core.NewSignalFunc(cx, []protocol.ScriptStatus(nil), nil),
		Terminals:           core.NewSignalFunc(cx, []protocol.TerminalInfo(nil), nil),
		ActiveTerminalID:    core.NewSignal(cx, ""),
		ScheduleRuns:        core.NewSignalFunc(cx, []protocol.ScheduleRun(nil), nil),
		timelines:           make(map[string]*core.Signal[[]protocol.TimelineRow]),
		liveTerms:           make(map[string]*LiveTerminal),
	}

	cx.Cleanup(func() {
		s.shutdown()
	})

	go s.bootstrap()
	return s
}

func (s *AppState) shutdown() {
	s.mu.Lock()
	cl := s.client
	ld := s.localDaemon
	terms := make([]*LiveTerminal, 0, len(s.liveTerms))
	for _, lt := range s.liveTerms {
		terms = append(terms, lt)
	}
	s.liveTerms = make(map[string]*LiveTerminal)
	s.client = nil
	s.localDaemon = nil
	s.mu.Unlock()

	for _, lt := range terms {
		if lt.Session != nil {
			_ = lt.Session.Close()
		}
		if lt.Conn != nil {
			_ = lt.Conn.Close()
		}
	}
	if cl != nil {
		_ = cl.Close()
	}
	if ld != nil {
		ld.Close()
	}
}

func (s *AppState) bootstrap() {
	url := s.opts.DaemonURL
	if url == "" && s.opts.AutoStartLocal && localdaemon.Supported() {
		// First try connecting to an existing daemon on 127.0.0.1:6767 unless a custom listen addr was forced.
		if s.opts.LocalListenAddr == "" {
			probe := client.New(client.Options{URL: "ws://127.0.0.1:6767/ws"}, client.EventHandlers{})
			pctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			err := probe.Connect(pctx)
			cancel()
			if err == nil {
				_ = probe.Close()
				url = "ws://127.0.0.1:6767/ws"
			}
		}
		if url == "" {
			listen := s.opts.LocalListenAddr
			if listen == "" {
				listen = "127.0.0.1:6767"
			}
			ld, err := localdaemon.Start(s.opts.LocalHomeDir, listen)
			if err != nil {
				// Fallback to ephemeral port if 6767 is taken by another service.
				ld, err = localdaemon.Start(s.opts.LocalHomeDir, "127.0.0.1:0")
			}
			if err == nil {
				s.mu.Lock()
				s.localDaemon = ld
				s.mu.Unlock()
				url = ld.WSURL()
			} else {
				s.Scope.Post(func() {
					s.ConnStatus.Set("error")
					s.ConnError.Set(err.Error())
				})
				return
			}
		}
	}
	if url == "" {
		url = "ws://127.0.0.1:6767/ws"
	}
	s.Scope.Post(func() {
		hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
		if len(hosts) > 0 && hosts[0].ID == "local" {
			hosts[0].URL = url
			s.Hosts.Set(hosts)
		}
	})
	s.ConnectHost(HostEntry{ID: "local", Name: "Local", URL: url, IsLocal: true})
}

func (s *AppState) Client() *client.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// WaitClient waits up to timeout for an active daemon client connection (used by goroutine actions invoked during startup).
func (s *AppState) WaitClient(timeout time.Duration) *client.Client {
	deadline := time.Now().Add(timeout)
	for {
		if cl := s.Client(); cl != nil {
			return cl
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ConnectHost connects to the given daemon host and hydrates initial state.
func (s *AppState) ConnectHost(host HostEntry) {
	s.Scope.Post(func() {
		s.ActiveHostID.Set(host.ID)
		s.ConnStatus.Set("connecting")
		s.ConnError.Set("")
	})

	s.mu.Lock()
	old := s.client
	s.client = nil
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	cl := client.New(client.Options{
		URL:        host.URL,
		ClientType: protocol.ClientDesktop,
		AuthToken:  host.Token,
	}, client.EventHandlers{
		OnServerInfo: func(info protocol.ServerInfoPayload) {
			s.Scope.Post(func() { s.ServerInfo.Set(info) })
		},
		OnProjectUpdate: func(p protocol.Project) {
			s.Scope.Post(func() { s.upsertProject(p) })
		},
		OnWorkspaceUpdate: func(w protocol.Workspace) {
			s.Scope.Post(func() { s.upsertWorkspace(w) })
		},
		OnLabelUpdate: func(l protocol.WorkspaceLabel) {
			s.Scope.Post(func() { s.upsertLabel(l) })
		},
		OnAgentUpdate: func(a protocol.AgentSnapshot) {
			s.Scope.Post(func() { s.upsertAgent(a) })
		},
		OnAgentDeleted: func(id string) {
			s.Scope.Post(func() { s.removeAgent(id) })
		},
		OnStreamEvent: func(ev protocol.AgentStreamEvent) {
			s.Scope.Post(func() { s.applyStreamEvent(ev) })
		},
		OnTerminalUpdate: func(ti protocol.TerminalInfo) {
			s.Scope.Post(func() { s.upsertTerminal(ti) })
		},
		OnScriptUpdate: func(st protocol.ScriptStatus) {
			s.Scope.Post(func() { s.upsertScript(st) })
		},
		OnScheduleUpdate: func(sc protocol.Schedule) {
			s.Scope.Post(func() { s.upsertSchedule(sc) })
		},
		OnDisconnect: func(err error) {
			s.Scope.Post(func() {
				s.ConnStatus.Set("disconnected")
				if err != nil {
					s.ConnError.Set(err.Error())
				}
			})
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := cl.Connect(ctx)
	cancel()
	if err != nil {
		s.Scope.Post(func() {
			s.ConnStatus.Set("error")
			s.ConnError.Set(err.Error())
		})
		return
	}

	s.mu.Lock()
	s.client = cl
	s.mu.Unlock()

	s.Scope.Post(func() {
		s.ConnStatus.Set("connected")
		s.ConnError.Set("")
	})
	s.RefreshAll()
}

// RefreshAll fetches directory, agents, providers, commands, schedules, plugins, and config from the connected daemon.
func (s *AppState) RefreshAll() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		projects, _ := cl.ListProjects(ctx)
		workspaces, _ := cl.ListWorkspaces(ctx, true)
		labels, _ := cl.ListLabels(ctx)
		agents, _ := cl.ListAgents(ctx, "", false)
		provs, _ := cl.ListProviders(ctx)
		cmds, _ := cl.ListCommands(ctx)
		scheds, _ := cl.ListSchedules(ctx)
		plugs, _ := cl.ListPlugins(ctx)
		sessions, _ := cl.ListProviderSessions(ctx, "")
		cfg, _ := cl.GetDaemonConfig(ctx)
		offer, offerErr := cl.GetPairingOffer(ctx)
		var pairLink string
		var offerPtr *protocol.PairingOffer
		if offerErr == nil {
			o := offer
			offerPtr = &o
			pairLink, _ = relay.EncodePairingURL(offer)
		}

		s.Scope.Post(func() {
			s.Scope.Batch(func() {
				s.Projects.Set(projects)
				s.Workspaces.Set(workspaces)
				s.Labels.Set(labels)
				s.Agents.Set(agents)
				s.Providers.Set(provs)
				s.Commands.Set(cmds)
				s.Schedules.Set(scheds)
				s.Plugins.Set(plugs)
				s.Sessions.Set(sessions)
				s.DaemonConfig.Set(cfg)
				s.PairingOffer.Set(offerPtr)
				s.PairingLink.Set(pairLink)

				// Auto-select first active workspace if none selected yet.
				if s.SelectedWorkspaceID.GetUntracked() == "" {
					for _, w := range workspaces {
						if !w.Archived {
							s.SelectWorkspace(w.ID)
							break
						}
					}
				}
			})
		})
	}()
}

// TimelineSignal returns (creating if needed) the reactive timeline slice for an agent.
func (s *AppState) TimelineSignal(agentID string) *core.Signal[[]protocol.TimelineRow] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sig, ok := s.timelines[agentID]; ok {
		return sig
	}
	sig := core.NewSignalFunc(s.Scope, []protocol.TimelineRow(nil), nil)
	s.timelines[agentID] = sig
	return sig
}

// SelectedWorkspace returns the currently selected workspace (tracked).
func (s *AppState) SelectedWorkspace() *protocol.Workspace {
	id := s.SelectedWorkspaceID.Get()
	if id == "" {
		return nil
	}
	for _, w := range s.Workspaces.Get() {
		if w.ID == id {
			cp := w
			return &cp
		}
	}
	return nil
}

// SelectedAgent returns the currently selected agent (tracked).
func (s *AppState) SelectedAgent() *protocol.AgentSnapshot {
	id := s.SelectedAgentID.Get()
	if id == "" {
		return nil
	}
	for _, a := range s.Agents.Get() {
		if a.ID == id {
			cp := a
			return &cp
		}
	}
	return nil
}

// SelectWorkspace switches active workspace and loads its agents, files, git status/diff, commits, scripts, and terminals.
func (s *AppState) SelectWorkspace(wsID string) {
	s.SelectedWorkspaceID.Set(wsID)
	s.ActiveNav.Set(NavWorkspace)

	var ws *protocol.Workspace
	for _, w := range s.Workspaces.GetUntracked() {
		if w.ID == wsID {
			cp := w
			ws = &cp
			break
		}
	}
	if ws == nil {
		return
	}

	// Pick an agent in this workspace if available.
	var foundAgent string
	for _, a := range s.Agents.GetUntracked() {
		if a.WorkspaceID == wsID && !a.Archived {
			foundAgent = a.ID
			break
		}
	}
	s.SelectedAgentID.Set(foundAgent)
	if foundAgent != "" {
		s.LoadTimeline(foundAgent)
	}
	s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
}

// SelectAgent switches to a specific agent and fetches its authoritative timeline.
func (s *AppState) SelectAgent(agentID string) {
	s.SelectedAgentID.Set(agentID)
	if agentID != "" {
		for _, a := range s.Agents.GetUntracked() {
			if a.ID == agentID {
				s.ComposerProvider.Set(a.Provider)
				if a.Model != "" {
					s.ComposerModel.Set(a.Model)
				}
				if a.Mode != "" {
					s.ComposerMode.Set(a.Mode)
				}
				break
			}
		}
		s.LoadTimeline(agentID)
	}
}

func (s *AppState) LoadTimeline(agentID string) {
	cl := s.Client()
	if cl == nil || agentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: agentID, Limit: 200})
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			s.TimelineSignal(agentID).Set(resp.Rows)
		})
	}()
}

// RefreshWorkspaceSurface reloads files, git status, diff, commits, branches, scripts, and terminals for cwd.
func (s *AppState) RefreshWorkspaceSurface(wsID, cwd, baseBranch string) {
	cl := s.Client()
	if cl == nil || cwd == "" {
		return
	}
	mode := s.DiffMode.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		files, _ := cl.ListFiles(ctx, cwd, "")
		st, stErr := cl.CheckoutStatus(ctx, cwd, baseBranch)
		diffResp, _ := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: cwd, Mode: mode, BaseRef: baseBranch})
		commits, _ := cl.CheckoutCommits(ctx, cwd, 50)
		branches, _ := cl.CheckoutBranches(ctx, cwd)
		scriptList, _ := cl.ListScripts(ctx, wsID, cwd)
		terms, _ := cl.ListTerminals(ctx, wsID)

		s.Scope.Post(func() {
			if s.SelectedWorkspaceID.GetUntracked() != wsID {
				return
			}
			s.WorkspaceFiles.Set(files)
			if stErr == nil {
				cp := st
				s.CheckoutStatus.Set(&cp)
			}
			s.DiffFiles.Set(diffResp.Files)
			if len(diffResp.Files) > 0 && s.SelectedDiffPath.GetUntracked() == "" {
				s.SelectedDiffPath.Set(diffResp.Files[0].Path)
			}
			s.GitCommits.Set(commits)
			s.GitBranches.Set(branches)
			s.WorkspaceScripts.Set(scriptList)
			s.Terminals.Set(terms)
			if len(terms) > 0 && s.ActiveTerminalID.GetUntracked() == "" {
				s.ActiveTerminalID.Set(terms[0].ID)
			}
		})
	}()
}

// SendPrompt sends the current composer draft (or creates a new agent if none is selected).
func (s *AppState) SendPrompt(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError("Not connected to a daemon")
		return
	}

	// Built-in client slash commands
	if strings.HasPrefix(text, "/") {
		if s.handleSlashCommand(text) {
			s.ComposerDraft.Set("")
			return
		}
	}

	wsID := s.SelectedWorkspaceID.GetUntracked()
	agentID := s.SelectedAgentID.GetUntracked()
	provider := s.ComposerProvider.GetUntracked()
	model := s.ComposerModel.GetUntracked()
	mode := s.ComposerMode.GetUntracked()
	thinking := s.ComposerThinking.GetUntracked()
	s.ComposerDraft.Set("")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if agentID == "" {
			ag, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{
				WorkspaceID: wsID,
				Config: protocol.AgentConfig{
					Provider:       provider,
					Model:          model,
					Mode:           mode,
					ThinkingOption: thinking,
				},
				Prompt: text,
			})
			if err != nil {
				s.Scope.Post(func() { s.NotifyError(err.Error()) })
				return
			}
			s.Scope.Post(func() {
				s.upsertAgent(ag)
				s.SelectAgent(ag.ID)
			})
			return
		}
		ag, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{
			AgentID: agentID,
			Text:    text,
		})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() { s.upsertAgent(ag) })
	}()
}

func (s *AppState) handleSlashCommand(text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "/mode":
		if len(fields) >= 2 {
			mode := fields[1]
			s.ComposerMode.Set(mode)
			if agID := s.SelectedAgentID.GetUntracked(); agID != "" {
				s.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: agID, Mode: mode})
			}
			s.NotifyInfo("Mode set to " + mode)
			return true
		}
	case "/handoff":
		if len(fields) >= 2 {
			target := fields[1]
			s.ComposerProvider.Set(target)
			if agID := s.SelectedAgentID.GetUntracked(); agID != "" {
				s.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: agID, Provider: target})
			}
			s.NotifyInfo("Handed off to " + target)
			return true
		}
	case "/fork":
		if agID := s.SelectedAgentID.GetUntracked(); agID != "" {
			s.ForkAgent(agID, 0)
			return true
		}
	case "/clear":
		s.SelectedAgentID.Set("")
		s.NotifyInfo("Started fresh conversation")
		return true
	}
	return false
}

func (s *AppState) StopActiveAgent() {
	cl := s.Client()
	agID := s.SelectedAgentID.GetUntracked()
	if cl == nil || agID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = cl.AbortAgent(ctx, agID)
	}()
}

func (s *AppState) UpdateActiveAgent(req protocol.UpdateAgentRequest) {
	cl := s.Client()
	if cl == nil || req.AgentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.UpdateAgent(ctx, req)
		if err == nil {
			s.Scope.Post(func() { s.upsertAgent(ag) })
		}
	}()
}

func (s *AppState) ResolvePermission(agentID, permID string, dec protocol.PermissionDecision) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.ResolvePermission(ctx, protocol.PermissionResponseRequest{
			AgentID:      agentID,
			PermissionID: permID,
			Decision:     dec,
		}); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

func (s *AppState) RewindAgent(agentID string, toSeq int64) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.RewindAgent(ctx, protocol.RewindAgentRequest{AgentID: agentID, ToSequence: toSeq}); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.LoadTimeline(agentID)
	}()
}

func (s *AppState) ForkAgent(agentID string, atSeq int64) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		forked, err := cl.ForkAgent(ctx, protocol.ForkAgentRequest{AgentID: agentID, AtSequence: atSeq})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.upsertAgent(forked)
			s.SelectAgent(forked.ID)
			s.NotifyInfo("Forked agent: " + forked.Title)
		})
	}()
}

// CreateDemoWorkspace creates a sample directory with real Go code & launches a demo workspace+agent.
func (s *AppState) CreateDemoWorkspace() {
	go func() {
		cl := s.WaitClient(5 * time.Second)
		if cl == nil {
			s.Scope.Post(func() { s.NotifyError("Daemon not connected yet") })
			return
		}
		dir := filepath.Join(os.TempDir(), "kaji-demo-"+uuid.NewString()[:6])
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"Hello from Kaji!\")\n}\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/kaji-demo\n\ngo 1.27\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Kaji Demo Workspace\n\nExplore chat streaming, split panes, terminal, editor, diff review, and Git graph.\n"), 0o644)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			Cwd:           dir,
			Title:         "kaji-demo",
			InitialAgent:  &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"},
			InitialPrompt: "Inspect the demo workspace and summarize the files.",
		})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.upsertWorkspace(resp.Workspace)
			if resp.Agent != nil {
				s.upsertAgent(*resp.Agent)
			}
			s.SelectWorkspace(resp.Workspace.ID)
			if resp.Agent != nil {
				s.SelectAgent(resp.Agent.ID)
			}
		})
		s.RefreshAll()
	}()
}

// CreateWorkspace creates a new workspace (optionally worktree) and selects it.
func (s *AppState) CreateWorkspace(req protocol.CreateWorkspaceRequest) {
	go func() {
		cl := s.WaitClient(5 * time.Second)
		if cl == nil {
			s.Scope.Post(func() { s.NotifyError("Not connected to daemon") })
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.CreateWorkspace(ctx, req)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.upsertWorkspace(resp.Workspace)
			if resp.Agent != nil {
				s.upsertAgent(*resp.Agent)
			}
			s.NewWorkspaceOpen.Set(false)
			s.SelectWorkspace(resp.Workspace.ID)
			if resp.Agent != nil {
				s.SelectAgent(resp.Agent.ID)
			}
		})
		s.RefreshAll()
	}()
}

// OpenFile loads a workspace file into the Editor pane.
func (s *AppState) OpenFile(relPath string) {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil || relPath == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.ReadFile(ctx, ws.Cwd, relPath)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.OpenFilePath.Set(res.Path)
			s.OpenFileLang.Set(res.Language)
			s.OpenFileContent.Set(res.Content)
			s.OpenFileOriginal.Set(res.Content)
			if s.ActivePane.GetUntracked() != PaneEditor && s.SplitPane.GetUntracked() != PaneEditor {
				s.ActivePane.Set(PaneEditor)
			}
		})
	}()
}

// SaveOpenFile writes the currently open editor file back to the daemon.
func (s *AppState) SaveOpenFile() {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	rel := s.OpenFilePath.GetUntracked()
	content := s.OpenFileContent.GetUntracked()
	if cl == nil || ws == nil || rel == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.WriteFile(ctx, ws.Cwd, rel, content); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.OpenFileOriginal.Set(content)
			s.NotifyInfo("Saved " + rel)
		})
		s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	}()
}

// CreateAndAttachTerminal spawns a PTY terminal on the daemon and opens a live NSGo terminal.Session over it.
func (s *AppState) CreateAndAttachTerminal() {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{
			WorkspaceID: ws.ID,
			Cwd:         ws.Cwd,
			Title:       fmt.Sprintf("Shell %d", len(s.Terminals.GetUntracked())+1),
			Rows:        24,
			Cols:        80,
		})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.AttachTerminal(info)
	}()
}

// AttachTerminal connects an NSGo base/terminal.Session to a daemon terminal slot via TerminalConn.
func (s *AppState) AttachTerminal(info protocol.TerminalInfo) {
	cl := s.Client()
	if cl == nil {
		return
	}
	s.mu.Lock()
	if _, exists := s.liveTerms[info.ID]; exists {
		s.mu.Unlock()
		s.Scope.Post(func() { s.ActiveTerminalID.Set(info.ID) })
		return
	}
	s.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tc, err := cl.OpenTerminalConn(ctx, info.ID)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		sess, err := terminal.New(terminal.Options{
			Conn:        tc,
			CursorBlink: true,
		})
		if err != nil {
			_ = tc.Close()
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.mu.Lock()
		s.liveTerms[info.ID] = &LiveTerminal{Info: info, Conn: tc, Session: sess}
		s.mu.Unlock()
		s.Scope.Post(func() {
			s.upsertTerminal(info)
			s.ActiveTerminalID.Set(info.ID)
		})
	}()
}

func (s *AppState) LiveTerminal(id string) *LiveTerminal {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liveTerms[id]
}

// AddHostFromPairing parses a kaji://pair link or direct ws:// URL and connects.
func (s *AppState) AddHostFromPairing(input, customName string) error {
	input = strings.TrimSpace(input)
	if input == "" {
		return fmt.Errorf("enter a pairing link or WebSocket URL")
	}
	var host HostEntry
	if strings.HasPrefix(input, "ws://") || strings.HasPrefix(input, "wss://") {
		name := customName
		if name == "" {
			name = input
		}
		host = HostEntry{
			ID:    "host-" + uuid.NewString()[:8],
			Name:  name,
			URL:   input,
			Color: "sky",
		}
	} else {
		offer, err := relay.DecodePairingURL(input)
		if err != nil {
			return err
		}
		name := customName
		if name == "" {
			name = offer.Hostname
			if name == "" {
				name = offer.ServerID
			}
		}
		url := offer.DirectURL
		if url == "" {
			url = offer.RelayURL
		}
		host = HostEntry{
			ID:       offer.ServerID,
			Name:     name,
			URL:      url,
			Token:    offer.AuthToken,
			Color:    "emerald",
			RelayURL: offer.RelayURL,
			PubKey:   offer.DaemonPublicKey,
		}
	}
	hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
	hosts = append(hosts, host)
	s.Hosts.Set(hosts)
	go s.ConnectHost(host)
	return nil
}

// --- Toast helpers ---

func (s *AppState) NotifyInfo(msg string) {
	s.Toasts.Show(ui.ToastContent{Title: msg})
}

func (s *AppState) NotifyError(msg string) {
	s.Toasts.Show(ui.ToastContent{Title: msg, Type: ui.ToastError})
}

// --- Internal state updaters (called on engine goroutine) ---

func (s *AppState) upsertProject(p protocol.Project) {
	list := append([]protocol.Project(nil), s.Projects.GetUntracked()...)
	for i := range list {
		if list[i].ID == p.ID {
			list[i] = p
			s.Projects.Set(list)
			return
		}
	}
	list = append(list, p)
	s.Projects.Set(list)
}

func (s *AppState) upsertWorkspace(w protocol.Workspace) {
	list := append([]protocol.Workspace(nil), s.Workspaces.GetUntracked()...)
	for i := range list {
		if list[i].ID == w.ID {
			list[i] = w
			s.Workspaces.Set(list)
			return
		}
	}
	list = append([]protocol.Workspace{w}, list...)
	s.Workspaces.Set(list)
}

func (s *AppState) upsertLabel(l protocol.WorkspaceLabel) {
	list := append([]protocol.WorkspaceLabel(nil), s.Labels.GetUntracked()...)
	for i := range list {
		if list[i].ID == l.ID {
			list[i] = l
			s.Labels.Set(list)
			return
		}
	}
	list = append(list, l)
	s.Labels.Set(list)
}

func (s *AppState) upsertAgent(a protocol.AgentSnapshot) {
	list := append([]protocol.AgentSnapshot(nil), s.Agents.GetUntracked()...)
	for i := range list {
		if list[i].ID == a.ID {
			list[i] = a
			s.Agents.Set(list)
			return
		}
	}
	list = append([]protocol.AgentSnapshot{a}, list...)
	s.Agents.Set(list)
}

func (s *AppState) removeAgent(id string) {
	list := s.Agents.GetUntracked()
	next := make([]protocol.AgentSnapshot, 0, len(list))
	for _, a := range list {
		if a.ID != id {
			next = append(next, a)
		}
	}
	s.Agents.Set(next)
	if s.SelectedAgentID.GetUntracked() == id {
		s.SelectedAgentID.Set("")
	}
}

func (s *AppState) applyStreamEvent(ev protocol.AgentStreamEvent) {
	if ev.Row != nil {
		sig := s.TimelineSignal(ev.AgentID)
		rows := append([]protocol.TimelineRow(nil), sig.GetUntracked()...)
		replaced := false
		for i := range rows {
			if rows[i].Sequence == ev.Row.Sequence {
				rows[i] = *ev.Row
				replaced = true
				break
			}
		}
		if !replaced {
			rows = append(rows, *ev.Row)
		}
		sig.Set(rows)
	}
	if ev.Type == protocol.StreamTurnCompleted {
		if ws := s.SelectedWorkspace(); ws != nil {
			s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}
	}
}

func (s *AppState) upsertTerminal(ti protocol.TerminalInfo) {
	list := append([]protocol.TerminalInfo(nil), s.Terminals.GetUntracked()...)
	for i := range list {
		if list[i].ID == ti.ID {
			list[i] = ti
			s.Terminals.Set(list)
			return
		}
	}
	list = append(list, ti)
	s.Terminals.Set(list)
}

func (s *AppState) upsertScript(st protocol.ScriptStatus) {
	list := append([]protocol.ScriptStatus(nil), s.WorkspaceScripts.GetUntracked()...)
	for i := range list {
		if list[i].ScriptID == st.ScriptID {
			list[i] = st
			s.WorkspaceScripts.Set(list)
			return
		}
	}
	list = append(list, st)
	s.WorkspaceScripts.Set(list)
}

func (s *AppState) upsertSchedule(sc protocol.Schedule) {
	list := append([]protocol.Schedule(nil), s.Schedules.GetUntracked()...)
	for i := range list {
		if list[i].ID == sc.ID {
			list[i] = sc
			s.Schedules.Set(list)
			return
		}
	}
	list = append([]protocol.Schedule{sc}, list...)
	s.Schedules.Set(list)
}
