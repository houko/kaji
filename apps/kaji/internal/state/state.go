package state

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/apps/kaji/internal/errtrack"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/office"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// NavSection identifies the active top-level screen.
type NavSection string

const (
	// NavHome is the default landing: the dispatch bar over the triage list of what needs the user.
	NavHome      NavSection = "home"
	NavWorkspace NavSection = "workspace"
	NavFleet     NavSection = "fleet"
	NavStudio    NavSection = "studio"
	// NavBots is the former Bots screen, kept as an alias that reads as NavHome (Canonical).
	NavBots NavSection = "bots"
	// NavBotHub shows the Orca Bots workspace or Bot Group screen.
	NavBotHub   NavSection = "bot_hub"
	NavProjects NavSection = "projects"
	// NavAutomations holds the schedules and the workflows, on the tab AutomationsTab names.
	NavAutomations NavSection = "automations"
	// NavSessions, NavSchedules, NavWorkflows, NavUsage and NavPlugins are former destinations, kept as aliases a saved destination is read through (MigrateActiveNav).
	NavSessions  NavSection = "sessions"
	NavSchedules NavSection = "schedules"
	NavWorkflows NavSection = "workflows"
	NavUsage     NavSection = "usage"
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
	PaneDesign   PaneKind = "design"
	// PaneRepository shows the whole repository: history, line staging, blame, conflicts, interactive rebase and bisect. Only desktop windows have it (RepositoryPaneAvailable).
	PaneRepository PaneKind = "repository"
	// PaneDeploy plans and makes deploys of the workspace and shows what runs (DeployPaneAvailable, see deploy.go).
	PaneDeploy PaneKind = "deploy"
	// PaneCanvas shows the picture a swarm paints, live (see canvas.go).
	PaneCanvas PaneKind = "canvas"
	// PaneSideChat shows the side chat SideChatID names, only ever as the split pane (a sheet on compact windows).
	PaneSideChat PaneKind = "side_chat"
	// PaneSessionChat shows the session SplitSessionID names with its own composer, only ever as the split pane (see session_split.go).
	PaneSessionChat PaneKind = "session_chat"
)

// HostEntry describes a configured local or remote Kaji/Paseo daemon host.
type HostEntry struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Token         string `json:"-"`
	HasCredential bool   `json:"hasCredential,omitempty"`
	Color         string `json:"color,omitempty"`
	IsLocal       bool   `json:"isLocal,omitempty"`
	PubKey        string `json:"pubKey,omitempty"`
	// SSH transport (Transport == HostTransportSSH): the daemon on SSHTarget is reached with `ssh -W` through a loopback proxy.
	Transport  string `json:"transport,omitempty"`
	SSHTarget  string `json:"sshTarget,omitempty"`
	SSHPort    int    `json:"sshPort,omitempty"`
	DaemonPort int    `json:"daemonPort,omitempty"`
	// TunnelPassword is the password of the AnyTLS server (Transport == HostTransportAnyTLS). The keychain keeps it like Token; URL is the anytls:// URI without it.
	TunnelPassword string `json:"-"`
}

// OpenFileTab tracks one open file inside the multi-tab code editor.
type OpenFileTab struct {
	Path     string
	Size     int64
	Language string
	Content  string
	Original string
	// On-disk observation: the revision the buffer was loaded from or last saved as, the daemon subscription pushing changes, and whether the file has since changed or vanished on disk.
	Revision       string
	Kind           string // text | image | binary
	Binary         bool
	Data           []byte // image and Office tabs: the file's bytes, nil until they are loaded
	DataError      string // why Data could not be loaded
	SubscriptionID string
	DiskState      string // "" | DiskChanged | DiskDeleted
	DiskRevision   string // revision found on disk while DiskState is DiskChanged
	// OfflineAt is when the copy the tab shows was fetched, set while the host is unreachable and the tab shows the viewed-file cache's copy.
	OfflineAt time.Time
}

func (t OpenFileTab) Dirty() bool { return t.Content != t.Original }

// Office reports whether the tab shows an Office document. Its Content is then not the file's text but the edits made since Data was loaded (office.Edits), so that unsaved changes, Revert and conflicts work as they do for text.
func (t OpenFileTab) Office() bool { return t.Binary && office.KindOf(t.Path) != "" }

// LiveTerminal holds an attached NSGo terminal.Terminal backed by a daemon TerminalConn.
type LiveTerminal struct {
	Info    protocol.TerminalInfo
	Conn    *client.TerminalConn
	Session *terminal.Terminal

	searchMu sync.Mutex
	onSearch func(terminal.SearchStatus)
}

// BootOptions configures how AppState initializes (used by both production main and nsgotest).
type BootOptions struct {
	BackendKey        updatekey.PublicKey
	LaunchStudio      bool
	LocalRevision     string
	LaunchSession     *SessionDeepLink
	DaemonURL         string // if set, connects directly without spawning an embedded daemon
	AutoStartLocal    bool   // if true on desktop and DaemonURL=="", starts an embedded daemon
	LocalHomeDir      string
	LocalListenAddr   string
	SeedDemo          bool
	InitialAppearance string           // optional override: "light" | "dark"
	SkipFirstRun      bool             // never open onboarding or the what's-new sheet (tests and secondary windows)
	Tailnet           *tailnet.Node    // a secondary window shares the first window's node: two nodes cannot run on one saved identity
	CacheViewedFiles  bool             // keep viewed files for offline reading on a desktop build too; phones always do
	Cloudflare        *CloudflareLogin // a secondary window shares the first window's, so signing out in one signs out in all
	CloudflareHTTP    *http.Client     // sends the requests to Cloudflare, for tests that answer them in the process
	Host              *HostEntry       // the host to connect to first, when that is not this computer: a secondary window opens on the first window's
}

// AppState is the central reactive state graph for the entire Kaji NSGo app.
type AppState struct {
	StudioScheduleDraft *protocol.Schedule
	StudioScheduleHost  string
	LocalUpdate         *LocalUpdate
	Scope               *core.Scope
	Toasts              *ui.Toaster
	opts                BootOptions
	Tailnet             *tailnet.Node
	lastHost            *core.Persisted[string] // the paired computer a phone connects to when it starts

	// Lifecycle controls the local daemon process, its logs and the CLI install.
	Lifecycle *DaemonLifecycle

	// Preferences (persisted via NSGo Storage)
	DockIcon *core.Persisted[string]
	// PetPref shows the desktop pet, PetCharacter is who it is, and PetPlace where the user dragged it on the screen; PetHidden puts it away until the app starts again or the setting is turned on.
	PetPref        *core.Persisted[bool]
	PetCharacter   *core.Persisted[string]
	PetPlace       *core.Persisted[PetPlace]
	PetHidden      *core.Signal[bool]
	AppearancePref *core.Persisted[string] // "system" | "light" | "dark"
	PluginTheme    *core.Persisted[string] // "" | "<pluginId>/<themeId>"
	LanguagePref   *core.Persisted[string] // "" | "en" | "zh-Hans" | "ja"
	// TranslateReplies translates the reply that ends a turn of an open conversation into the language of the app without a press.
	TranslateReplies *core.Persisted[bool]
	// InterfaceSize is the text size of the interface in points, DefaultInterfaceSize for texts as they are written, and CodeSize that of the file editor, terminals and a computer's diffs, whatever the interface size (CodeFontSize).
	InterfaceSize *core.Persisted[int]
	CodeSize      *core.Persisted[int]
	// CodeFont is the name of the font code is shown in, "" for the system's monospaced one; CodeFamily is what a style takes.
	CodeFont *core.Persisted[string]
	// TerminalLook is how terminals look on this device.
	TerminalLook *core.Persisted[TerminalLook]
	// ShowWorkspaceTabs shows the row of open workspace tabs under the workspace header; the sidebar and the workspace tab keys reach them without it.
	ShowWorkspaceTabs *core.Persisted[bool]
	EnterToSend       *core.Persisted[bool]
	RemoteHostsPref   *core.Persisted[string] // JSON-encoded remote HostEntry slice
	// UsagePinsPref holds the windows pinned to the sidebar usage summary; nil means the default summary windows (see usage.go).
	UsagePinsPref *core.Persisted[[]UsagePin]

	// Shell & Navigation
	ActiveNav *core.Signal[NavSection]
	// navBeforeSettings is the destination shown before Settings opened (LeaveSettings).
	navBeforeSettings NavSection
	// NavPref remembers the last destination for the next launch (LandingNav).
	NavPref *core.Persisted[string]
	// AutomationsTab is the Automations tab that shows (AutomationsSchedules, AutomationsWorkflows), ProjectsTab the Projects one (ProjectsTabList, ProjectsTabCleanup, ProjectsTabArchived).
	AutomationsTab   *core.Signal[string]
	ProjectsTab      *core.Signal[string]
	SidebarOpen      *core.Signal[bool]
	ExplorerOpen     *core.Signal[bool]
	ExplorerTab      *core.Signal[string] // "files" | "ports"
	SidebarFilter    *core.Signal[string]
	SelectedLabelID  *core.Signal[string]
	ShowArchived     *core.Signal[bool]
	CommandOpen      *core.Signal[bool]
	NewWorkspaceOpen *core.Signal[bool]

	// closedFolderNotices are the folders whose notice the user closed, by session.
	closedFolderNotices *core.Signal[map[string]string]
	// WorkspaceCreation is the New Workspace dialog's keyed creation in flight, nil when idle.
	WorkspaceCreation *core.Signal[*protocol.CreationSnapshot]

	AddHostOpen      *core.Signal[bool]
	ScanOnOpen       bool
	PairDialogOpen   *core.Signal[bool]
	NewScheduleOpen  *core.Signal[bool]
	ArchiveConfirmWS *core.Signal[*protocol.Workspace]
	SettingsSection  *core.Signal[string]
	// SettingsHighlight is the setting (SettingsIndex) OpenSetting brought into view, highlighted for a moment; "" for none.
	SettingsHighlight *core.Signal[string]
	// stopSettingHighlight stops the timer that ends the highlight.
	stopSettingHighlight func() bool
	SelectedProjID       *core.Signal[string]

	// SSHSetup drives installing and starting kaji on SSH hosts (add-host step and the per-host setup dialog).
	SSHSetup *SSHSetupState

	// MCPClientDialogOpen shows the dialog that signs in an outside agent (Claude Code, Codex, other MCP clients).
	MCPClientDialogOpen *core.Signal[bool]

	// Host & Connection
	Hosts        *core.Signal[[]HostEntry]
	ActiveHostID *core.Signal[string]
	ConnStatus   *core.Signal[string]    // "connected" | "connecting" | "disconnected" | "error"
	LostAt       *core.Signal[time.Time] // when the connection dropped, zero while it holds (watchLost)
	ConnGen      *core.Signal[uint64]    // monotonic counter incremented on every successful connect
	ConnError    *core.Signal[string]
	// RefusedHostID is the computer that answered the last dial and did not take the credential, which pairing it again replaces.
	RefusedHostID *core.Signal[string]
	dialed        *core.Signal[HostEntry] // DialedHost
	ConnHelp      *core.Signal[string]    // what the user has to do before the host can answer, or "" while waiting or reconnecting is enough
	ServerInfo    *core.Signal[protocol.ServerInfoPayload]
	DaemonConfig  *core.Signal[protocol.DaemonConfig]
	PairingOffer  *core.Signal[*protocol.PairingOffer]
	PairingLink   *core.Signal[string]

	// Core Domain Data (synced from active daemon)
	Projects *core.Signal[[]protocol.Project]
	// projectIcons caches the active host's project icons (ProjectIcon).
	projectIcons     projectIcons
	Workspaces       *core.Signal[[]protocol.Workspace]
	Labels           *core.Signal[[]protocol.WorkspaceLabel]
	Sessions         *core.Signal[[]protocol.SessionSnapshot]
	Providers        *core.Signal[[]protocol.ProviderSnapshotEntry]
	Commands         *core.Signal[[]protocol.SlashCommand]
	Schedules        *core.Signal[[]protocol.Schedule]
	Plugins          *core.Signal[[]protocol.PluginManifest]
	ProviderSessions *core.Signal[[]protocol.ProviderSessionSummary]

	// workspaceWrites and sessionWrites number the local workspace and session writes for RefreshAll (workspace_writes.go).
	workspaceWrites writeLog
	sessionWrites   writeLog
	// sessionLists counts the session lists RefreshAll has read.
	sessionLists int
	// pluginPushes counts the plugin lists the daemon pushed; a RefreshAll list read before the latest push is older than it and dropped.
	pluginPushes   int
	providerPushes int

	// Active Workspace State
	SelectedWorkspaceID *core.Signal[string]
	SelectedSessionID   *core.Signal[string]
	ActivePane          *core.Signal[PaneKind]
	SplitPane           *core.Signal[PaneKind] // "" when single pane, else right split pane
	SideChatID          *core.Signal[string]   // the side chat PaneSideChat shows
	SplitSessionID      *core.Signal[string]   // the session PaneSessionChat shows beside the selected one
	SplitRatio          *core.Signal[float64]  // the split pane's share of the pane row, 0 for the default even split
	// OpenToolPanes are the selected workspace’s closable document tabs in opening order.
	OpenToolPanes *core.Signal[[]PaneKind]
	// TaskDrawer is the issue tracker whose open issues the PR pane lists (TaskSource*), "" while the drawer is closed.
	TaskDrawer *core.Signal[string]
	// FocusedChatPane is the chat whose composer last held the keyboard: ChatPaneMain or ChatPaneSplit.
	FocusedChatPane *core.Signal[string]
	// SplitDraft and SplitAttachments are the split composer's draft, stored per session as the main composer's (see ChatUXState).
	SplitDraft       *core.Signal[string]
	SplitAttachments *core.Signal[[]protocol.SessionAttachment]
	// CompactLayout mirrors the shell's compact breakpoint: compact windows show no split pane.
	CompactLayout *core.Signal[bool]
	// recentSessions are the sessions shown in the main view, most recent first, for the split toggle.
	recentSessions     []string
	lastSelected       string
	ComposerDraft      *core.Signal[string]
	ComposerProvider   *core.Signal[string]
	ComposerModel      *core.Signal[string]
	ComposerMode       *core.Signal[string]
	ComposerThinking   *core.Signal[string]
	ComposerOptions    *core.Signal[map[string]any] // provider option controls (Claude Fast, Codex Speed/Plan, ...)
	PendingAttachments *core.Signal[[]protocol.SessionAttachment]
	VoiceRecording     *core.Signal[bool]
	// Chat holds per-session composer drafts, create-session preferences and chat display settings.
	Chat         *ChatUXState
	designs      map[designKey]*DesignDraft
	fileWatches  map[string]func(protocol.FileVersion) // by subscription
	Instructions *core.Persisted[InstructionBook]
	HostRules    *core.Signal[HostRules]
	ruleSync     ruleSync
	Deliveries   *core.Persisted[map[string]DesignDelivery]
	// Outbox holds messages written while their host is disconnected (outbox.go).
	Outbox *OutboxState
	// Shares holds what other apps shared into Kaji until the share sheet sends or discards it (share_in.go).
	Shares *ShareInState
	// ViewedFiles keeps files opened on a phone for reading while the host is unreachable (file_cache.go).
	ViewedFiles *FileCacheState
	// GitRecovery hands failed commits, rejected pushes and conflicts to a session (see git_recovery.go).
	GitRecovery *GitRecoveryState
	// Ship holds the Ship primary action's runs and the dialogs it opens (see ship.go and ship_run.go).
	Ship *ShipState
	// GitHistory pages through GitCommits.
	GitHistory *GitHistoryState

	// Workspace Explorer / Editor / Diff / Git / Browser / Scripts / Terminals
	WorkspaceFiles   *core.Signal[[]protocol.FileEntry]
	OpenFiles        *core.Signal[[]OpenFileTab]
	OpenFilePath     *core.Signal[string]
	OpenFileLang     *core.Signal[string]
	OpenFileContent  *core.Signal[string]
	OpenFileOriginal *core.Signal[string]
	FileViewerPrefs  *core.Persisted[map[string]string] // file extension -> FileViewerPreview | FileViewerSource
	// FolderRepositories are the git repositories below the open workspace while its folder is none itself.
	FolderRepositories *core.Signal[protocol.FolderRepositories]
	// chosenRepositories maps a workspace ID to the repository the app works with in its folder (see folder_repositories.go).
	chosenRepositories *core.Persisted[map[string]chosenRepository]
	// repositoriesAt is when that list was last read, repositoriesDue whether a read waits for its pause to pass, and repositoriesRead numbers the reads, of which only the last shows.
	repositoriesAt   time.Time
	repositoriesDue  bool
	repositoriesRead int
	// MergeMethod is the change request merge method Ship's Merge last used: protocol.MergeMethodSquash, MergeMethodMerge or MergeMethodRebase.
	MergeMethod    *core.Persisted[string]
	RevealFilePath *core.Signal[string] // explorer reveal request, cleared once handled
	// FavoriteModelKeys are the ModelKeys of the models the user marked, in that order.
	FavoriteModelKeys *core.Persisted[[]string]
	// FileCopies is what is on its way from this device into workspaces, or did not get there (see file_copies.go). stopFileCopy ends the ones on their way, and fileCopyTurn lets one at a time through.
	FileCopies   *core.Signal[[]FileCopy]
	nextFileCopy uint64
	stopFileCopy map[uint64]context.CancelFunc
	fileCopyTurn semaphore

	CheckoutStatus    *core.Signal[*protocol.CheckoutStatus]
	DiffMode          *core.Signal[protocol.CheckoutDiffMode]
	DiffUnified       *core.Signal[bool]
	DiffFiles         *core.Signal[[]protocol.CheckoutDiffFile]
	SelectedDiffPath  *core.Signal[string]
	GitCommits        *core.Signal[[]protocol.GitCommit]
	GitBranches       *core.Signal[[]string]
	BrowserURL        *core.Signal[string]
	BrowserMobileMode *core.Signal[bool]
	WorkspaceScripts  *core.Signal[[]protocol.ScriptStatus]
	// ScriptRuns are WorkspaceScripts without their output.
	ScriptRuns *core.Memo[[]protocol.ScriptStatus]
	// runningScripts are the scripts that run in every workspace of the active host, without their output.
	runningScripts  *core.Signal[[]protocol.ScriptStatus]
	runningRevision uint64
	// ScriptsError says what is wrong with the selected workspace's kaji.yaml, "" when nothing is.
	ScriptsError     *core.Signal[string]
	Terminals        *core.Signal[[]protocol.TerminalInfo]
	terminalRevision uint64
	scriptRevision   uint64
	ActiveTerminalID *core.Signal[string]
	// TerminalDesk shows the selected workspace's terminals on every layout but the compact one, nil until they are to be shown and the daemon answered. TerminalTab is its active tab and TerminalLayout how it arranges the panes.
	TerminalDesk *core.Signal[*TerminalDesk]
	// TerminalClose asks to confirm closing a terminal that still runs something, nil when nothing is asked.
	TerminalClose  *core.Signal[*TerminalCloseRequest]
	TerminalTab    *core.Signal[string]
	TerminalLayout *core.Signal[*workspace.Layout]
	deskWanted     *core.Signal[string]
	// FocusedTerminalID is the terminal whose view has the keyboard focus, "" while none has; the global keys leave a focused terminal the keys it takes (shortcuts.Bindings).
	FocusedTerminalID *core.Signal[string]
	ScheduleRuns      *core.Signal[[]protocol.ScheduleRun]
	// ScheduleRuntime is the active host's live schedule run state (see schedule_runtime.go).
	ScheduleRuntime *core.Signal[protocol.ScheduleRuntimeSnapshot]

	// DiffIgnoreWhitespace hides whitespace-only changes in the diff pane (git diff -w).
	DiffIgnoreWhitespace *core.Signal[bool]
	// DiffReview holds the diff pane's turn scope, collapsed and viewed files, and the Hide tests toggle.
	DiffReview *DiffReviewState
	// ReviewNotes holds each workspace's diff review notes as the daemon keeps them.
	ReviewNotes *ReviewNotesState
	// Boards holds the Kanban boards that dispatch cards to their own workspaces and sessions.
	Boards *BoardsState
	// canvasView is the canvas on show, nil without one.
	canvasView    *CanvasView
	canvasWatches canvasWatches
	// Bots holds the Orca Bots workspace, groups, templates, items, memory, and connectors state.
	Bots *BotsState
	// StudioCompany holds the connected host's Studio company profile.
	StudioCompany *StudioCompanyState
	// Reviews holds the review session runs of the workspaces opened.
	Reviews *ReviewsState
	// Prompts holds the saved prompts the selected workspace can use, their field form and the prompt editor.
	Prompts *PromptsState
	// Improver has a draft written anew by the metadata model (see prompt_improve.go).
	Improver *PromptImprover

	// Extended Phase A-D State
	Profiles *core.Signal[[]protocol.SessionProfile]
	// SelectedProfileID is the session profile the next session started from the composer gets, on the active host; "" for none.
	SelectedProfileID *core.Signal[string]
	Skills            *core.Signal[[]protocol.AgentSkill]
	// Subagents are those a message to the composer's provider can call in the selected workspace, and subagentsOf says which provider and directory they were read for.
	Subagents      *core.Signal[[]protocol.SubagentDefinition]
	subagentsOf    protocol.SubagentDefinitionsRequest
	UsageSnapshots *core.Signal[[]protocol.UsageSnapshot]
	// usageAsked numbers RefreshUsage's requests and usageShown is the newest whose answer UsageSnapshots holds, so an older answer landing late does not replace a newer one; usageInFlight counts the requests not answered yet. usageReadAt is when the shown reading was asked for; a snapshot's own FetchedAt also moves when a running session reports a window.
	usageAsked, usageInFlight atomic.Int64
	usageShown                int64
	usageReadAt               time.Time
	Workflows                 *core.Signal[[]protocol.WorkflowSpec]
	WorkflowRuns              *core.Signal[[]protocol.WorkflowRun]
	Tunnels                   *core.Signal[[]protocol.TunnelStatus]
	HubHosts                  *core.Signal[[]protocol.ConnectedHost]
	PushDevices               *core.Signal[[]protocol.PushDevice]
	SpeechStatus              *core.Signal[protocol.SpeechStatus]
	VoiceModeEnabled          *core.Signal[bool]
	DictationEngine           *core.Persisted[string]
	VoiceLiveTranscript       *core.Signal[string]
	unsent                    *core.Signal[map[string]Unsent] // messages the daemon did not take, by the field they go back to (see ReturnUnsent)
	ChatSearchOpen            *core.Signal[bool]
	ChatSearchQuery           *core.Signal[string]
	ChatSearchResults         *core.Signal[[]protocol.ChatSearchMatch]
	PaneFindOpen              *core.Signal[bool]
	PaneFindQuery             *core.Signal[string]
	EditorReveal              *core.Signal[EditorReveal]
	sourceViews               *core.Signal[map[string]bool] // open files showing their source for a place in them, whatever their kind usually opens as
	OpenWorkspaceTabs         *core.Signal[[]string]
	LabelManagerOpen          *core.Signal[bool]
	ActiveBrowserCmd          *core.Signal[*protocol.BrowserCommand]
	InspectedToolRow          *core.Signal[*protocol.TimelineRow]
	RewindTargetRow           *core.Signal[*protocol.TimelineRow]
	LightboxAttachment        *core.Signal[*protocol.SessionAttachment]
	PictureShow               *core.Signal[*PictureShow] // what the picture viewer shows, nil while it is closed
	Markup                    *core.Signal[*PictureMarkup]
	ModelBrowserOpen          *core.Signal[bool]
	ImportSessionOpen         *core.Signal[bool]
	// ImportSessionInto is the workspace the list of sessions was opened for from a page that stays, "" for the selected one. Choosing a session leads there, and closing the list clears it.
	ImportSessionInto *core.Signal[string]
	// ChatSearching is on while the host has not answered the current query.
	ChatSearching *core.Signal[bool]
	// UsageOpen shows the Usage dialog over the current destination.
	UsageOpen           *core.Signal[bool]
	VoiceOverlayOpen    *core.Signal[bool]
	VoiceLevel          *core.Signal[float32]
	VoiceMuted          *core.Signal[bool]
	VoiceSpeaking       *core.Signal[bool]
	ReadingAloud        *core.Signal[string] // what is read aloud, by SpokenKey, and empty when nothing is
	ShortcutsDialogOpen *core.Signal[bool]
	ContextWindowOpen   *core.Signal[bool]
	DiagnosticsOpen     *core.Signal[bool]
	ChatFindIndex       *core.Signal[int]
	RenameWorkspaceID   *core.Signal[string]
	ArchiveWorkspaceID  *core.Signal[string]
	EditingProjectID    *core.Signal[string]
	ExternalEditors     []ExternalEditor

	// Orca ADE Extensions: Fleet Dashboard, Kanban, Parallel Arena, Ports, Workspace Env, Design Mode, Split Terminal, Issues
	SidebarActiveFirst   *core.Signal[bool]
	SidebarGroupByProj   *core.Signal[bool]
	FleetViewMode        *core.Signal[string] // "lanes" | "kanban"
	ArenaLauncherOpen    *core.Signal[bool]
	ArenaStandings       *core.Signal[[]protocol.ArenaStanding]
	ListeningPorts       *core.Signal[[]protocol.ListeningPort]
	WorkspaceEnv         *core.Signal[map[string]string]
	WorkspaceEnvPath     *core.Signal[string]
	WorkspaceSecrets     *core.Signal[[]protocol.SecretInfo] // names of the secrets in effect, never values: locked rows in the env editor
	ForgeIssues          *core.Signal[[]protocol.ForgeIssue]
	LinearIssues         *core.Signal[[]protocol.ForgeIssue]
	JiraIssues           *core.Signal[[]protocol.ForgeIssue]
	BrowserDesignMode    *core.Signal[bool]
	BrowserPickedElement *core.Signal[*BrowserElementPick]

	// Attention, presence & notifications (see attention.go)
	NotificationPrefsPref *core.Persisted[string] // JSON protocol.NotificationPreferences
	NotificationSound     *core.Persisted[bool]
	presence              *presenceTracker
	attnClear             *attentionClearer
	notifySound           *notificationSound
	// permissionActions is the permission request each shown notification's Allow once and Deny answer, by notification ID.
	permissionActions map[string]permissionAction
	// replyWindow names this window in the reply actions of the notifications it shows, empty before the first (see notification_reply.go).
	replyWindow string
	// QuestionDrafts holds each pending question's attachment draft (see question_drafts.go).
	QuestionDrafts *core.Signal[questionDraftMap]
	// QuestionAnswers holds each pending question's answer as the user builds it (see question_drafts.go).
	QuestionAnswers *core.Signal[map[string]QuestionAnswer]

	// Worktree lifecycle: latest setup snapshot and recovery state per workspace ID.
	WorkspaceSetups   *core.Signal[map[string]protocol.WorkspaceSetupSnapshot]
	WorkspaceRecovery *core.Signal[map[string]protocol.WorkspaceRecoveryState]

	// Forge issue / change request attachments for the composer.
	ForgeComposer *ForgeComposerState
	// SessionPRRefs maps session ID to the change requests linked from that session's output.
	SessionPRRefs *core.Signal[map[string][]protocol.SessionPRRef]
	// agentWorkers maps session ID to the process that runs its sessions (see SelectedAgentWorker).
	agentWorkers *core.Signal[map[string]protocol.AgentWorkerStatus]

	// Connected hosts: sessions on the active daemon and workspaces of the other saved hosts
	ConnectedClients *core.Signal[[]protocol.ConnectedClient]
	RemoteWorkspaces *core.Signal[[]HostWorkspace]
	hostExt          hostExtState
	// RemoteSessions holds, by host ID, the workspaces and sessions of the hosts other than the active one that Home ranks beside its own: the other saved hosts, whose background sessions stream them, and the hosts the active daemon links to, which are polled (remote_sessions.go).
	RemoteSessions *core.Signal[map[string]RemoteHost]
	remoteSessions remoteSessionsState
	// DialingHosts are the saved hosts whose background session has not come up or failed yet since it was started, by ID.
	DialingHosts *core.Signal[map[string]bool]

	// Browser holds workspace browser tabs and serves browser_* session tools as this window's browser host.
	Browser *BrowserState

	// Streaming dictation, voice-mode phase and assistant session, and local speech models.
	Speech *SpeechState

	// Workspace shell UI (sidebar grouping, tab layouts, shortcuts, onboarding, changelog, window state)
	Shell *ShellUIState

	// Search in files across the selected workspace's checkout.
	ContentSearch *ContentSearchState
	// SessionFiles is the list of files a session wrote or edited.
	SessionFiles *SessionFilesState

	// Host status and resource pressure (sidebar notice, Usage > Resources, hosts' machine status)
	Resources *ResourcesState
	// Nodes is the status of every daemon the app knows.
	Nodes *NodesState
	// Push changes where the active host sends notifications.
	Push *PushState

	// Remote desktop: this device's view of the active host's screen, and who controls the active host
	RemoteDesktop *RemoteDesktopState

	// Cloudflare is the page with the Cloudflare console, nil where the build has none: every entry asks
	Cloudflare *CloudflareState

	// Workspace cleanup (Fleet > Cleanup)
	Cleanup *WorkspaceCleanupState

	// Continue on host sheet: moving or copying an idle session to a connected host
	SessionMove *SessionMoveState

	// Native context compaction: the fresh-start offer for providers that cannot compact
	Compaction *CompactionState

	// Attention slot above the composer: the selected workspace's waits on the user, one card at a time
	Slot *AttentionSlotState

	// Home: the dispatch bar and the triage list of the workspaces that need the user
	Home *HomeState
	// Control is the phone's Control list and its decisions.
	Control *ControlState

	// Live is the phone's Live Activity and widgets; nil in a secondary window, as the first one keeps them.
	Live *LiveState

	// Regenerate title on sessions and workspaces
	Titles *TitlesState

	// Workspace mirrors of connected hosts into local checkouts, and the Mirror to local checkout sheet
	Mirror *MirrorState
	// Deploys holds what the Deploy tabs show and the applies under way (deploy.go).
	Deploys *DeployState
	// Translations shows replies in the language of the app (see translations.go).
	Translations *TranslationsState

	// hostAhead is how far the active host's clock is ahead of this device's (see host_clock.go).
	hostAhead *core.Signal[time.Duration]

	// Per-session timelines & live PTY sessions
	mu                   sync.Mutex
	timelines            map[string]*core.Signal[[]protocol.TimelineRow]
	liveTerms            map[string]*LiveTerminal
	attachingTerms       map[string]bool
	pendingReattachHost  string
	pendingReattachTerms map[string]struct{}
	resolvedPerms        map[string]struct{}
	issuedTokens         map[string]string // host ID -> device credential issued by a redeemed pairing invitation
	repairing            *HostEntry        // a saved host being paired again, whose entry in Hosts stays until the daemon has taken the new code
	speechSession        *core.SpeechSession
	audioOut             *audio.Output
	stopReading          context.CancelFunc // ends what is read aloud
	micStream            *microphone.Stream
	micSamples           []int16
	client               *client.Client
	clientHostID         string
	localDaemon          *localdaemon.Handle
	reconnectSeq         uint64
	retrySeq             uint64        // the dial whose next try waits for its time, while it equals reconnectSeq
	directoryLimit       time.Duration // how long the directory and the workspaces may each take to arrive in a refresh
	refreshRetry         refreshRetry
	launchMu             sync.Mutex    // held while this computer's daemon starts
	launched             chan struct{} // tells WatchHostDaemon that launchLocalDaemon found a daemon
	launchedURL          string        // where the daemon started by launchLocalDaemon at startup answers; guarded by launchMu
	shownDial            uint64        // the dial the connection's status is about (UI goroutine)
	connStopped          bool          // the last dial failed and is not tried again by itself (UI goroutine)
	// localNetworkOK records that Local Network access was granted in this run, so later connections skip asking.
	localNetworkOK bool
	// scheduleRunsFor is the schedule whose history ScheduleRuns shows, and scheduleRunsSeq the newest load of it, so an older reply never replaces a newer one.
	scheduleRunsFor string
	scheduleRunsSeq uint64
	// workflowsSeq numbers RefreshWorkflows loads so an older reply never replaces a newer one; workflowRunSeq numbers the run states UpsertWorkflowRun applied and workflowRunAt holds each run's latest, so a load that began before a run's push or reply keeps that newer state.
	workflowsSeq   uint64
	workflowRunSeq uint64
	workflowRunAt  map[string]uint64
	// keepAwakePushes counts the daemon.keep_awake.changed pushes received, so a keep-awake reply read after a push, which carries the newer status, does not land over it.
	keepAwakePushes uint64
	// keepAwakeChoices counts the keep-awake modes chosen in the app, so only the latest choice's reply is applied. UI thread only.
	keepAwakeChoices  uint64
	closed            bool
	tsync             *timelineSync
	sessionIdx        idIndex
	wsIdx             idIndex
	badgeWS           badgeWSIndex
	lastSessionUpsert sessionUpsertDelta
	wsSessionSummary  *core.Memo[*wsSessionSummaryIndex]
	sessionTree       *core.Memo[*sessionTreeIndex]
	hostNameIndex     *core.Memo[map[string]hostNameEntry]
	remoteHostsMemo   *core.Memo[remoteHostsSnapshot]
	projectNames      *core.Memo[map[string]string]
	timelineMeta      map[string]*timelineStreamMeta
	// subagentTimelines holds provider subagent transcripts keyed by parent session and subagent id; created lazily.
	subagentTimelines map[SubagentRef]*core.Signal[[]protocol.TimelineRow]
	subagentViewer    *core.Signal[SubagentRef]
	dirMirror         *client.DirectoryMirror
	dirMirrorID       string

	// pendingTermLaunch is the terminal profile the next workspace's terminal pane launches, set by CreateWorkspaceWithTerminal.
	pendingTermLaunch *pendingTerminalLaunch

	// cfgSave orders the saves of DaemonConfig edits; see UpdateDaemonConfigLabeled.
	cfgSave    daemonConfigSave
	cfgSaveSeq uint64
	// providerReads counts the providers read one at a time, and providerReadAt holds the count at each one's last read (UI goroutine only).
	providerReads  uint64
	providerReadAt map[string]uint64
	// cfgReadHost is the host whose config DaemonConfig holds from a read; edits made while it is not the active host wait in cfgWaiting for one, as a save sends the whole config.
	cfgReadHost *core.Signal[string]
	cfgWaiting  []waitingConfigEdit

	studioSubsMu      sync.Mutex
	studioSubSeq      uint64
	kilnProgressSubs  map[uint64]func(protocol.KilnProgressEvent)
	googleConnectSubs map[uint64]func(protocol.GoogleWorkConnectDoneEvent)
}

// NewAppState initializes reactive signals, binds preferences, and starts connection bootstrap.
func NewAppState(cx *core.Scope, opts BootOptions) *AppState {
	s := &AppState{
		Scope:                cx,
		Toasts:               ui.NewToaster(cx),
		opts:                 opts,
		DockIcon:             core.NewPersisted(cx, "kaji.dock-icon", "ice", core.PersistOptions{}),
		PetPref:              core.NewPersisted(cx, "kaji.pet", false, core.PersistOptions{}),
		PetCharacter:         core.NewPersisted(cx, "kaji.pet.character", "mira", core.PersistOptions{}),
		PetPlace:             core.NewPersisted(cx, "kaji.pet.place", PetPlace{}, core.PersistOptions{}),
		PetHidden:            core.NewSignal(cx, false),
		AppearancePref:       core.NewPersisted(cx, "kaji.appearance", "dark", core.PersistOptions{}),
		LanguagePref:         core.NewPersisted(cx, "kaji.language", defaultLanguage(cx), core.PersistOptions{}),
		TranslateReplies:     core.NewPersisted(cx, "kaji.translateReplies", false, core.PersistOptions{}),
		InterfaceSize:        core.NewPersisted(cx, "kaji.interfaceSize", DefaultInterfaceSize, core.PersistOptions{}),
		CodeSize:             core.NewPersisted(cx, "kaji.codeSize", 13, core.PersistOptions{}),
		CodeFont:             core.NewPersisted(cx, "kaji.codeFont", "", core.PersistOptions{}),
		TerminalLook:         core.NewPersisted(cx, "kaji.terminalLook", TerminalLook{}, core.PersistOptions{}),
		ShowWorkspaceTabs:    core.NewPersisted(cx, "kaji.showWorkspaceTabs", false, core.PersistOptions{}),
		EnterToSend:          core.NewPersisted(cx, "kaji.enterToSend", true, core.PersistOptions{}),
		RemoteHostsPref:      core.NewPersisted(cx, "kaji.remoteHosts", "", core.PersistOptions{}),
		UsagePinsPref:        core.NewPersisted(cx, "kaji.usagePins", []UsagePin(nil), core.PersistOptions{}),
		NavPref:              core.NewPersisted(cx, "kaji.activeNav", "", core.PersistOptions{}),
		SidebarOpen:          core.NewSignal(cx, true),
		hostAhead:            core.NewSignal(cx, time.Duration(0)),
		ExplorerOpen:         core.NewSignal(cx, true),
		ExplorerTab:          core.NewSignal(cx, "files"),
		SidebarFilter:        core.NewSignal(cx, ""),
		SelectedLabelID:      core.NewSignal(cx, ""),
		ShowArchived:         core.NewSignal(cx, false),
		CommandOpen:          core.NewSignal(cx, false),
		NewWorkspaceOpen:     core.NewSignal(cx, false),
		closedFolderNotices:  core.NewSignalFunc(cx, map[string]string(nil), nil),
		WorkspaceCreation:    core.NewSignal[*protocol.CreationSnapshot](cx, nil),
		AddHostOpen:          core.NewSignal(cx, false),
		SSHSetup:             newSSHSetupState(cx),
		PairDialogOpen:       core.NewSignal(cx, false),
		MCPClientDialogOpen:  core.NewSignal(cx, false),
		NewScheduleOpen:      core.NewSignal(cx, false),
		ArchiveConfirmWS:     core.NewSignal[*protocol.Workspace](cx, nil),
		SettingsSection:      core.NewSignal(cx, SettingsGeneral),
		SettingsHighlight:    core.NewSignal(cx, ""),
		SelectedProjID:       core.NewSignal(cx, ""),
		Hosts:                core.NewSignalFunc(cx, []HostEntry{{ID: "local", Name: "Local", URL: opts.DaemonURL, Color: "indigo", IsLocal: true}}, nil),
		ActiveHostID:         core.NewSignal(cx, "local"),
		ConnStatus:           core.NewSignal(cx, "connecting"),
		LostAt:               core.NewSignalFunc(cx, time.Time{}, time.Time.Equal),
		ConnGen:              core.NewSignal(cx, uint64(0)),
		ConnError:            core.NewSignal(cx, ""),
		ConnHelp:             core.NewSignal(cx, ""),
		RefusedHostID:        core.NewSignal(cx, ""),
		dialed:               core.NewSignal(cx, HostEntry{}),
		ServerInfo:           core.NewSignal(cx, protocol.ServerInfoPayload{}),
		DaemonConfig:         core.NewSignalFunc(cx, protocol.DaemonConfig{}, nil),
		cfgReadHost:          core.NewSignal(cx, ""),
		PairingOffer:         core.NewSignal[*protocol.PairingOffer](cx, nil),
		PairingLink:          core.NewSignal(cx, ""),
		Projects:             core.NewSignalFunc(cx, []protocol.Project(nil), nil),
		projectIcons:         projectIcons{version: core.NewSignal(cx, 0)},
		Workspaces:           core.NewSignalFunc(cx, []protocol.Workspace(nil), nil),
		Labels:               core.NewSignalFunc(cx, []protocol.WorkspaceLabel(nil), nil),
		Sessions:             core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil),
		Providers:            core.NewSignalFunc(cx, []protocol.ProviderSnapshotEntry(nil), nil),
		Commands:             core.NewSignalFunc(cx, []protocol.SlashCommand(nil), nil),
		Schedules:            core.NewSignalFunc(cx, []protocol.Schedule(nil), nil),
		Plugins:              core.NewSignalFunc(cx, []protocol.PluginManifest(nil), nil),
		ProviderSessions:     core.NewSignalFunc(cx, []protocol.ProviderSessionSummary(nil), nil),
		SelectedWorkspaceID:  core.NewSignal(cx, ""),
		SelectedSessionID:    core.NewSignal(cx, ""),
		ActivePane:           core.NewSignal(cx, PaneChat),
		SplitPane:            core.NewSignal(cx, PaneKind("")),
		SideChatID:           core.NewSignal(cx, ""),
		SplitSessionID:       core.NewSignal(cx, ""),
		SplitRatio:           core.NewSignal(cx, 0.0),
		OpenToolPanes:        core.NewSignalFunc(cx, []PaneKind(nil), nil),
		TaskDrawer:           core.NewSignal(cx, ""),
		FocusedChatPane:      core.NewSignal(cx, ChatPaneMain),
		SplitDraft:           core.NewSignal(cx, ""),
		SplitAttachments:     core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil),
		CompactLayout:        core.NewSignal(cx, false),
		ComposerDraft:        core.NewSignal(cx, ""),
		ComposerProvider:     core.NewSignal(cx, "demo"),
		ComposerModel:        core.NewSignal(cx, ""),
		ComposerMode:         core.NewSignal(cx, "default"),
		ComposerThinking:     core.NewSignal(cx, "medium"),
		ComposerOptions:      core.NewSignalFunc(cx, map[string]any(nil), nil),
		PendingAttachments:   core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil),
		VoiceRecording:       core.NewSignal(cx, false),
		WorkspaceFiles:       core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil),
		OpenFiles:            core.NewSignalFunc(cx, []OpenFileTab(nil), nil),
		OpenFilePath:         core.NewSignal(cx, ""),
		OpenFileLang:         core.NewSignal(cx, "plaintext"),
		OpenFileContent:      core.NewSignal(cx, ""),
		OpenFileOriginal:     core.NewSignal(cx, ""),
		CheckoutStatus:       core.NewSignal[*protocol.CheckoutStatus](cx, nil),
		FolderRepositories:   core.NewSignalFunc(cx, protocol.FolderRepositories{}, nil),
		chosenRepositories:   core.NewPersisted(cx, "kaji.folderRepository", map[string]chosenRepository{}, core.PersistOptions{}),
		DiffMode:             core.NewSignal(cx, protocol.DiffModeAll),
		DiffUnified:          core.NewSignal(cx, false),
		DiffFiles:            core.NewSignalFunc(cx, []protocol.CheckoutDiffFile(nil), nil),
		SelectedDiffPath:     core.NewSignal(cx, ""),
		GitCommits:           core.NewSignalFunc(cx, []protocol.GitCommit(nil), nil),
		GitBranches:          core.NewSignalFunc(cx, []string(nil), nil),
		BrowserURL:           core.NewSignal(cx, ""),
		BrowserMobileMode:    core.NewSignal(cx, false),
		WorkspaceScripts:     core.NewSignalFunc(cx, []protocol.ScriptStatus(nil), nil),
		runningScripts:       core.NewSignalFunc(cx, []protocol.ScriptStatus(nil), nil),
		ScriptsError:         core.NewSignal(cx, ""),
		Terminals:            core.NewSignalFunc(cx, []protocol.TerminalInfo(nil), nil),
		ActiveTerminalID:     core.NewSignal(cx, ""),
		FocusedTerminalID:    core.NewSignal(cx, ""),
		ScheduleRuns:         core.NewSignalFunc(cx, []protocol.ScheduleRun(nil), nil),
		ScheduleRuntime:      core.NewSignalFunc(cx, protocol.ScheduleRuntimeSnapshot{}, nil),
		Profiles:             core.NewSignalFunc(cx, []protocol.SessionProfile(nil), nil),
		SelectedProfileID:    core.NewSignal(cx, ""),
		Skills:               core.NewSignalFunc(cx, []protocol.AgentSkill(nil), nil),
		Subagents:            core.NewSignalFunc(cx, []protocol.SubagentDefinition(nil), nil),
		UsageSnapshots:       core.NewSignalFunc(cx, []protocol.UsageSnapshot(nil), nil),
		Workflows:            core.NewSignalFunc(cx, []protocol.WorkflowSpec(nil), nil),
		WorkflowRuns:         core.NewSignalFunc(cx, []protocol.WorkflowRun(nil), nil),
		Tunnels:              core.NewSignalFunc(cx, []protocol.TunnelStatus(nil), nil),
		HubHosts:             core.NewSignalFunc(cx, []protocol.ConnectedHost(nil), nil),
		PushDevices:          core.NewSignalFunc(cx, []protocol.PushDevice(nil), nil),
		SpeechStatus:         core.NewSignalFunc(cx, protocol.SpeechStatus{}, nil),
		VoiceModeEnabled:     core.NewSignal(cx, false),
		DictationEngine:      core.NewPersisted(cx, "kaji.dictation-engine", DictationSystem, core.PersistOptions{}),
		VoiceLiveTranscript:  core.NewSignal(cx, ""),
		unsent:               core.NewSignalFunc(cx, map[string]Unsent(nil), nil),
		ChatSearchOpen:       core.NewSignal(cx, false),
		ChatSearchQuery:      core.NewSignal(cx, ""),
		ChatSearchResults:    core.NewSignalFunc(cx, []protocol.ChatSearchMatch(nil), nil),
		ChatSearching:        core.NewSignal(cx, false),
		PaneFindOpen:         core.NewSignal(cx, false),
		PaneFindQuery:        core.NewSignal(cx, ""),
		EditorReveal:         core.NewSignal(cx, EditorReveal{}),
		sourceViews:          core.NewSignalFunc(cx, map[string]bool{}, nil),
		OpenWorkspaceTabs:    core.NewSignalFunc(cx, []string(nil), nil),
		LabelManagerOpen:     core.NewSignal(cx, false),
		ActiveBrowserCmd:     core.NewSignal[*protocol.BrowserCommand](cx, nil),
		InspectedToolRow:     core.NewSignal[*protocol.TimelineRow](cx, nil),
		RewindTargetRow:      core.NewSignal[*protocol.TimelineRow](cx, nil),
		LightboxAttachment:   core.NewSignal[*protocol.SessionAttachment](cx, nil),
		PictureShow:          core.NewSignal[*PictureShow](cx, nil),
		Markup:               core.NewSignal[*PictureMarkup](cx, nil),
		ModelBrowserOpen:     core.NewSignal(cx, false),
		ImportSessionOpen:    core.NewSignal(cx, false),
		ImportSessionInto:    core.NewSignal(cx, ""),
		UsageOpen:            core.NewSignal(cx, false),
		AutomationsTab:       core.NewSignal(cx, AutomationsSchedules),
		ProjectsTab:          core.NewSignal(cx, ProjectsTabList),
		VoiceOverlayOpen:     core.NewSignal(cx, false),
		VoiceLevel:           core.NewSignal(cx, float32(0)),
		VoiceMuted:           core.NewSignal(cx, false),
		VoiceSpeaking:        core.NewSignal(cx, false),
		ReadingAloud:         core.NewSignal(cx, ""),
		ShortcutsDialogOpen:  core.NewSignal(cx, false),
		ContextWindowOpen:    core.NewSignal(cx, false),
		DiagnosticsOpen:      core.NewSignal(cx, false),
		ChatFindIndex:        core.NewSignal(cx, 0),
		PluginTheme:          core.NewPersisted(cx, "kaji.pluginTheme", "", core.PersistOptions{}),
		RenameWorkspaceID:    core.NewSignal(cx, ""),
		ArchiveWorkspaceID:   core.NewSignal(cx, ""),
		EditingProjectID:     core.NewSignal(cx, ""),
		ExternalEditors:      DetectExternalEditors(),
		SidebarActiveFirst:   core.NewSignal(cx, true),
		SidebarGroupByProj:   core.NewSignal(cx, false),
		FleetViewMode:        core.NewSignal(cx, "lanes"),
		ArenaLauncherOpen:    core.NewSignal(cx, false),
		ArenaStandings:       core.NewSignalFunc(cx, []protocol.ArenaStanding(nil), nil),
		ListeningPorts:       core.NewSignalFunc(cx, []protocol.ListeningPort(nil), nil),
		WorkspaceEnv:         core.NewSignalFunc(cx, map[string]string{}, nil),
		WorkspaceEnvPath:     core.NewSignal(cx, ""),
		WorkspaceSecrets:     core.NewSignalFunc(cx, []protocol.SecretInfo(nil), nil),
		ForgeIssues:          core.NewSignalFunc(cx, []protocol.ForgeIssue(nil), nil),
		LinearIssues:         core.NewSignalFunc(cx, []protocol.ForgeIssue(nil), nil),
		JiraIssues:           core.NewSignalFunc(cx, []protocol.ForgeIssue(nil), nil),
		TerminalDesk:         core.NewSignal(cx, (*TerminalDesk)(nil)),
		TerminalClose:        core.NewSignal(cx, (*TerminalCloseRequest)(nil)),
		TerminalTab:          core.NewSignal(cx, ""),
		TerminalLayout:       core.NewSignalFunc(cx, (*workspace.Layout)(nil), sameTerminalLayout),
		deskWanted:           core.NewSignal(cx, ""),
		BrowserDesignMode:    core.NewSignal(cx, false),
		BrowserPickedElement: core.NewSignal[*BrowserElementPick](cx, nil),
		WorkspaceSetups:      core.NewSignalFunc(cx, map[string]protocol.WorkspaceSetupSnapshot{}, nil),
		WorkspaceRecovery:    core.NewSignalFunc(cx, map[string]protocol.WorkspaceRecoveryState{}, nil),
		ConnectedClients:     core.NewSignalFunc(cx, []protocol.ConnectedClient(nil), nil),
		RemoteWorkspaces:     core.NewSignalFunc(cx, []HostWorkspace(nil), nil),
		RemoteSessions:       core.NewSignalFunc(cx, map[string]RemoteHost(nil), nil),
		DialingHosts:         core.NewSignalFunc(cx, map[string]bool(nil), nil),
		Speech:               newSpeechState(cx),
		timelines:            make(map[string]*core.Signal[[]protocol.TimelineRow]),
		tsync:                newTimelineSync(),
		directoryLimit:       30 * time.Second,
		launched:             make(chan struct{}, 1),
		liveTerms:            make(map[string]*LiveTerminal),
		attachingTerms:       make(map[string]bool),
		pendingReattachTerms: make(map[string]struct{}),
		Lifecycle:            newDaemonLifecycle(cx),
	}
	s.DiffIgnoreWhitespace = core.NewSignal(cx, false)
	s.ForgeComposer = newForgeComposerState(cx)
	s.SessionPRRefs = core.NewSignalFunc(cx, map[string][]protocol.SessionPRRef(nil), nil)
	s.agentWorkers = core.NewSignalFunc(cx, map[string]protocol.AgentWorkerStatus(nil), nil)
	s.FileViewerPrefs = core.NewPersisted(cx, "kaji.fileViewers", map[string]string{}, core.PersistOptions{})
	s.MergeMethod = core.NewPersisted(cx, "kaji.mergeMethod", protocol.MergeMethodSquash, core.PersistOptions{})
	s.RevealFilePath = core.NewSignal(cx, "")
	s.FileCopies = core.NewSignalFunc(cx, []FileCopy(nil), nil)
	s.fileCopyTurn, s.stopFileCopy = make(semaphore, 1), map[uint64]context.CancelFunc{}
	s.FavoriteModelKeys = core.NewPersisted(cx, "kaji.favoriteModels", []string(nil), core.PersistOptions{})
	landing, open := opts.landing(s.NavPref.GetUntracked())
	s.ActiveNav = core.NewSignal(cx, landing)
	if open != nil {
		open(s)
	}
	s.rememberNav(cx)
	s.rememberNavBeforeSettings(cx)

	s.wsSessionSummary = core.NewMemoFunc(cx, func() *wsSessionSummaryIndex {
		return buildWSAgentSummaryIndex(s.Sessions.Get())
	}, nil)
	{
		var (
			tree          sessionTreeIndex
			treePtr       uintptr
			treeLen       int
			treeUpsertSeq uint64
			treeBuilt     bool
		)
		s.sessionTree = core.NewMemoFunc(cx, func() *sessionTreeIndex {
			sessions := s.Sessions.Get()
			sPtr := sliceDataPtr(sessions)
			delta := &s.lastSessionUpsert
			if treeBuilt &&
				delta.seq == treeUpsertSeq+1 &&
				sPtr == treePtr && len(sessions) == treeLen &&
				sPtr == delta.listPtr && len(sessions) == delta.listLen &&
				delta.prevWSID == delta.newWSID && delta.prevParentID == delta.newParentID &&
				delta.prevSideChatOf == delta.newSideChatOf {
				treeUpsertSeq = delta.seq
				tree.sessions = sessions
				return &tree
			}
			tree.reset(sessions)
			treePtr = sPtr
			treeLen = len(sessions)
			treeUpsertSeq = delta.seq
			treeBuilt = true
			return &tree
		}, nil)
	}
	s.hostNameIndex = core.NewMemoFunc(cx, func() map[string]hostNameEntry {
		return buildHostNameIndex(s.Hosts.Get())
	}, nil)
	s.remoteHostsMemo = core.NewMemoFunc(cx, func() remoteHostsSnapshot {
		return buildRemoteHostsSnapshot(s.RemoteSessions.Get(), s.ServerInfo.Get().ServerID)
	}, nil)
	s.projectNames = core.NewMemoFunc(cx, func() map[string]string {
		projects := s.Projects.Get()
		if len(projects) == 0 {
			return nil
		}
		m := make(map[string]string, len(projects))
		for i := range projects {
			if _, exists := m[projects[i].ID]; !exists {
				m[projects[i].ID] = projects[i].Name
			}
		}
		return m
	}, nil)
	s.Browser = newBrowserState(s)
	s.Browser.watch(cx)
	s.Chat = newChatUXState(cx, s)
	s.Outbox = newOutboxState(cx, s)
	s.Shares = newShareInState(cx, s)
	s.ViewedFiles = newFileCacheState(cx, s, opts.CacheViewedFiles || mobile.IsAvailable(cx))
	s.DiffReview = newDiffReviewState(cx, s)
	s.ReviewNotes = newReviewNotesState(cx, s)
	s.Boards = newBoardsState(cx, s)
	s.Bots = newBotsState(cx, s)
	s.StudioCompany = newStudioCompanyState(cx, s)
	s.Compaction = newCompactionState(cx)
	s.Titles = newTitlesState(cx, s)
	s.Reviews = newReviewsState(cx, s)
	s.Prompts = newPromptsState(cx, s)
	s.Improver = newPromptImprover(cx, s)
	s.GitRecovery = newGitRecoveryState(cx, s)
	s.Ship = newShipState(cx, s)
	s.GitHistory = newGitHistoryState(cx, s)
	s.Slot = newAttentionSlotState(cx, s)
	s.initTaskRecords()
	s.ScriptRuns = core.NewMemoFunc(cx, func() []protocol.ScriptStatus { return scriptRuns(s.WorkspaceScripts.Get()) }, func(a, b []protocol.ScriptStatus) bool { return reflect.DeepEqual(a, b) })
	s.Home = newHomeState(cx, s)
	s.initRemoteSessions(cx)
	// Work that ends while no list shows it still ends, so the workspace's next turn does not take the place of the one before.
	cx.Effect(func() { s.Home.workStarts.Get() })

	// Hydrate persisted remote hosts beside the local host.
	if opts.InitialAppearance != "" {
		_ = s.AppearancePref.Set(opts.InitialAppearance)
	}
	if raw := strings.TrimSpace(s.RemoteHostsPref.Get()); raw != "" {
		if saved := decodeSavedHosts(raw); len(saved) > 0 {
			all := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
			for _, h := range saved {
				if !h.IsLocal && h.ID != "" {
					s.restoreHostCredential(&h)
					all = append(all, h)
				}
			}
			s.Hosts.Set(all)
		}
	}

	dir := cx.DataDir()
	if dir != "" {
		dir = filepath.Join(dir, "kaji-controller-tailnet")
	}
	if opts.Tailnet != nil {
		s.Tailnet = opts.Tailnet
	} else {
		s.Tailnet = tailnet.New(dir, "kaji-controller", nil)
	}
	s.lastHost = core.NewPersisted(cx, "kaji.lastHost", "", core.PersistOptions{})
	if s.lastHost.GetUntracked() == "" {
		// Before, only a Tailscale host was remembered, under its own key.
		if id := core.NewPersisted(cx, "kaji.lastTailnetHost", "", core.PersistOptions{}).GetUntracked(); id != "" {
			_ = s.lastHost.Set(id)
		}
	}
	if opts.Tailnet == nil {
		go func() {
			if err := s.Tailnet.Resume(); err != nil && dir != "" {
				cx.Post(func() { s.NotifyError(err.Error()) })
			}
		}()
	}
	s.initAttention(cx)
	s.watchLost(cx)
	s.retryStopped(cx)
	s.checkAfterWake(cx)

	s.Shell = newShellUIState(cx, s)
	s.watchReading(cx)
	s.watchTerminalDesk(cx)
	s.Control = newControlState(cx, s)
	s.ContentSearch = newContentSearchState(cx, s)
	s.SessionFiles = newSessionFilesState(cx, s)
	s.Resources = newResourcesState(cx, s)
	s.Nodes = newNodesState(cx, s)
	s.Push = &PushState{app: s}
	s.RemoteDesktop = newRemoteDesktopState(cx, s)
	s.Cleanup = newWorkspaceCleanupState(cx, s)
	s.SessionMove = newSessionMoveState(cx, s)
	s.Mirror = newMirrorState(cx, s)
	s.Deploys = newDeployState(cx, s)
	s.Translations = newTranslationsState(cx, s)
	s.initSessionSplit(cx)
	s.initLocalUpdate(cx)
	s.initCloudflare(cx)
	s.initLocalVoice(cx)
	if opts.Tailnet == nil {
		s.Live = newLiveState(cx, s)
	}
	s.watchDictation(cx)

	cx.Cleanup(func() {
		s.shutdown()
	})

	// A native phone or tablet controls a computer. With no configured endpoint it goes back to the paired computer it used last, and lets the user pick one when there is none, instead of dialing the device's own loopback address or starting a local daemon.
	if cx.Env().Idiom() == core.IdiomPhone || cx.Env().Idiom() == core.IdiomTablet {
		endpoint := opts.DaemonURL
		if endpoint == "" {
			endpoint = sameOriginDaemonURL()
		}
		hosts := s.Hosts.GetUntracked()
		if endpoint == "" {
			s.Hosts.Set(hosts[1:])
			s.ActiveHostID.Set("")
			s.ConnStatus.Set("disconnected")
			for _, h := range hosts[1:] {
				if h.ID == s.lastHost.GetUntracked() && h.canReconnect() {
					// Set here, not when the dial starts, so the list of computers does not flash first.
					s.ActiveHostID.Set(h.ID)
					s.ConnStatus.Set("connecting")
					go s.ConnectHost(h)
					break
				}
			}
		} else {
			host := hosts[0]
			host.Name = locales.CampusHost(cx)
			host.URL = endpoint
			s.Hosts.Set(append([]HostEntry{host}, hosts[1:]...))
			go s.ConnectHost(host)
		}
		// The other computers are looked for whether or not this one answers.
		s.SyncBackgroundHosts()
	} else {
		// This computer is named in the interface's language, and again when the language changes.
		cx.Effect(func() {
			name := locales.HostLocal(cx)
			hosts := slices.Clone(s.Hosts.GetUntracked())
			if len(hosts) > 0 && hosts[0].ID == "local" && hosts[0].Name != name {
				hosts[0].Name = name
				s.Hosts.Set(hosts)
			}
		})
		go s.bootstrap()
	}
	return s
}

func (s *AppState) shutdown() {
	s.mu.Lock()
	s.closed = true
	if s.Tailnet != nil && s.opts.Tailnet == nil {
		defer s.Tailnet.Close()
	}
	s.reconnectSeq++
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
	s.shutdownHostExt()
	if ld != nil {
		ld.Close()
	}
}

func (s *AppState) bootstrap() {
	if s.opts.Host != nil {
		s.ConnectHost(*s.opts.Host)
		return
	}
	s.ConnectHost(HostEntry{ID: "local", Name: "Local", IsLocal: true})
}

// localDaemonURL is the address of this computer's daemon, which it starts first when the app runs its own; a start that failed runs again for the next dial. Dials that overlap start one daemon, and one that is no longer wanted starts none and gets "".
func (s *AppState) localDaemonURL(seq uint64) (string, error) {
	if s.opts.DaemonURL != "" {
		return s.opts.DaemonURL, nil
	}
	if s.opts.AutoStartLocal && localdaemon.Supported() {
		s.launchMu.Lock()
		defer s.launchMu.Unlock()
		if s.launchedURL == "" && s.dialing(seq) {
			launched, err := s.launchLocalDaemon(true)
			if err != nil {
				errtrack.Failure("local daemon did not start", err)
				return "", err
			}
			s.launchedURL = launched
		}
		return s.launchedURL, nil
	}
	return nonEmptyString(sameOriginDaemonURL(), "ws://127.0.0.1:6767/ws"), nil
}

// dialing reports whether dial seq is still the last one asked for.
func (s *AppState) dialing(seq uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.reconnectSeq == seq
}

func (s *AppState) Client() *client.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// HostClient is the connection to the host hostID, or nil while the app has none to it.
func (s *AppState) HostClient(hostID string) *client.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil || s.clientHostID != hostID {
		return nil
	}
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

// ConnectHost connects to the given daemon host (over the embedded Tailscale node with Noise NK encryption when it was paired that way) and hydrates initial state, automatically reconnecting with jittered exponential backoff on drop.
func (s *AppState) ConnectHost(host HostEntry) {
	s.connectHostAttempt(host, 0)
}

func (s *AppState) resetLiveTerminalsLocked(hostID string, sameHost bool) []*LiveTerminal {
	if !sameHost {
		s.pendingReattachHost = ""
		s.pendingReattachTerms = make(map[string]struct{})
	} else if len(s.liveTerms) > 0 {
		if s.pendingReattachHost != hostID {
			s.pendingReattachHost = hostID
			s.pendingReattachTerms = make(map[string]struct{})
		}
		for id := range s.liveTerms {
			s.pendingReattachTerms[id] = struct{}{}
		}
	}
	terms := make([]*LiveTerminal, 0, len(s.liveTerms))
	for _, lt := range s.liveTerms {
		terms = append(terms, lt)
	}
	s.liveTerms = make(map[string]*LiveTerminal)
	s.attachingTerms = make(map[string]bool)
	return terms
}

func closeLiveTerminals(terms []*LiveTerminal) {
	for _, lt := range terms {
		if lt.Session != nil {
			_ = lt.Session.Close()
		}
		if lt.Conn != nil {
			_ = lt.Conn.Close()
		}
	}
}

func (s *AppState) connectHostAttempt(host HostEntry, attempt int) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.reconnectSeq++
	seq := s.reconnectSeq
	if s.repairing != nil && *s.repairing != host {
		s.repairing = nil
	}
	old := s.client
	s.client = nil
	sameHost := s.clientHostID == host.ID || s.pendingReattachHost == host.ID
	staleTerms := s.resetLiveTerminalsLocked(host.ID, sameHost)
	s.mu.Unlock()
	closeLiveTerminals(staleTerms)
	if old != nil {
		_ = old.Close()
	}

	// Pick up a changed local listen address after an out-of-band CLI swap/restart.
	if host.IsLocal && host.URL != "" && s.opts.DaemonURL == "" && attempt > 0 {
		if fresh := localdaemon.Running(s.DaemonHome()); fresh != "" && fresh != host.URL {
			host.URL = fresh
			s.Scope.Post(func() {
				hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
				if len(hosts) > 0 && hosts[0].ID == "local" {
					hosts[0].URL = fresh
					s.Hosts.Set(hosts)
				}
			})
		}
	}

	shown := host // host.URL is still filled in below, while the interface runs this
	s.Scope.Post(func() {
		// Dials run on their own goroutines, so an older one can get here after the one that replaced it.
		if seq < s.shownDial {
			return
		}
		if s.ActiveHostID.GetUntracked() != shown.ID {
			s.Scope.Batch(func() {
				s.ConnHelp.Set("")
				s.ConnError.Set("")
				s.RefusedHostID.Set("")
				s.Home.directoryReady = false
				s.swapHostLists(shown.ID)
				s.StudioCompany.reset()
				s.clearHostChoices()
				s.hostAhead.Set(0)
				s.leaveSSHJoin()
				s.ActiveHostID.Set(shown.ID)
				s.SyncBackgroundHosts()
			})
		}
		s.PairingOffer.Set(nil)
		s.PairingLink.Set("")
		s.dialed.Set(shown)
		s.shownDial = seq
		s.connStopped = false
		if attempt == 0 {
			s.sshJoinDialing(host.ID)
		}
		// While the app keeps trying by itself, a failure stays on screen with its reason until the host answers.
		if attempt == 0 || s.ConnStatus.GetUntracked() != "error" {
			s.ConnStatus.Set("connecting")
		}
	})

	if host.IsLocal && host.URL == "" {
		url, err := s.localDaemonURL(seq)
		if err != nil {
			s.Scope.Post(func() { s.connFailed(seq, "", err.Error(), attempt, false) })
			return
		}
		if url != "" {
			s.Scope.Post(func() {
				hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
				if len(hosts) > 0 && hosts[0].ID == "local" {
					hosts[0].URL = url
					s.Hosts.Set(hosts)
				}
			})
		}
		if !s.dialing(seq) {
			return
		}
		host.URL = url
	}

	dialURL, dialErr := s.resolveDialURL(host)
	if dialErr != nil {
		s.Scope.Post(func() {
			if errors.Is(dialErr, errHostNeedsPairing) {
				help := locales.ConnRelayRemoved(s.Scope, host.Name)
				s.connFailed(seq, help, help, attempt, false)
				return
			}
			s.connFailed(seq, "", dialReason(dialErr), attempt, false)
			if s.shownDial == seq {
				s.sshJoinFailed(host, "", dialErr, dialErr)
			}
		})
		return
	}
	if lan := lanHost(dialURL); lan != "" && host.Transport != protocol.SessionTransportTailscale && !s.localNetworkAllowed() {
		s.Scope.Post(func() {
			s.RefusedHostID.Set("")
			help := locales.ConnLocalNetworkDenied(s.Scope, lan)
			s.connFailed(seq, help, help, attempt, true)
		})
		s.scheduleReconnect(host, seq, attempt+1)
		return
	}

	// What the host still sent when the app left it is not put among the lists of the next one.
	onHost := func(fn func()) {
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() == host.ID {
				fn()
			}
		})
	}
	var cl *client.Client
	cl = client.New(client.Options{
		URL:        dialURL,
		ClientType: protocol.ClientDesktop,
		AuthToken:  s.authTokenFor(host, dialURL),
		Dialer:     s.tailnetDialer(host),
		ClientName: deviceName(),
		Platform:   runtime.GOOS,
	}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			switch sm.Type {
			case protocol.MsgSessionPreferencesEvent:
				var prefs protocol.SessionPreferences
				if json.Unmarshal(sm.Data, &prefs) == nil {
					s.Scope.Post(func() { s.Chat.receivePreferences(cl, prefs) })
				}
			case protocol.MsgProviderSettingsChanged:
				s.Scope.Post(func() {
					if s.Client() == cl {
						s.refreshProviderSettings(cl)
					}
				})
			default:
				s.handleHostExtEvent(sm)
			}
		},
		OnServerInfo: func(info protocol.ServerInfoPayload) {
			s.adoptIssuedCredential(host, info.IssuedCredential)
			onHost(func() { s.ServerInfo.Set(info) })
		},
		OnProjectUpdate: func(p protocol.Project) {
			s.Scope.Post(func() { s.upsertProject(p) })
		},
		OnWorkspaceUpdate: func(w protocol.Workspace) {
			onHost(func() {
				s.upsertWorkspace(w)
				s.refreshSelectedWorkspaceRecovery(w.ID)
			})
		},
		OnWorkspaceSetupProgress: func(ev protocol.WorkspaceSetupProgress) {
			s.Scope.Post(func() { s.setWorkspaceSetup(ev.WorkspaceID, ev.WorkspaceSetupSnapshot) })
		},
		OnLabelUpdate: func(l protocol.WorkspaceLabel) {
			onHost(func() { s.upsertLabel(l) })
		},
		OnSessionUpdate: func(a protocol.SessionSnapshot) {
			onHost(func() {
				s.noteHostClock(a)
				s.upsertSession(a)
			})
		},
		OnSessionDeleted: func(id string) {
			s.Scope.Post(func() { s.removeSession(id) })
		},
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			s.Scope.Post(func() { s.applyStreamEvent(ev) })
		},
		OnTerminalUpdate: func(ti protocol.TerminalInfo) {
			s.Scope.Post(func() {
				switch {
				case s.ActiveHostID.GetUntracked() != host.ID:
				case ti.Active:
					s.upsertTerminal(ti)
				default:
					s.terminalEnded(ti)
				}
			})
		},
		OnScriptUpdate: func(st protocol.ScriptStatus) {
			s.Scope.Post(func() {
				if s.ActiveHostID.GetUntracked() == host.ID {
					s.noteScriptRun(st)
					s.upsertScript(st)
				}
			})
		},
		OnScheduleUpdate: func(sc protocol.Schedule) {
			onHost(func() { s.upsertSchedule(sc) })
		},
		OnCheckoutStatus: func(cwd string, status protocol.CheckoutStatus) {
			s.Scope.Post(func() {
				s.noteCheckoutStatus(cwd, status)
				s.noteFolderRepository(cwd, status)
				ws, folder := s.GitWorkspace(), s.SelectedWorkspace()
				if ws == nil {
					return
				}
				if filepath.Clean(ws.Cwd) == filepath.Clean(cwd) {
					// A chosen repository that stopped being one is not shown as a folder without git: the refresh finds out and goes back to the list.
					if s.ActiveRepository() == "" || isRepositoryRoot(status) {
						s.setCheckoutStatus(status)
					}
					s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
				} else if filepath.Clean(folder.Cwd) == filepath.Clean(cwd) {
					// The files, the scripts and the list of repositories are the folder's.
					s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
				}
			})
		},
		OnWorkflowUpdate: func(run protocol.WorkflowRun) {
			s.Scope.Post(func() { s.UpsertWorkflowRun(run) })
		},
		OnFileUpdate: func(ev protocol.FileUpdatePayload) {
			s.Scope.Post(func() { s.applyFileUpdate(ev) })
		},
		OnUsageUpdate: func(snap protocol.UsageSnapshot) {
			s.Scope.Post(func() {
				if s.Client() == cl {
					s.UpsertUsageSnapshot(snap)
				}
			})
		},
		OnBotChanged: func(ev protocol.BotChangedEvent) {
			s.Scope.Post(func() { s.Bots.ApplyBotChanged(ev) })
		},
		OnBotItemChanged: func(item protocol.BotItem) {
			s.Scope.Post(func() { s.Bots.ApplyItemChanged(item) })
		},
		OnBotGroupChanged: func(ev protocol.BotGroupChangedEvent) {
			s.Scope.Post(func() { s.Bots.ApplyGroupChanged(ev) })
		},
		OnBotGroupMessage: func(msg protocol.BotGroupMessage) {
			s.Scope.Post(func() { s.Bots.ApplyGroupMessage(msg) })
		},
		OnBotSuggestionChanged: func(sug protocol.BotSuggestion) {
			s.Scope.Post(func() { s.Bots.ApplySuggestionChanged(sug) })
		},
		OnKilnProgress: func(ev protocol.KilnProgressEvent) {
			s.dispatchKilnProgress(ev)
		},
		OnGoogleWorkConnectDone: func(ev protocol.GoogleWorkConnectDoneEvent) {
			s.dispatchGoogleWorkConnectDone(ev)
		},
		OnBrowserCommand: func(cmd protocol.BrowserCommand) {
			s.Scope.Post(func() {
				cp := cmd
				s.ActiveBrowserCmd.Set(&cp)
				if cmd.Action == "navigate" && cmd.URL != "" {
					s.BrowserURL.Set(cmd.URL)
					s.ActivePane.Set(PaneBrowser)
				}
			})
		},
		OnCreationUpdate: func(snap protocol.CreationSnapshot) {
			s.Scope.Post(func() { s.applyCreationUpdate(snap) })
		},
		OnSessionAttention: func(ev protocol.SessionAttentionEvent) {
			s.Scope.Post(func() { s.handleSessionAttention(ev) })
		},
		OnTerminalAttention: func(ev protocol.TerminalAttentionEvent) {
			s.Scope.Post(func() {
				s.onTerminalAttention(ev)
				s.handleTerminalAttention(ev)
			})
		},
		OnPluginsChanged: func(list []protocol.PluginManifest) {
			s.Scope.Post(func() {
				s.pluginPushes++
				s.Plugins.Set(list)
			})
		},
		OnPluginNotification: func(n protocol.PluginNotification) {
			s.Scope.Post(func() { s.Toasts.Show(ui.ToastContent{Title: n.Title, Description: n.Body}) })
		},
		OnBrowserAutomation: func(req protocol.BrowserAutomationRequest) {
			s.Scope.Post(func() { s.Browser.handleAutomation(req) })
		},
		OnDisconnect: func(err error) {
			s.Scope.Post(func() {
				// The host the app leaves hangs up after the next one is dialed.
				if s.shownDial != seq {
					return
				}
				s.ConnStatus.Set("disconnected")
				if err != nil {
					s.ConnError.Set(err.Error())
				}
			})
			s.scheduleReconnect(host, seq, 1)
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := cl.Connect(ctx)
	cancel()
	s.upgradeHost(host, cl, err)
	if err != nil {
		var mismatch *protocol.ProtocolMismatchError
		refusedID := ""
		refused := !errors.As(err, &mismatch) && helloRefused(err)
		if !host.IsLocal && host.Transport != HostTransportSSH && refused {
			refusedID = host.ID
		}
		// The computer keeps the pairing it had when it does not take the new code, and an SSH host the password it had.
		restore := (refusedID != "" || host.Transport == HostTransportSSH && refused) && s.abandonPairing(host, seq)
		cause := s.sshFailure(host, err)
		stop := dialNeedsUser(host, err, cause)
		s.Scope.Post(func() {
			if s.shownDial != seq {
				return
			}
			help := cmp.Or(s.protocolHelp(host, err), s.sshHelp(host, cause), s.anyTLSHelp(host, cause))
			s.connFailed(seq, help, dialReason(cause), attempt, !stop)
			s.RefusedHostID.Set(refusedID)
			s.sshJoinFailed(host, help, err, cause)
			s.offerSSHSetup(host)
			if saved, ok := s.savedHost(host.ID); restore && ok && saved != host {
				go s.ConnectHost(saved)
			}
		})
		if !restore && !stop {
			s.scheduleReconnect(host, seq, attempt+1)
		}
		return
	}
	s.subscribeSessionEvents(cl)

	s.mu.Lock()
	if s.closed || s.reconnectSeq != seq {
		s.mu.Unlock()
		_ = cl.Close()
		return
	}
	s.client = cl
	s.clientHostID = host.ID
	s.mu.Unlock()
	s.Browser.registerBrowserHost(cl)

	// Before the connected status lets a waiting daemon update go ahead, find out whether it still applies to the daemon that answers now.
	var ld *localdaemon.Handle
	if host.IsLocal {
		if h := s.localHandle(); h != nil && h.Refresh() == nil {
			ld = h
		}
	}
	s.Scope.Post(func() {
		if s.Client() != cl {
			return
		}
		// A computer that is only linked to another one is not saved, so the next start could not dial it.
		if _, saved := s.savedHost(host.ID); saved && s.lastHost != nil && !host.IsLocal && s.lastHost.GetUntracked() != host.ID {
			_ = s.lastHost.Set(host.ID)
		}
		s.Chat.connectPreferences(cl)
		s.ConnStatus.Set("connected")
		s.ConnError.Set("")
		s.ConnHelp.Set("")
		s.RefusedHostID.Set("")
		s.ConnGen.Set(s.ConnGen.GetUntracked() + 1)
		s.sshJoinConnected(host.ID)
		s.resubscribeOpenFiles()
		s.loadSelection()
		// From here, as the chats opened on this host are only known once the app has turned to it.
		go s.restoreTimelineSync(cl)
	})
	if host.IsLocal {
		if ld != nil {
			mode, pid, current := string(ld.Mode()), ld.PID(), ld.PendingUpdate() == nil
			s.Scope.Post(func() {
				s.Lifecycle.Mode.Set(mode)
				s.Lifecycle.PID.Set(pid)
				if up := s.Lifecycle.Updates.Current.GetUntracked(); current && up.release == nil && up.Phase == UpdateWaiting {
					s.Lifecycle.Updates.Current.Set(DaemonUpdate{})
				}
			})
		}
		s.RefreshDaemonStatus()
	}
	s.sendHeartbeat()
	s.RefreshAll()
	s.afterHostConnected(cl)
}

func (s *AppState) scheduleReconnect(host HostEntry, seq uint64, attempt int) {
	maxBackoff := 15 * time.Second
	if host.IsLocal || host.ID == "local" {
		maxBackoff = 5 * time.Second
	}
	shift := min(max(attempt-1, 0), 4)
	base := time.Duration(1<<shift) * time.Second
	if base > maxBackoff {
		base = maxBackoff
	}
	// Equal jitter in [base/2, base] matching Paseo's reconnect backoff.
	delay := base/2 + time.Duration(rand.Int64N(int64(base/2)+1))
	s.mu.Lock()
	s.retrySeq = max(s.retrySeq, seq)
	s.mu.Unlock()
	time.AfterFunc(delay, func() {
		s.mu.Lock()
		ok := !s.closed && s.reconnectSeq == seq
		s.mu.Unlock()
		if ok {
			s.connectHostAttempt(host, attempt)
		}
	})
}

// RefreshAll fetches directory, sessions, providers, commands, schedules, plugins, and config from the connected daemon. It may be called from any goroutine: connection and action goroutines call it, so the signal reads it starts from run on the graph goroutine through Scope.Post.
func (s *AppState) RefreshAll() {
	s.RefreshAllThen(func() {})
}

// RefreshAllThen is RefreshAll, and runs done on the graph goroutine once the daemon has answered or given up, at once while none is connected.
func (s *AppState) RefreshAllThen(done func()) {
	s.Scope.Post(func() { s.refreshAll(done) })
}

func (s *AppState) refreshAll(done func()) {
	cl := s.Client()
	if cl == nil {
		done()
		return
	}
	cmdProvider := s.ComposerProvider.GetUntracked()
	cmdCwd := s.selectedWorkspaceCwdUntracked()
	wsSince := s.workspaceWrites.count.Load()
	agSince := s.sessionWrites.count.Load()
	plugSince := s.pluginPushes
	providersSince, providerReads := s.providerPushes, s.providerReads
	s.LoadSessionPRRefs()
	s.loadRunningScripts(cl)
	s.loadSubagents(cl)
	go func() {
		// What the app cannot do without has its own time each, so that one slow answer does not take it from the others.
		dirCtx, dirCancel := context.WithTimeout(context.Background(), s.directoryLimit)
		projects, sessions, projErr := s.syncDirectory(dirCtx, cl)
		dirCancel()
		agErr := projErr
		wsCtx, wsCancel := context.WithTimeout(context.Background(), s.directoryLimit)
		workspaces, wsErr := cl.ListWorkspaces(wsCtx, true)
		wsCancel()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		labels, lblErr := cl.ListLabels(ctx)
		provs, provErr := cl.ListProviders(ctx)
		cmds, cmdErr := cl.ListCommandsFor(ctx, cmdProvider, cmdCwd)
		scheds, schedErr := cl.ListSchedules(ctx)
		plugs, plugErr := cl.ListPlugins(ctx)
		cfg, cfgErr := cl.GetDaemonConfig(ctx)

		s.Scope.Post(func() {
			defer done()
			if s.Client() != cl {
				return
			}
			s.Scope.Batch(func() {
				if projErr == nil {
					s.Projects.Set(projects)
				}
				if wsErr == nil {
					merged := s.mergeWorkspaceSnapshot(workspaces, wsSince)
					known := map[string]protocol.Workspace{}
					for _, w := range s.Workspaces.GetUntracked() {
						known[w.ID] = w
					}
					s.Workspaces.Set(merged)
					for _, w := range merged {
						if prev, ok := known[w.ID]; ok {
							s.noteWorktreeRemoval(&prev, w)
						} else {
							s.noteWorktreeRemoval(nil, w)
						}
					}
				}
				if projErr == nil && wsErr == nil {
					s.Home.directoryLoaded()
				}
				if lblErr == nil {
					s.Labels.Set(labels)
				}
				if agErr == nil {
					// Merge with live pushed snapshots so a slower ListSessions RPC never clobbers
					// newer PendingPermissions / status updates received via OnSessionUpdate.
					existing := make(map[string]protocol.SessionSnapshot)
					for _, cur := range s.Sessions.GetUntracked() {
						existing[cur.ID] = cur
					}
					merged := make([]protocol.SessionSnapshot, 0, len(sessions))
					for _, fetched := range sessions {
						if s.trackVoiceSession(fetched) {
							continue
						}
						fetched = s.stripResolvedPermissions(fetched)
						if cur, ok := existing[fetched.ID]; ok {
							cur = s.stripResolvedPermissions(cur)
							staleFetched := cur.Sequence > fetched.Sequence ||
								(fetched.Sequence == cur.Sequence && fetched.Status == protocol.SessionStatusRunning &&
									(len(cur.PendingPermissions) > len(fetched.PendingPermissions) || len(cur.PendingQuestions) > len(fetched.PendingQuestions)))
							if staleFetched {
								merged = append(merged, cur)
								continue
							}
						}
						merged = append(merged, fetched)
					}
					s.sessionLists++
					s.Sessions.Set(s.mergeSessionSnapshot(merged, agSince))
				}
				if provErr == nil && len(provs) > 0 && providersSince == s.providerPushes {
					s.setProviders(provs, providerReads)
				}
				if cmdErr == nil {
					s.Commands.Set(cmds)
				}
				if schedErr == nil {
					s.Schedules.Set(scheds)
				}
				if plugErr == nil && s.pluginPushes == plugSince {
					s.Plugins.Set(plugs)
				}
				if cfgErr == nil && providersSince == s.providerPushes {
					s.applyDaemonConfigRead(cfg)
				}
				// No workspace is selected for the user: without one Home shows (HomeShown), which is where the app lands and where a task dispatched with dispatch.send.stay leaves the user.
			})
			switch {
			case errors.Is(projErr, context.DeadlineExceeded) || errors.Is(wsErr, context.DeadlineExceeded):
				s.retryRefresh(cl)
			case projErr == nil && wsErr == nil:
				s.refreshRetry = refreshRetry{}
			}
			// Messages written while the host was away go out now that the sessions and workspaces their files upload into are known.
			if agErr == nil && wsErr == nil {
				s.Outbox.Flush(s.ActiveHostID.GetUntracked())
			}
			// Rehydrate files, git status, diff, scripts, and terminals for the selected workspace after reconnect.
			if wsErr == nil {
				if wsID := s.SelectedWorkspaceID.GetUntracked(); wsID != "" {
					if ws := s.workspaceByID(wsID); ws != nil {
						s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
					}
				} else if s.hasPendingReattachTerms() {
					s.reattachHostTerminals(cl)
				}
			}
			if len(s.UsageSnapshots.GetUntracked()) == 0 {
				s.RefreshUsage(false)
			}
		})

		// Load historical sessions, tunnels/hub/profiles, workflows, and usage asynchronously
		// so core UI hydration (providers, workspaces, sessions) completes in milliseconds.
		go func() {
			sctx, scancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer scancel()
			sessions, err := cl.ListProviderSessions(sctx, "")
			if err != nil {
				return
			}
			s.Scope.Post(func() {
				if s.Client() == cl {
					s.ProviderSessions.Set(sessions)
				}
			})
		}()
		s.RefreshTunnelsAndHub()
		s.RefreshWorkflows()
		s.Scope.Post(s.Prompts.Refresh)
		s.Scope.Post(s.LoadRules)
		s.Scope.Post(s.Bots.Refresh)
	}()
}

// refreshRetry is the repeat of a refresh that failed for want of time (UI goroutine).
type refreshRetry struct {
	cl      *client.Client // the connection it is for
	waiting bool
	delay   time.Duration // the wait before the next one
}

// retryRefresh repeats a refresh whose directory or workspaces did not arrive in time, doubling the wait from 1s to 30s while the same connection holds. However many refreshes fail, one repeat waits. A refusal is not repeated, as the daemon would give it again.
func (s *AppState) retryRefresh(cl *client.Client) {
	r := &s.refreshRetry
	if r.cl != cl {
		*r = refreshRetry{cl: cl, delay: time.Second}
	}
	if r.waiting || !cl.Connected() {
		return
	}
	r.waiting = true
	delay := r.delay
	r.delay = min(delay*2, 30*time.Second)
	time.AfterFunc(delay, func() {
		s.Scope.Post(func() {
			// Another refresh may have read everything meanwhile, or the connection was replaced.
			if r.cl != cl || !r.waiting {
				return
			}
			r.waiting = false
			if s.Client() == cl && cl.Connected() {
				s.refreshAll(func() {})
			}
		})
	})
}

// TimelineSignal returns (creating if needed) the reactive timeline slice for a session.
func (s *AppState) TimelineSignal(sessionID string) *core.Signal[[]protocol.TimelineRow] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sig, ok := s.timelines[sessionID]; ok {
		return sig
	}
	sig := core.NewSignalFunc(s.Scope, []protocol.TimelineRow(nil), nil)
	s.timelines[sessionID] = sig
	return sig
}

// selectedWorkspaceCwdUntracked returns the selected workspace's directory without tracking. Connection goroutines use it: a tracked Get off the UI goroutine subscribes whatever computation the UI is running and corrupts its subscriber lists.
func (s *AppState) selectedWorkspaceCwdUntracked() string {
	id := s.SelectedWorkspaceID.GetUntracked()
	if id == "" {
		return ""
	}
	list := s.Workspaces.GetUntracked()
	if idx := s.wsIdx.findWorkspace(list, id); idx >= 0 {
		return list[idx].Cwd
	}
	return ""
}

// selectedWorkspaceRef returns a read-only pointer into the current Workspaces slice without copying the struct to the heap (tracked). Callers must never mutate the returned struct.
func (s *AppState) selectedWorkspaceRef() *protocol.Workspace {
	id := s.SelectedWorkspaceID.Get()
	if id == "" {
		return nil
	}
	list := s.Workspaces.Get()
	if idx := s.wsIdx.findWorkspace(list, id); idx >= 0 {
		return &list[idx]
	}
	return nil
}

// SelectedWorkspace returns the currently selected workspace (tracked).
func (s *AppState) SelectedWorkspace() *protocol.Workspace {
	if ws := s.selectedWorkspaceRef(); ws != nil {
		cp := *ws
		return &cp
	}
	return nil
}

// SelectedSession returns the currently selected session (tracked).
func (s *AppState) SelectedSession() *protocol.SessionSnapshot {
	id := s.SelectedSessionID.Get()
	if id == "" {
		return nil
	}
	list := s.Sessions.Get()
	if idx := s.sessionIdx.findSession(list, id); idx >= 0 {
		cp := list[idx]
		return &cp
	}
	return nil
}

// ProjectName returns the name of project id on the active host, "" for none (tracked).
func (s *AppState) ProjectName(id string) string {
	if id == "" {
		return ""
	}
	if s.projectNames != nil {
		return s.projectNames.Get()[id]
	}
	projects := s.Projects.Get()
	for i := range projects {
		if projects[i].ID == id {
			return projects[i].Name
		}
	}
	return ""
}

// ChildSessionsOf returns the non-archived, non-side-chat sessions whose ParentSessionID equals parentID (tracked).
func (s *AppState) ChildSessionsOf(parentID string) []protocol.SessionSnapshot {
	if parentID == "" {
		return nil
	}
	if s.sessionTree != nil {
		ix := s.sessionTree.Get()
		sp, ok := ix.childSpan[parentID]
		if !ok {
			return nil
		}
		var out []protocol.SessionSnapshot
		for idx := sp.head; idx >= 0; idx = ix.childNext[idx] {
			a := &ix.sessions[idx]
			if !a.Archived && a.SideChatOf == "" {
				out = append(out, *a)
			}
		}
		return out
	}
	sessions := s.Sessions.Get()
	var out []protocol.SessionSnapshot
	for i := range sessions {
		a := &sessions[i]
		if a.ParentSessionID == parentID && !a.Archived && a.SideChatOf == "" {
			out = append(out, *a)
		}
	}
	return out
}

// TimelineStreamCounters reports the latest streaming mutation counters for sessionID when rows matches the last applyStreamEvent slice header.
func (s *AppState) TimelineStreamCounters(sessionID string, rows []protocol.TimelineRow) (applySeq, promptSeq, todoSeq uint64, ok bool) {
	meta := s.timelineMeta[sessionID]
	if meta == nil || meta.slicePtr != sliceDataPtr(rows) || meta.sliceLen != len(rows) {
		return 0, 0, 0, false
	}
	return meta.applySeq, meta.promptSeq, meta.todoSeq, true
}

// ActiveHostName names the active host: a paired or hub host by its name, the local daemon as Local (tracked).
func (s *AppState) ActiveHostName() string {
	id := s.ActiveHostID.Get()
	for _, h := range s.Hosts.Get() {
		if h.ID == id {
			return h.Name
		}
	}
	for _, h := range s.HubHosts.Get() {
		if h.ID == id {
			return h.Name
		}
	}
	return locales.HostLocal(s.Scope)
}

// SelectWorkspace switches active workspace and loads its sessions, files, git status/diff, commits, scripts, and terminals.
func (s *AppState) SelectWorkspace(wsID string) {
	prevWS := s.SelectedWorkspaceID.GetUntracked()
	var ws protocol.Workspace
	var hasWS bool
	var foundSession string

	s.Scope.Batch(func() {
		if s.Shell != nil && s.CompactLayout.GetUntracked() {
			// A phone opens the conversation, whatever lay over it or was open beside it.
			s.Shell.leaveOverlays()
			s.ActivePane.Set(PaneChat)
		}
		s.SelectedWorkspaceID.Set(wsID)
		s.TrackWorkspaceTab(wsID)
		s.ActiveNav.Set(NavWorkspace)

		if prevWS != wsID {
			s.swapWorkspaceSession(prevWS, wsID)
		}

		wsList := s.Workspaces.GetUntracked()
		if idx := s.wsIdx.findWorkspace(wsList, wsID); idx >= 0 {
			ws = wsList[idx]
			hasWS = true
		}
		if !hasWS {
			return
		}

		// Pick a session in this workspace if available.
		if preferred := s.Shell.preferredSession(wsID); preferred != "" {
			foundSession = preferred
		} else if s.wsSessionSummary != nil {
			idx := core.Untracked(s.Scope, s.wsSessionSummary.Get)
			if st, ok := idx.byWS[wsID]; ok && st.firstLiveIdx >= 0 && st.firstLiveIdx < len(idx.sessions) {
				foundSession = idx.sessions[st.firstLiveIdx].ID
			}
		} else {
			for _, a := range s.Sessions.GetUntracked() {
				if a.WorkspaceID == wsID && !a.Archived {
					foundSession = a.ID
					break
				}
			}
		}
		s.showSession(foundSession)
	})
	if !hasWS {
		return
	}
	if foundSession != "" {
		s.LoadTimeline(foundSession)
	}
	s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	s.RefreshWorkspaceEnv(ws.ID)
	s.RefreshComposerCommands()
	s.Prompts.Refresh()
	s.RefreshWorkspaceLifecycle(ws.ID)
}

// loadSelection reads what SelectWorkspace could not while the host was away: a workspace can be opened from the lists kept of a host that does not answer yet. refreshAll reads the rest.
func (s *AppState) loadSelection() {
	id := s.SelectedWorkspaceID.GetUntracked()
	if id == "" {
		return
	}
	s.RefreshWorkspaceEnv(id)
	s.RefreshWorkspaceLifecycle(id)
	s.Shell.resumeRestore(id)
}

// swapWorkspaceSession keeps what workspace prev shows and brings back what workspace next showed, "" for none.
func (s *AppState) swapWorkspaceSession(prev, next string) {
	s.Shell.saveWorkspaceSession(prev)
	// Clear workspace-scoped UI state so previous workspace files/diffs/comments/terminals never leak.
	if openFiles := s.OpenFiles.GetUntracked(); len(openFiles) > 0 {
		s.unsubscribeOpenFiles(openFiles)
		s.OpenFiles.Set(nil)
	}
	s.OpenFilePath.Set("")
	s.OpenFileContent.Set("")
	s.OpenFileOriginal.Set("")
	s.SelectedDiffPath.Set("")
	if len(s.WorkspaceScripts.GetUntracked()) > 0 {
		s.WorkspaceScripts.Set(nil)
	}
	s.ScriptsError.Set("")
	if len(s.Terminals.GetUntracked()) > 0 {
		s.Terminals.Set(nil)
	}
	s.ActiveTerminalID.Set("")
	if len(s.WorkspaceEnv.GetUntracked()) > 0 {
		s.WorkspaceEnv.Set(map[string]string{})
	}
	if len(s.WorkspaceSecrets.GetUntracked()) > 0 {
		s.WorkspaceSecrets.Set(nil)
	}
	if len(s.ForgeIssues.GetUntracked()) > 0 {
		s.ForgeIssues.Set(nil)
	}
	if len(s.WorkspaceFiles.GetUntracked()) > 0 {
		s.WorkspaceFiles.Set(nil)
	}
	if s.CheckoutStatus.GetUntracked() != nil {
		s.CheckoutStatus.Set(nil)
	}
	if s.FolderRepositories.GetUntracked().Cwd != "" {
		s.FolderRepositories.Set(protocol.FolderRepositories{})
	}
	if len(s.GitBranches.GetUntracked()) > 0 {
		s.GitBranches.Set(nil)
	}
	s.DiffReview.clear()
	s.GitHistory.clear()
	s.Shell.restoreWorkspaceSession(next)
}

// leaveWorkspace closes the selected workspace, which shows as it was left when it is opened again.
func (s *AppState) leaveWorkspace() {
	s.Scope.Batch(func() {
		if prev := s.SelectedWorkspaceID.GetUntracked(); prev != "" {
			s.SelectedWorkspaceID.Set("")
			s.swapWorkspaceSession(prev, "")
		}
		s.SelectedSessionID.Set("")
	})
}

// SelectSession switches to a specific session and fetches its authoritative timeline.
func (s *AppState) SelectSession(sessionID string) {
	provider := s.ComposerProvider.GetUntracked()
	s.Scope.Batch(func() { s.showSession(sessionID) })
	if sessionID != "" {
		s.LoadTimeline(sessionID)
	}
	if s.ComposerProvider.GetUntracked() != provider {
		s.RefreshComposerCommands()
	}
}

// showSession selects a session and gives the composer its settings.
func (s *AppState) showSession(sessionID string) {
	s.SelectedSessionID.Set(sessionID)
	if sessionID == "" {
		return
	}
	s.SelectedProfileID.Set("")
	list := s.Sessions.GetUntracked()
	idx := s.sessionIdx.findSession(list, sessionID)
	if idx < 0 {
		return
	}
	a := list[idx]
	if a.Provider != s.ComposerProvider.GetUntracked() {
		// What was chosen for another provider says nothing about this one.
		s.ComposerModel.Set("")
		s.ComposerMode.Set("default")
		s.ComposerThinking.Set("medium")
	}
	s.ComposerProvider.Set(a.Provider)
	if a.Model != "" {
		s.ComposerModel.Set(a.Model)
	}
	if a.Mode != "" {
		s.ComposerMode.Set(a.Mode)
	}
	if a.ThinkingOption != "" {
		s.ComposerThinking.Set(a.ThinkingOption)
	}
	s.ComposerOptions.Set(a.ProviderOptions)
}

// LoadTimeline makes the session's chat current: its latest whole turns on first open, a catch-up afterwards (see timeline_sync.go).
func (s *AppState) LoadTimeline(sessionID string) {
	if sessionID == "" {
		return
	}
	s.openTimeline(sessionID)
}

// RefreshWorkspaceSurface reloads files, git status, diff, commits, branches, scripts, and terminals for cwd. While a repository of the workspace's folder is chosen, git is read there and the rest in the folder, whichever of its folders cwd names. It may be called from any goroutine: building the diff request reads signals and memos, so that part runs on the graph goroutine through Scope.Post.
func (s *AppState) RefreshWorkspaceSurface(wsID, cwd, baseBranch string) {
	s.Scope.Post(func() { s.refreshWorkspaceSurface(wsID, cwd, baseBranch) })
}

func (s *AppState) refreshWorkspaceSurface(wsID, cwd, baseBranch string) {
	cl := s.Client()
	if cl == nil || cwd == "" {
		return
	}
	gitCwd, repository := cwd, ""
	if ws := s.SelectedWorkspace(); ws != nil && ws.ID == wsID {
		if repository = s.ActiveRepository(); repository != "" {
			cwd, baseBranch = ws.Cwd, ""
			gitCwd = s.GitWorkspace().Cwd
		} else if s.checkoutIDOf(protocol.Workspace{ID: wsID, Cwd: cwd}) != wsID {
			// Work in a repository ended after the user went back to the list.
			cwd, gitCwd, baseBranch = ws.Cwd, ws.Cwd, ws.BaseBranch
		}
	}
	diffReq, diffOK := s.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: gitCwd, BaseRef: baseBranch, IgnoreWhitespace: s.DiffIgnoreWhitespace.GetUntracked()})
	history := s.GitHistory.scope(gitCwd)
	scriptsAtStart := s.scriptRevision
	termsAtStart := s.terminalRevision
	// Each part is asked for and shown on its own, so that a slow one holds up no other. A part that fails leaves what showed before.
	read := func(ask func(ctx context.Context) (show func())) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			show := ask(ctx)
			s.Scope.Post(func() {
				if s.Client() == cl && s.SelectedWorkspaceID.GetUntracked() == wsID {
					show()
				}
			})
		}()
	}
	// readGit is read for what belongs to the checkout: an answer that comes after another repository of the folder was chosen is not about the one on screen.
	readGit := func(ask func(ctx context.Context) (show func())) {
		read(func(ctx context.Context) func() {
			show := ask(ctx)
			return func() {
				if s.chosenRepositoryOf(wsID) == repository {
					show()
				}
			}
		})
	}
	read(func(ctx context.Context) func() {
		files, err := cl.ListFiles(ctx, cwd, "")
		return func() {
			if err == nil {
				s.WorkspaceFiles.Set(files)
			}
		}
	})
	repositoriesKnown := s.FolderRepositories.GetUntracked().Cwd == cwd
	readGit(func(ctx context.Context) func() {
		var st protocol.CheckoutStatus
		var repositories protocol.FolderRepositories
		var listed, gone bool
		var err error
		if repository == "" {
			st, repositories, listed, err = readCheckout(ctx, cl, cwd, baseBranch, repositoriesKnown)
		} else {
			st, repositories, listed, gone, err = readRepository(ctx, cl, cwd, repository, repositoriesKnown)
		}
		return func() {
			if err != nil {
				return
			}
			if gone {
				if listed {
					s.showRepositories(repositories)
				}
				if ws := s.SelectedWorkspace(); ws != nil {
					s.repositoryGone(*ws, repository)
				}
				return
			}
			s.setCheckoutStatus(st)
			if repository != "" {
				s.noteFolderRepository(gitCwd, st)
			}
			switch {
			case listed:
				s.showRepositories(repositories)
			case repository == "" && st.IsGitRepo && repositoriesKnown:
				s.FolderRepositories.Set(protocol.FolderRepositories{})
			case repositoriesKnown:
				s.refreshRepositories()
			}
		}
	})
	readGit(func(ctx context.Context) func() {
		var resp protocol.CheckoutDiffResponse
		var err error
		if diffOK {
			resp, err = cl.CheckoutDiff(ctx, diffReq)
		}
		return func() {
			// A diff fetched for a scope the pane has since left (a turn chip pressed while it ran) must not replace the live subscription's diff of the new scope.
			cur, curOK := s.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: gitCwd, BaseRef: baseBranch, IgnoreWhitespace: s.DiffIgnoreWhitespace.GetUntracked()})
			if !reflect.DeepEqual(cur, diffReq) || curOK != diffOK {
				return
			}
			if err != nil {
				s.DiffReview.ReadFailed(diffReq, err)
				return
			}
			s.DiffReview.Show(diffReq, resp)
			if len(resp.Files) > 0 && s.SelectedDiffPath.GetUntracked() == "" {
				s.SelectedDiffPath.Set(resp.Files[0].Path)
			}
		}
	})
	readGit(func(ctx context.Context) func() {
		commits, err := cl.CheckoutCommits(ctx, history.request(0, historyPage))
		return func() { s.GitHistory.applyFirst(history, commits, err) }
	})
	readGit(func(ctx context.Context) func() {
		branches, err := cl.CheckoutBranches(ctx, gitCwd)
		return func() {
			if err == nil {
				s.GitBranches.Set(branches)
			}
		}
	})
	read(func(ctx context.Context) func() {
		scripts, configErr, err := cl.ListScripts(ctx, wsID, cwd)
		return func() {
			if err != nil {
				return
			}
			s.ScriptsError.Set(configErr)
			if scriptsAtStart == s.scriptRevision {
				s.WorkspaceScripts.Set(scripts)
			}
		}
	})
	read(func(ctx context.Context) func() {
		terms, err := cl.ListTerminals(ctx, wsID)
		return func() {
			if err == nil {
				s.applyTerminalList(termsAtStart, terms)
			}
		}
	})
	read(func(ctx context.Context) func() {
		notes, err := cl.ListReviewNotes(ctx, wsID)
		return func() {
			if err == nil {
				s.ReviewNotes.apply(notes)
			}
		}
	})
	read(func(ctx context.Context) func() {
		reviews, err := cl.ListReviews(ctx, wsID)
		return func() {
			if err == nil {
				s.Reviews.apply(reviews...)
			}
		}
	})
}

// setCheckoutStatus shows st unless the status shown for the same checkout was read later: the status a surface refresh asked for can arrive after a pushed update read after it, and would otherwise show the branch from before a switch.
func (s *AppState) setCheckoutStatus(st protocol.CheckoutStatus) {
	if cur := s.CheckoutStatus.GetUntracked(); cur != nil && filepath.Clean(cur.Cwd) == filepath.Clean(st.Cwd) && !st.UpdatedAt.IsZero() && st.UpdatedAt.Before(cur.UpdatedAt) {
		return
	}
	s.CheckoutStatus.Set(&st)
}

// noteCheckoutStatus gives every workspace in cwd the status the daemon read there, so that its row and the question before an archive go by what is on disk now. The daemon reads it against the default branch, so a workspace keeps the base it has.
func (s *AppState) noteCheckoutStatus(cwd string, st protocol.CheckoutStatus) {
	list := slices.Clone(s.Workspaces.GetUntracked())
	changed := false
	for i, w := range list {
		if filepath.Clean(w.Cwd) != filepath.Clean(cwd) {
			continue
		}
		next := st
		if w.BaseBranch != "" {
			next.BaseBranch = w.BaseBranch
		}
		if cur := w.CheckoutStatus; cur != nil {
			if next.UpdatedAt.Before(cur.UpdatedAt) {
				continue
			}
			same := next
			same.UpdatedAt = cur.UpdatedAt
			if reflect.DeepEqual(same, *cur) {
				continue
			}
		}
		list[i].CheckoutStatus = &next
		changed = true
	}
	if changed {
		s.Workspaces.Set(list)
	}
}

// SendPrompt sends the current composer draft (or creates a new session if none is selected). A send that fails puts the message and its attachments back into the composer.
func (s *AppState) SendPrompt(text string) { s.sendComposerPrompt(text, sendForeground) }

// sendComposerPrompt sends the composer's text and attachments as how says, after the client slash commands.
func (s *AppState) sendComposerPrompt(text string, how sendMode) {
	text = strings.TrimSpace(text)
	if text == "" && len(s.PendingAttachments.GetUntracked()) == 0 || s.Chat.waitsForUpload(s.Chat.ActiveDraftKey()) {
		return
	}
	s.EndDictation()
	if s.sendEdit(s.Chat.ActiveDraftKey(), s.SelectedSessionID.GetUntracked(), text, s.PendingAttachments.GetUntracked()) {
		return
	}

	// Built-in client slash commands, which act on the session on screen
	if how != sendToNew && strings.HasPrefix(text, "/") {
		if s.Client() == nil {
			s.NotifyError(locales.DaemonNotConnected(s.Scope))
			return
		}
		// Clear first: a client command may switch the composer to another session's draft.
		draft := s.ComposerDraft.GetUntracked()
		s.ComposerDraft.Set("")
		if s.handleSlashCommand(text) {
			return
		}
		s.ComposerDraft.Set(draft)
	}

	attachments := append([]protocol.SessionAttachment(nil), s.PendingAttachments.GetUntracked()...)
	s.ComposerDraft.Set("")
	s.PendingAttachments.Set(nil)
	s.dispatchComposer(text, attachments, how)
}

func (s *AppState) handleSlashCommand(text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	cmd := strings.ToLower(fields[0])
	rawArgs := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
	switch cmd {
	case "/mode":
		if len(fields) >= 2 {
			mode := fields[1]
			s.ComposerMode.Set(mode)
			if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
				s.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: agID, Mode: mode})
			}
			s.NotifyInfo(locales.ComposerModeSet(s.Scope, mode))
			return true
		}
	case "/handoff":
		if len(fields) >= 2 {
			target := fields[1]
			s.ComposerProvider.Set(target)
			if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
				s.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: agID, Provider: target})
			}
			s.NotifyInfo(locales.ComposerHandedOff(s.Scope, target))
			return true
		}
	case "/goal":
		s.handleGoalCommand(text, rawArgs)
		return true
	case "/fork":
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.ForkSession(agID, 0)
			return true
		}
	case "/side", "/btw":
		parent := s.sideChatParent()
		if parent == "" {
			s.ComposerDraft.Set(text)
			s.NotifyError(locales.SideChatNeedsSession(s.Scope))
			return true
		}
		attachments := s.PendingAttachments.GetUntracked()
		if rawArgs == "" {
			attachments = nil
		} else {
			s.PendingAttachments.Set(nil)
		}
		s.StartSideChat(parent, rawArgs, attachments)
		return true
	case "/exit", "/quit", "/q":
		// Paseo client commands run only bare and without attachments; otherwise the text goes to the session.
		if rawArgs != "" || len(s.PendingAttachments.GetUntracked()) > 0 {
			return false
		}
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.ArchiveSession(agID)
			return true
		}
		s.NotifyError(locales.SessionNothingToArchive(s.Scope))
		return true
	case "/clear", "/new":
		if rawArgs != "" || len(s.PendingAttachments.GetUntracked()) > 0 {
			return false
		}
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.ReplaceSessionWithDraft(agID)
		}
		s.NotifyInfo(locales.ComposerFreshConversation(s.Scope))
		return true
	case "/compact":
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.CompactSession(agID, rawArgs)
			return true
		}
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.CompactNeedsSession(s.Scope))
		return true
	case "/review":
		// A separate review session reviews the selected session's branch changes against the repository's checks, rendering its instructions from the review saved prompt with the argument as its focus. Without a session to review, a new session runs the review saved prompt itself.
		if s.SelectedWorkspace() != nil {
			a := s.SelectedSession()
			switch {
			case a == nil:
				s.Prompts.Start("review", PromptRun, map[string]string{"focus": rawArgs})
			case a.SideChatOf != "" || protocol.IsReviewSession(*a):
				s.NotifyError(locales.ReviewNeedsSession(s.Scope))
			default:
				s.Reviews.Start(a.ID, protocol.ReviewScopeBranch, nil, rawArgs)
			}
			return true
		}
	case "/export":
		s.ExportActiveConversation(func(md string) {
			if md == "" {
				s.NotifyError(locales.ChatNothingToExport(s.Scope))
				return
			}
			s.Scope.SetClipboard(md)
			s.NotifyInfo(locales.ChatExportedToast(s.Scope))
		})
		return true
	case "/rewind":
		if !s.RewindLastPrompt() {
			s.NotifyError(locales.PaletteNothingToRewind(s.Scope))
		}
		return true
	case "/diagnostics":
		s.DiagnosticsOpen.Set(true)
		return true
	case "/steer":
		if rawArgs != "" {
			s.SteerActiveSession(rawArgs)
			return true
		}
	}

	// Check enabled plugin slash commands and execute on daemon.
	wantName := strings.TrimPrefix(cmd, "/")
	for _, sc := range s.Commands.GetUntracked() {
		if sc.Source == "plugin" && strings.EqualFold(strings.TrimPrefix(sc.Name, "/"), wantName) {
			cl := s.Client()
			if cl == nil {
				return false
			}
			cwd := ""
			if ws := s.SelectedWorkspace(); ws != nil {
				cwd = ws.Cwd
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				res, err := cl.ExecutePluginCommand(ctx, protocol.PluginExecCommandRequest{
					Command: wantName,
					Args:    rawArgs,
					Cwd:     cwd,
				})
				s.Scope.Post(func() {
					if err != nil {
						s.NotifyError(err.Error())
						return
					}
					if strings.TrimSpace(res.Prompt) != "" {
						s.SendRawPrompt(res.Prompt)
					} else if strings.TrimSpace(res.Stdout) != "" {
						s.NotifyInfo(res.Stdout)
					} else {
						s.NotifyInfo(locales.SlashCommandRan(s.Scope, wantName))
					}
				})
			}()
			return true
		}
	}

	// A saved prompt runs by its name, unless the session's provider has its own command of that name; an argument fills its first text field, and a prompt with fields still to fill opens the form sheet.
	for _, sc := range s.Commands.GetUntracked() {
		if sc.Source == "provider" && strings.EqualFold(strings.TrimPrefix(sc.Name, "/"), wantName) {
			return false
		}
	}
	if sp, ok := s.Prompts.Find(wantName); ok && s.SelectedWorkspace() != nil {
		var values map[string]string
		if rawArgs != "" {
			for _, f := range sp.Fields {
				if t := f.EffectiveType(); t == protocol.PromptFieldText || t == protocol.PromptFieldMultiline {
					values = map[string]string{f.Name: rawArgs}
					break
				}
			}
		}
		s.Prompts.Start(sp.Name, PromptRun, values)
		return true
	}
	return false
}

// SendRawPrompt sends text directly to the active session without slash-command interception.
func (s *AppState) SendRawPrompt(text string) {
	text = strings.TrimSpace(text)
	if text == "" || s.Chat.waitsForUpload(s.Chat.ActiveDraftKey()) {
		return
	}
	attachments := append([]protocol.SessionAttachment(nil), s.PendingAttachments.GetUntracked()...)
	s.PendingAttachments.Set(nil)
	s.dispatchPrompt(text, attachments, false, sendForeground)
}

// SteerActiveSession sends a live mid-turn steering instruction (e.g. Codex turn/steer).
func (s *AppState) SteerActiveSession(text string) {
	cl := s.Client()
	agID := s.SelectedSessionID.GetUntracked()
	text = strings.TrimSpace(text)
	if cl == nil || agID == "" || text == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ag, err := cl.SteerSession(ctx, protocol.SteerSessionRequest{SessionID: agID, Text: text})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.upsertSession(ag)
			s.NotifyInfo(locales.SessionSteered(s.Scope))
		})
	}()
}

// Limits for requests that have git change a checkout. They are longer than the daemon's own, so its answer arrives.
const (
	GitChangeTimeout = 3 * time.Minute
	GitSwitchTimeout = 35 * time.Minute
)

// SwitchWorkspaceBranch checks out or creates a branch in the active workspace and refreshes Git state.
func (s *AppState) SwitchWorkspaceBranch(branch string, create bool) {
	cl := s.Client()
	ws := s.GitWorkspace()
	branch = strings.TrimSpace(branch)
	if cl == nil || ws == nil || branch == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), GitSwitchTimeout)
		defer cancel()
		if err := cl.SwitchBranch(ctx, ws.Cwd, branch, create); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.NotifyInfo(locales.GitBranchSwitched(s.Scope, branch))
			s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		})
	}()
}

// UnarchiveWorkspace restores an archived workspace back into active view.
func (s *AppState) UnarchiveWorkspace(id string) {
	cl := s.Client()
	if cl == nil || id == "" {
		return
	}
	done := s.sayRestoring(id)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), restoreTimeout)
		defer cancel()
		ws, err := cl.UndoArchiveWorkspace(ctx, id)
		s.Scope.Post(func() {
			done()
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
			s.NotifyInfo(locales.WorkspaceRestored(s.Scope, ws.Title))
		})
	}()
}

// ExportActiveConversationMarkdown formats the rows the selected session's chat holds into Markdown; ExportActiveConversation reads the whole history first.
func (s *AppState) ExportActiveConversationMarkdown() string {
	ag := s.SelectedSession()
	if ag == nil {
		return ""
	}
	return protocol.ConversationMarkdown(*ag, s.TimelineSignal(ag.ID).GetUntracked())
}

func (s *AppState) StopActiveSession() { s.abortSession(s.SelectedSessionID.GetUntracked()) }

// abortSession interrupts session sessionID's running turn. A stop that does not reach the host says so and is not sent again, as it could end a later turn by then.
func (s *AppState) abortSession(sessionID string) {
	if sessionID == "" {
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.AbortSession(ctx, sessionID); err != nil {
			s.Scope.Post(func() { s.NotifyError(locales.SessionStopFailed(s.Scope, s.failureReason(err))) })
		}
	}()
}

// failureReason is why a request failed, for a message that says what did.
func (s *AppState) failureReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return locales.HostAnswerTimeout(s.Scope)
	}
	return err.Error()
}

func (s *AppState) UpdateActiveSession(req protocol.UpdateSessionRequest) {
	cl := s.Client()
	if cl == nil || req.SessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.UpdateSession(ctx, req)
		if err == nil {
			s.Scope.Post(func() { s.upsertSession(ag) })
		}
	}()
}

// ResolvePermission answers a session's permission request with dec. An "always" covers only the command when the request names what it does.
func (s *AppState) ResolvePermission(sessionID, permID string, dec protocol.PermissionDecision) {
	s.resolvePermission(sessionID, permID, dec, "")
}

// DenyPermission denies a session's permission request, relaying reason to the provider.
func (s *AppState) DenyPermission(sessionID, permID, reason string) {
	s.resolvePermission(sessionID, permID, protocol.PermissionDeny, reason)
}

func (s *AppState) resolvePermission(sessionID, permID string, dec protocol.PermissionDecision, message string) {
	req := protocol.PermissionResponseRequest{SessionID: sessionID, PermissionID: permID, Decision: dec, Message: message}
	scoped := func(sessions []protocol.SessionSnapshot) {
		for _, a := range sessions {
			for _, p := range a.PendingPermissions {
				if a.ID == sessionID && p.ID == permID {
					req.Scope = alwaysScope(dec, p)
				}
			}
		}
	}
	// A session of another host, which Home lists beside the active host's, hears the decision through that host.
	if h, ok := s.remoteHostOf(sessionID); ok {
		scoped(h.Sessions)
		s.routeToRemote(h, protocol.MsgPermissionRespReq, req, func(a *protocol.SessionSnapshot) {
			a.PendingPermissions = slices.DeleteFunc(slices.Clone(a.PendingPermissions), func(p protocol.SessionPermissionRequest) bool { return p.ID == permID })
		}, sessionID, nil)
		return
	}
	scoped(s.Sessions.GetUntracked())
	s.resolveLocalPermission(req)
}

func (s *AppState) resolveLocalPermission(req protocol.PermissionResponseRequest) {
	sessionID, permID, message := req.SessionID, req.PermissionID, req.Message
	cl := s.Client()
	if cl == nil {
		return
	}
	if permID != "" {
		s.mu.Lock()
		if s.resolvedPerms == nil {
			s.resolvedPerms = make(map[string]struct{})
		}
		s.resolvedPerms[permID] = struct{}{}
		s.mu.Unlock()
	}
	host := s.ActiveHostID.GetUntracked()
	draft := ""
	if message != "" {
		draft = s.Chat.SessionDraftKey(sessionID)
	}
	restore := func() {}
	// Optimistically clear the resolved permission so UI responds immediately.
	s.Sessions.Update(func(list []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		out := append([]protocol.SessionSnapshot(nil), list...)
		for i := range out {
			if out[i].ID == sessionID && len(out[i].PendingPermissions) > 0 {
				rem := make([]protocol.SessionPermissionRequest, 0, len(out[i].PendingPermissions))
				for at, p := range out[i].PendingPermissions {
					if p.ID != permID {
						rem = append(rem, p)
					} else {
						restore = func() { s.restorePermission(sessionID, at, p) }
					}
				}
				out[i].PendingPermissions = rem
				out[i].Sequence++
				out[i].UpdatedAt = time.Now().UTC()
			}
		}
		return out
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.ResolvePermission(ctx, req); err != nil {
			s.Scope.Post(func() {
				s.NotifyError(err.Error())
				s.mu.Lock()
				delete(s.resolvedPerms, permID)
				s.mu.Unlock()
				if message != "" {
					s.Chat.RestoreDraft(draft, message, nil)
				}
				if s.ActiveHostID.GetUntracked() == host {
					restore()
					// The host may have taken the answer all the same, or have dropped the request.
					s.RefreshAll()
				}
			})
		}
	}()
}

// RemovePermissionRule takes back what the user allowed for the rest of a session, so the agent asks about it again.
func (s *AppState) RemovePermissionRule(sessionID, ruleID string) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.RemovePermissionRule(ctx, protocol.PermissionRuleRemoveRequest{SessionID: sessionID, RuleID: ruleID})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}

// restorePermission puts p back at place at of session sessionID's requests after an answer that did not reach the host. The Sequence goes back too, or RefreshAll would keep the local snapshot over the host's.
func (s *AppState) restorePermission(sessionID string, at int, p protocol.SessionPermissionRequest) {
	s.Sessions.Update(func(list []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		out := slices.Clone(list)
		for i := range out {
			a := &out[i]
			if a.ID != sessionID || slices.ContainsFunc(a.PendingPermissions, func(q protocol.SessionPermissionRequest) bool { return q.ID == p.ID }) {
				continue
			}
			a.PendingPermissions = slices.Insert(slices.Clone(a.PendingPermissions), min(at, len(a.PendingPermissions)), p)
			a.Sequence--
		}
		return out
	})
}

// RewindLastPrompt opens the rewind dialog on the selected session's latest prompt, as /rewind and the command center's Rewind do, and reports whether it has one.
func (s *AppState) RewindLastPrompt() bool {
	agID := s.SelectedSessionID.GetUntracked()
	if agID == "" {
		return false
	}
	rows := s.TimelineSignal(agID).GetUntracked()
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineUserMessage {
			r := rows[i]
			s.RewindTargetRow.Set(&r)
			return true
		}
	}
	return false
}

func (s *AppState) RewindSession(sessionID string, toSeq int64) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.RewindSession(ctx, protocol.RewindSessionRequest{SessionID: sessionID, ToSequence: toSeq}); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.LoadTimeline(sessionID)
	}()
}

// ForkSession forks a session's conversation at atSeq and opens the fork, unless the user has opened something else by the time it is there.
func (s *AppState) ForkSession(sessionID string, atSeq int64) {
	cl := s.Client()
	if cl == nil {
		return
	}
	host, wsID, open := s.ActiveHostID.GetUntracked(), s.SelectedWorkspaceID.GetUntracked(), s.SelectedSessionID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		forked, err := cl.ForkSession(ctx, protocol.ForkSessionRequest{SessionID: sessionID, AtSequence: atSeq})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() != host {
				return
			}
			s.upsertSession(forked)
			if s.SelectedWorkspaceID.GetUntracked() != wsID || s.SelectedSessionID.GetUntracked() != open {
				s.Toasts.Show(ui.ToastContent{Title: locales.SessionForked(s.Scope, forked.Title), Action: locales.ShellOpen(s.Scope), OnAction: s.openStarted(forked)})
				return
			}
			s.SelectSession(forked.ID)
			s.NotifyInfo(locales.SessionForked(s.Scope, forked.Title))
		})
	}()
}

// SubscribeKilnProgress registers a callback for daemon kiln.progress push events.
func (s *AppState) SubscribeKilnProgress(fn func(protocol.KilnProgressEvent)) func() {
	s.studioSubsMu.Lock()
	s.studioSubSeq++
	id := s.studioSubSeq
	if s.kilnProgressSubs == nil {
		s.kilnProgressSubs = make(map[uint64]func(protocol.KilnProgressEvent))
	}
	s.kilnProgressSubs[id] = fn
	s.studioSubsMu.Unlock()
	return func() {
		s.studioSubsMu.Lock()
		delete(s.kilnProgressSubs, id)
		s.studioSubsMu.Unlock()
	}
}

func (s *AppState) dispatchKilnProgress(ev protocol.KilnProgressEvent) {
	s.studioSubsMu.Lock()
	fns := make([]func(protocol.KilnProgressEvent), 0, len(s.kilnProgressSubs))
	for _, fn := range s.kilnProgressSubs {
		fns = append(fns, fn)
	}
	s.studioSubsMu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// SubscribeGoogleWorkConnectDone registers a callback for daemon googlework.connect_done push events.
func (s *AppState) SubscribeGoogleWorkConnectDone(fn func(protocol.GoogleWorkConnectDoneEvent)) func() {
	s.studioSubsMu.Lock()
	s.studioSubSeq++
	id := s.studioSubSeq
	if s.googleConnectSubs == nil {
		s.googleConnectSubs = make(map[uint64]func(protocol.GoogleWorkConnectDoneEvent))
	}
	s.googleConnectSubs[id] = fn
	s.studioSubsMu.Unlock()
	return func() {
		s.studioSubsMu.Lock()
		delete(s.googleConnectSubs, id)
		s.studioSubsMu.Unlock()
	}
}

func (s *AppState) dispatchGoogleWorkConnectDone(ev protocol.GoogleWorkConnectDoneEvent) {
	s.studioSubsMu.Lock()
	fns := make([]func(protocol.GoogleWorkConnectDoneEvent), 0, len(s.googleConnectSubs))
	for _, fn := range s.googleConnectSubs {
		fns = append(fns, fn)
	}
	s.studioSubsMu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// CreateDemoWorkspace asks the daemon to create and seed a sample Git workspace & launches a demo agent.
func (s *AppState) CreateDemoWorkspace() {
	s.StartDemoWorkspace(func(err error) {
		if err != nil {
			s.NotifyError(err.Error())
		}
	})
}

// StartDemoWorkspace reports the result on the UI thread so setup can stay open on failure. The demo RPC creates a new repository on each call and must not be retried automatically.
func (s *AppState) StartDemoWorkspace(done func(error)) {
	host := s.ActiveHostID.GetUntracked()
	go func() {
		cl := s.WaitClient(5 * time.Second)
		s.mu.Lock()
		current := cl != nil && cl == s.client && s.clientHostID == host
		s.mu.Unlock()
		if !current {
			s.Scope.Post(func() { done(errNotConnected) })
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := cl.CreateDemoWorkspace(ctx)
		s.Scope.Post(func() {
			if s.Client() != cl || s.ActiveHostID.GetUntracked() != host {
				done(errNotConnected)
				return
			}
			if err != nil {
				done(err)
				return
			}
			s.upsertWorkspace(resp.Workspace)
			if resp.Session != nil {
				s.upsertSession(*resp.Session)
			}
			s.SelectWorkspace(resp.Workspace.ID)
			if resp.Session != nil {
				s.SelectSession(resp.Session.ID)
			}
			done(nil)
			s.RefreshAll()
		})
	}()
}

// CreateWorkspace creates a new workspace (optionally worktree) and selects it. The request is keyed, so it is resent safely if the connection drops, and its milestones drive WorkspaceCreation.
func (s *AppState) CreateWorkspace(req protocol.CreateWorkspaceRequest) {
	s.CreateWorkspaceInPane(req, "", nil)
}

// CreateWorkspaceInPane keeps the requested destination with this creation, even if the launch selector changes before the daemon replies. onCreated, which may be nil, runs once the workspace exists and not when the creation failed; it reports whether to go there, else a notice offers it.
func (s *AppState) CreateWorkspaceInPane(req protocol.CreateWorkspaceRequest, pane PaneKind, onCreated func() bool) {
	s.applyCreationRules(&req)
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		req.IdempotencyKey = newIdempotencyKey(protocol.CreationKindWorkspace)
	}
	req.Subscribe = true
	key := req.IdempotencyKey
	s.Scope.Post(func() {
		s.WorkspaceCreation.Set(&protocol.CreationSnapshot{Kind: protocol.CreationKindWorkspace, IdempotencyKey: key, Phase: protocol.CreationAccepted})
	})
	go func() {
		resp, err := s.requestWorkspace(req)
		if err != nil {
			s.dropPendingTerminalLaunch(key)
			s.Scope.Post(func() {
				s.finishWorkspaceCreation(key)
				s.NotifyError(err.Error())
			})
			return
		}
		s.Scope.Post(func() {
			s.finishWorkspaceCreation(key)
			s.upsertWorkspace(resp.Workspace)
			if resp.Session != nil {
				s.upsertSession(*resp.Session)
			}
			show := func() {
				s.NewWorkspaceOpen.Set(false)
				terminal := s.readyTerminalLaunch(key)
				s.SelectWorkspace(resp.Workspace.ID)
				if resp.Session != nil {
					s.SelectSession(resp.Session.ID)
				}
				if terminal {
					s.ActivePane.Set(PaneTerminal)
				} else if pane != "" {
					s.ActivePane.Set(pane)
				}
			}
			if onCreated == nil || onCreated() {
				show()
				return
			}
			host := s.ActiveHostID.GetUntracked()
			s.Toasts.Show(ui.ToastContent{
				Type:   ui.ToastSuccess,
				Title:  locales.ShellFolderCreated(s.Scope, cmp.Or(resp.Workspace.Title, resp.Workspace.ID)),
				Action: locales.ShellOpen(s.Scope),
				OnAction: func() {
					if host == s.ActiveHostID.GetUntracked() {
						show()
					}
				},
			})
		})
		s.RefreshAll()
	}()
}

// CreateWorkspaceInBackground creates a new workspace and starts its session while the user stays where they are, as Home's dispatch bar does for a task sent with mod+shift+enter; a toast opens the session. A failure puts the prompt back on restore.
func (s *AppState) CreateWorkspaceInBackground(req protocol.CreateWorkspaceRequest, restore func(prompt string)) {
	s.applyCreationRules(&req)
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		req.IdempotencyKey = newIdempotencyKey(protocol.CreationKindWorkspace)
	}
	req.Subscribe = true
	go func() {
		resp, err := s.requestWorkspace(req)
		s.Scope.Post(func() {
			if err != nil {
				t := ui.ToastContent{Type: ui.ToastError, Title: err.Error()}
				if restore != nil && req.InitialPrompt != "" {
					t.Action = locales.ComposerRestorePrompt(s.Scope)
					t.OnAction = func() { restore(req.InitialPrompt) }
				}
				s.Toasts.Show(t)
				return
			}
			s.upsertWorkspace(resp.Workspace)
			if resp.Session != nil {
				s.upsertSession(*resp.Session)
				s.notifyBackgroundStart(*resp.Session)
			}
		})
		if err == nil {
			s.RefreshAll()
		}
	}()
}

// WorkspacePath is where the selected workspace has a file of a diff, for opening it.
func (s *AppState) WorkspacePath(file string) string { return s.inWorkspace(s.CheckoutPath(file)) }

// CheckoutPath is where GitWorkspace has a file of a diff, for handing it to git there. The diff names the file from the repository root, and the workspace can be a folder below that.
func (s *AppState) CheckoutPath(file string) string {
	st, ws := s.CheckoutStatus.GetUntracked(), s.GitWorkspace()
	if st == nil || ws == nil || st.Cwd != ws.Cwd || st.Dir == "" {
		return file
	}
	rel, err := filepath.Rel(filepath.FromSlash(st.Dir), filepath.FromSlash(file))
	if err != nil {
		return file
	}
	return filepath.ToSlash(rel)
}

// OpenFile loads a workspace file into a tab in the multi-tab Editor pane. While the host is unreachable it opens the copy kept from the last time the file was viewed (file_cache.go).
func (s *AppState) OpenFile(relPath string) {
	s.EditorReveal.Set(EditorReveal{})
	s.setSourceView(relPath, false)
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if ws == nil || relPath == "" {
		return
	}
	// If already open in a tab, just activate it.
	for _, tab := range s.OpenFiles.GetUntracked() {
		if tab.Path == relPath {
			s.SwitchOpenFile(relPath)
			if s.ActivePane.GetUntracked() != PaneEditor && s.SplitPane.GetUntracked() != PaneEditor {
				s.ActivePane.Set(PaneEditor)
			}
			return
		}
	}
	host := s.ActiveHostID.GetUntracked()
	cwd := ws.Cwd
	if cl == nil {
		s.openOfflineCopy(host, cwd, relPath, errNotConnected)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.ReadFile(ctx, cwd, relPath)
		if err != nil {
			s.Scope.Post(func() {
				if outboxRetryable(err) {
					s.openOfflineCopy(host, cwd, relPath, err)
					return
				}
				if outsideWorkspace(err) {
					s.NotifyError(locales.RepositoryOutsideWorkspace(s.Scope, relPath))
					return
				}
				s.NotifyError(err.Error())
			})
			return
		}
		s.Scope.Post(func() {
			s.ViewedFiles.PutRead(host, cwd, res)
			if s.showOpenFileTab(openFileTabFrom(res)) {
				s.subscribeOpenFile(cl, cwd, res.Path)
			}
		})
	}()
}

// showOpenFileTab puts tab into the editor, replacing an open tab of the same file, and makes it the active one; it reports whether the tab is new.
func (s *AppState) showOpenFileTab(tab OpenFileTab) bool {
	tabs := append([]OpenFileTab(nil), s.OpenFiles.GetUntracked()...)
	found := false
	for i := range tabs {
		if tabs[i].Path == tab.Path {
			tab.SubscriptionID = tabs[i].SubscriptionID
			tabs[i] = tab
			found = true
			break
		}
	}
	if !found {
		tabs = append(tabs, tab)
	}
	s.OpenFiles.Set(tabs)
	s.OpenFilePath.Set(tab.Path)
	s.OpenFileLang.Set(tab.Language)
	s.OpenFileContent.Set(tab.Content)
	s.OpenFileOriginal.Set(tab.Original)
	if s.ActivePane.GetUntracked() != PaneEditor && s.SplitPane.GetUntracked() != PaneEditor {
		s.ActivePane.Set(PaneEditor)
	}
	return !found
}

// SwitchOpenFile activates an already-open editor tab.
func (s *AppState) SwitchOpenFile(relPath string) {
	for _, tab := range s.OpenFiles.GetUntracked() {
		if tab.Path == relPath {
			s.OpenFilePath.Set(tab.Path)
			s.OpenFileLang.Set(tab.Language)
			s.OpenFileContent.Set(tab.Content)
			s.OpenFileOriginal.Set(tab.Original)
			return
		}
	}
}

// UpdateOpenFileContent keeps the active tab's buffer in sync with editor edits.
func (s *AppState) UpdateOpenFileContent(next string) {
	s.OpenFileContent.Set(next)
	cur := s.OpenFilePath.GetUntracked()
	if cur == "" {
		return
	}
	tabs := append([]OpenFileTab(nil), s.OpenFiles.GetUntracked()...)
	for i := range tabs {
		if tabs[i].Path == cur {
			tabs[i].Content = next
			s.OpenFiles.Set(tabs)
			return
		}
	}
}

// CloseOpenFile closes a single tab in the multi-tab editor.
func (s *AppState) CloseOpenFile(relPath string) {
	tabs := s.OpenFiles.GetUntracked()
	next := make([]OpenFileTab, 0, len(tabs))
	for _, t := range tabs {
		if t.Path != relPath {
			next = append(next, t)
		} else {
			s.unsubscribeOpenFiles([]OpenFileTab{t})
		}
	}
	s.OpenFiles.Set(next)
	if s.OpenFilePath.GetUntracked() == relPath {
		if len(next) > 0 {
			last := next[len(next)-1]
			s.OpenFilePath.Set(last.Path)
			s.OpenFileLang.Set(last.Language)
			s.OpenFileContent.Set(last.Content)
			s.OpenFileOriginal.Set(last.Original)
		} else {
			s.OpenFilePath.Set("")
			s.OpenFileLang.Set("plaintext")
			s.OpenFileContent.Set("")
			s.OpenFileOriginal.Set("")
		}
	}
}

// SaveOpenFile writes the currently open editor file back to the daemon, refusing to overwrite a file that changed on disk since it was loaded.
func (s *AppState) SaveOpenFile() {
	if rel := s.OpenFilePath.GetUntracked(); rel != "" {
		s.saveOpenFiles([]string{rel}, false)
	}
}

// SaveAllOpenFiles saves every dirty open tab to the daemon.
func (s *AppState) SaveAllOpenFiles() {
	var paths []string
	for _, t := range s.OpenFiles.GetUntracked() {
		if t.Dirty() {
			paths = append(paths, t.Path)
		}
	}
	s.saveOpenFiles(paths, true)
}

// KillTerminal destroys a terminal on the daemon and releases local PTY buffers.
func (s *AppState) KillTerminal(id string) {
	cl := s.Client()
	if cl == nil || id == "" {
		return
	}
	ws := s.SelectedWorkspaceID.GetUntracked()
	found := false
	for _, term := range s.Terminals.GetUntracked() {
		if term.ID == id && term.WorkspaceID == ws {
			found = true
			break
		}
	}
	if !found {
		return
	}
	s.killTerminal(id, func() {})
}

// killTerminal ends a terminal on the daemon and then runs done, whether or not that worked.
func (s *AppState) killTerminal(id string, done func()) {
	cl, ws := s.Client(), s.SelectedWorkspaceID.GetUntracked()
	if cl == nil {
		s.Scope.Post(done)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := cl.KillTerminal(ctx, id)
		s.Scope.Post(func() {
			defer done()
			if s.Client() != cl {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.releaseLiveTerminal(id)
			if s.SelectedWorkspaceID.GetUntracked() == ws {
				s.dropTerminal(id)
			}
		})
	}()
}

// AttachLocalFile uploads a local file via binary file transfer into the workspace and queues it as a prompt attachment.
func (s *AppState) AttachLocalFile(absPath string) {
	if ws := s.SelectedWorkspace(); ws != nil {
		s.attachLocalFileTo(s.Chat.ActiveDraftKey(), ws.Cwd, absPath)
	}
}

// attachLocalFileTo uploads a local file into directory cwd and queues it as a prompt attachment of composer key.
func (s *AppState) attachLocalFileTo(key, cwd, absPath string) {
	if cwd == "" || absPath == "" || !s.checkUploadSize(absPath) {
		return
	}
	s.uploadAttachment(key, cwd, filepath.Base(absPath), "", nil, absPath)
}

func (s *AppState) RemoveAttachment(path string) {
	cur := s.PendingAttachments.GetUntracked()
	next := make([]protocol.SessionAttachment, 0, len(cur))
	for _, a := range cur {
		if a.Path != path {
			next = append(next, a)
		}
	}
	s.PendingAttachments.Set(next)
}

// LoadScheduleRuns fetches execution history for a schedule into ScheduleRuns.
func (s *AppState) LoadScheduleRuns(scheduleID string) {
	cl := s.Client()
	if cl == nil || scheduleID == "" {
		return
	}
	s.mu.Lock()
	s.scheduleRunsFor = scheduleID
	s.scheduleRunsSeq++
	seq := s.scheduleRunsSeq
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		runs, err := cl.ScheduleRuns(ctx, scheduleID, 30)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			s.mu.Lock()
			latest := seq == s.scheduleRunsSeq
			s.mu.Unlock()
			if latest {
				s.ScheduleRuns.Set(runs)
			}
		})
	}()
}

// clearScheduleRuns drops the shown history when it is schedule id's, e.g. once that schedule is deleted.
func (s *AppState) clearScheduleRuns(id string) {
	s.mu.Lock()
	shown := s.scheduleRunsFor == id
	if shown {
		s.scheduleRunsFor = ""
		s.scheduleRunsSeq++
	}
	s.mu.Unlock()
	if shown {
		s.ScheduleRuns.Set(nil)
	}
}

// clearHostChoices drops the previous host's options and account usage before the new host can populate them.
func (s *AppState) clearHostChoices() {
	s.Home.configChosen = false
	s.Home.worktreeChosen = false
	s.Chat.resetPreferences()
	s.Projects.Set(nil)
	s.Providers.Set(nil)
	s.UsageSnapshots.Set(nil)
	s.usageReadAt = time.Time{}
	s.ProviderSessions.Set(nil)
	s.Workflows.Set(nil)
	s.WorkflowRuns.Set(nil)
	s.Tunnels.Set(nil)
	s.PushDevices.Set(nil)
	s.SpeechStatus.Set(protocol.SpeechStatus{})
	s.Profiles.Set(nil)
	s.Skills.Set(nil)
	s.Shell.ProjectSuggestions.Set(nil)
	s.Shell.ProjectSuggestionsLoaded.Set(false)
	s.Shell.ProjectSuggestionsLoading.Set(false)
}

// RemoveHost removes a non-local host from the persisted host list.
func (s *AppState) RemoveHost(id string) {
	cur := s.Hosts.GetUntracked()
	next := make([]HostEntry, 0, len(cur))
	for _, h := range cur {
		if h.ID == id && !h.IsLocal {
			s.forgetHostCredential(h)
			continue
		}
		next = append(next, h)
	}
	s.Hosts.Set(next)
	s.persistRemoteHosts(next)
	s.closeSSHProxy(id)
	s.SyncBackgroundHosts()
	if s.ActiveHostID.GetUntracked() != id {
		return
	}
	if len(next) > 0 {
		go s.ConnectHost(next[0])
		return
	}
	// Removing the console's last paired computer also ends its session.
	s.mu.Lock()
	s.reconnectSeq++
	old := s.client
	s.client = nil
	s.clientHostID = ""
	s.mu.Unlock()
	s.Scope.Batch(func() {
		s.swapHostLists("")
		s.clearHostChoices()
		s.ActiveHostID.Set("")
	})
	s.ConnStatus.Set("disconnected")
	s.PairingOffer.Set(nil)
	s.PairingLink.Set("")
	if old != nil {
		go old.Close()
	}
}

func (s *AppState) persistRemoteHosts(all []HostEntry) {
	var remote []HostEntry
	for _, h := range all {
		if !h.IsLocal && (h.Token == "" || h.HasCredential) {
			remote = append(remote, h)
		}
	}
	if b, err := json.Marshal(remote); err == nil {
		_ = s.RemoteHostsPref.Set(string(b))
	}
}

// CreateAndAttachTerminal spawns a PTY terminal on the daemon and shows it.
func (s *AppState) CreateAndAttachTerminal() {
	s.CreateAndAttachTerminalWithProfile("")
}

// CreateAndAttachTerminalWithProfile spawns a terminal from a terminal profile ("" for the default shell) and shows it. Its title follows the shell until renamed.
func (s *AppState) CreateAndAttachTerminalWithProfile(profileID string) {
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
			ProfileID:   profileID,
			Rows:        24,
			Cols:        80,
		})
		s.Scope.Post(func() {
			switch {
			case s.Client() != cl:
			case err != nil:
				s.NotifyError(err.Error())
			default:
				s.showNewTerminal(cl, info)
			}
		})
	}()
}

// showNewTerminal shows a terminal the daemon has just started.
func (s *AppState) showNewTerminal(cl *client.Client, info protocol.TerminalInfo) {
	if s.CompactLayout.GetUntracked() {
		s.attachTerminal(cl, info, false)
		return
	}
	// The desk gives it a tab.
	s.activateTerminal(info)
}

// AttachTerminal connects an NSGo base/terminal.Session to a daemon terminal slot via TerminalConn, for the compact layout's page.
func (s *AppState) AttachTerminal(info protocol.TerminalInfo) {
	if cl := s.Client(); cl != nil {
		s.attachTerminal(cl, info, false)
	}
}

func (s *AppState) reattachTerminal(cl *client.Client, info protocol.TerminalInfo) {
	s.attachTerminal(cl, info, true)
}

func (s *AppState) attachTerminal(cl *client.Client, info protocol.TerminalInfo, reattach bool) {
	s.mu.Lock()
	if _, exists := s.liveTerms[info.ID]; exists {
		s.mu.Unlock()
		s.postTerminalResult(cl, info, nil, reattach)
		return
	}
	if s.attachingTerms[info.ID] {
		s.mu.Unlock()
		return
	}
	s.attachingTerms[info.ID] = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.attachingTerms, info.ID)
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tc, err := cl.OpenTerminalConn(ctx, info.ID)
		if err != nil {
			s.postTerminalResult(cl, info, err, reattach)
			return
		}
		lt := &LiveTerminal{Info: info, Conn: tc}
		sess, err := terminal.New(terminal.Options{
			Conn:        tc,
			CursorBlink: true,
			OnSearch:    lt.searchChanged,
		})
		if err != nil {
			_ = tc.Close()
			s.postTerminalResult(cl, info, err, reattach)
			return
		}
		s.mu.Lock()
		if s.client != cl || s.closed {
			s.mu.Unlock()
			_ = sess.Close()
			_ = tc.Close()
			return
		}
		lt.Session = sess
		s.liveTerms[info.ID] = lt
		s.mu.Unlock()
		s.postTerminalResult(cl, info, nil, reattach)
	}()
}

func (s *AppState) postTerminalResult(cl *client.Client, info protocol.TerminalInfo, err error, reattach bool) {
	s.Scope.Post(func() {
		if s.Client() != cl {
			return
		}
		if err != nil {
			s.NotifyError(err.Error())
			return
		}
		if reattach {
			s.upsertTerminal(info)
			if s.ActiveTerminalID.GetUntracked() == "" && (info.WorkspaceID == "" || info.WorkspaceID == s.SelectedWorkspaceID.GetUntracked()) {
				s.ActiveTerminalID.Set(info.ID)
			}
			return
		}
		s.activateTerminal(info)
	})
}

func (s *AppState) LiveTerminal(id string) *LiveTerminal {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liveTerms[id]
}

func (s *AppState) tailnetDialer(host HostEntry) func(context.Context) (relay.Transport, error) {
	if host.Transport != protocol.SessionTransportTailscale {
		return nil
	}
	return client.TailnetDialer(s.Tailnet, host.URL, host.PubKey)
}

// OpenAddHost requests the scanner only after a user action on a phone or tablet.
func (s *AppState) OpenAddHost() {
	env := s.Scope.Env()
	s.ScanOnOpen = (env.Idiom() == core.IdiomPhone || env.Idiom() == core.IdiomTablet || s.ActiveHostID.GetUntracked() == "") && env.CanScanCode()
	s.AddHostOpen.Set(true)
}

// AddHostFromPairing parses a kaji://pair link, a direct ws:// URL or an anytls:// link and connects.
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
	} else if anytls.IsURI(input) {
		return s.AddAnyTLSHost(AnyTLSHost{Name: customName, Server: input})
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
		if offer.DirectURL == "" && offer.TailnetURL == "" {
			return errors.New(locales.PairingNoAddress(s.Scope))
		}
		host = HostEntry{
			ID:     offer.ServerID,
			Name:   name,
			URL:    offer.DirectURL,
			Token:  offer.AuthToken,
			Color:  "emerald",
			PubKey: offer.DaemonPublicKey,
		}
		if offer.TailnetURL == "" && anytls.IsURI(offer.DirectURL) {
			t, err := anytls.ParseURI(offer.DirectURL)
			if err != nil {
				return err
			}
			if err := host.useAnyTLS(t); err != nil {
				return err
			}
		}
		if offer.TailnetURL != "" {
			if !tailnet.Supported {
				return fmt.Errorf("Tailscale requires the native Kaji app")
			}
			if !tailnet.ValidEndpoint(offer.TailnetURL) || offer.ServerID == "" || offer.ServerID == "local" || offer.AuthToken == "" || offer.DirectURL != "" {
				return fmt.Errorf("invalid Tailscale invitation")
			}
			if _, err := relay.DecodeKeyBase64(offer.DaemonPublicKey); err != nil {
				return err
			}
			host.Transport = protocol.SessionTransportTailscale
			host.URL = offer.TailnetURL
		}
	}
	s.saveAndConnectHost(host)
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
	s.workspaceWrites.mark(w.ID)
	list := append([]protocol.Workspace(nil), s.Workspaces.GetUntracked()...)
	for i := range list {
		if list[i].ID == w.ID {
			prev := list[i]
			list[i] = withNewestStatus(w, prev)
			s.Workspaces.Set(list)
			s.noteWorktreeRemoval(&prev, w)
			return
		}
	}
	list = append([]protocol.Workspace{w}, list...)
	s.Workspaces.Set(list)
	s.noteWorktreeRemoval(nil, w)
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

func (s *AppState) stripResolvedPermissions(a protocol.SessionSnapshot) protocol.SessionSnapshot {
	if len(a.PendingPermissions) == 0 {
		return a
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.resolvedPerms) == 0 {
		return a
	}
	rem := make([]protocol.SessionPermissionRequest, 0, len(a.PendingPermissions))
	for _, p := range a.PendingPermissions {
		if _, done := s.resolvedPerms[p.ID]; !done {
			rem = append(rem, p)
		}
	}
	a.PendingPermissions = rem
	return a
}

func (s *AppState) upsertSession(a protocol.SessionSnapshot) {
	if s.trackVoiceSession(a) {
		return
	}
	a = s.stripResolvedPermissions(a)
	s.sessionWrites.mark(a.ID)
	if a.Archived {
		s.releaseSideChatPane(a.ID)
	}
	list := s.Sessions.GetUntracked()
	if idx := s.sessionIdx.findSession(list, a.ID); idx >= 0 {
		prev := &list[idx]
		prevBadge := !prev.Archived && sessionAttentionPtr(prev) <= AttentionUsageLimited
		newBadge := !a.Archived && sessionAttentionPtr(&a) <= AttentionUsageLimited
		var prevRetire, newRetire string
		if prev.AttentionRequired && !prev.Archived {
			prevRetire = cmp.Or(protocol.AttentionKind(prev.AttentionReason), prev.AttentionReason)
		}
		if a.AttentionRequired && !a.Archived {
			newRetire = cmp.Or(protocol.AttentionKind(a.AttentionReason), a.AttentionReason)
		}
		prevWSID := prev.WorkspaceID
		prevParentID := prev.ParentSessionID
		prevSideChatOf := prev.SideChatOf
		list[idx] = a
		s.lastSessionUpsert = sessionUpsertDelta{
			seq:            s.lastSessionUpsert.seq + 1,
			listPtr:        sliceDataPtr(list),
			listLen:        len(list),
			idx:            idx,
			id:             a.ID,
			prevWSID:       prevWSID,
			newWSID:        a.WorkspaceID,
			prevParentID:   prevParentID,
			newParentID:    a.ParentSessionID,
			prevSideChatOf: prevSideChatOf,
			newSideChatOf:  a.SideChatOf,
			prevBadge:      prevBadge,
			newBadge:       newBadge,
			prevRetireKind: prevRetire,
			newRetireKind:  newRetire,
		}
		s.Sessions.Set(list)
		return
	}
	next := make([]protocol.SessionSnapshot, len(list)+1)
	next[0] = a
	copy(next[1:], list)
	s.Sessions.Set(next)
}

func (s *AppState) removeSession(id string) {
	list := s.Sessions.GetUntracked()
	next := make([]protocol.SessionSnapshot, 0, len(list))
	for _, a := range list {
		if a.ID != id {
			next = append(next, a)
		}
	}
	s.Sessions.Set(next)
	if s.SelectedSessionID.GetUntracked() == id {
		s.SelectedSessionID.Set("")
	}
	s.releaseSideChatPane(id)
	s.forgetTimeline(id)
	s.Chat.Read.forget(s.Chat.Read.key(id))
}

func (s *AppState) applyStreamEvent(ev protocol.SessionStreamEvent) {
	if ev.SubagentID != "" {
		s.applySubagentStreamEvent(ev)
		return
	}
	if ev.Row != nil {
		sig := s.TimelineSignal(ev.SessionID)
		rows := sig.GetUntracked()
		seq := ev.Row.Sequence
		n := len(rows)
		idx := -1
		if n > 0 && rows[n-1].Sequence == seq {
			idx = n - 1
		} else if n > 0 && seq < rows[n-1].Sequence {
			if pos, found := slices.BinarySearchFunc(rows, seq, func(r protocol.TimelineRow, target int64) int {
				return cmp.Compare(r.Sequence, target)
			}); found {
				idx = pos
			}
		}
		affectsCheckpoint := rowAffectsTurnDiff(ev.Row)
		affectsPrompts := rowAffectsPrompts(ev.Row)
		affectsTodos := rowAffectsTodos(ev.Row)
		changed := true
		rowIdx := idx
		switch {
		case ev.Row.Retired:
			if idx >= 0 {
				if rowAffectsTurnDiff(&rows[idx]) {
					affectsCheckpoint = true
				}
				if rowAffectsPrompts(&rows[idx]) {
					affectsPrompts = true
				}
				if rowAffectsTodos(&rows[idx]) {
					affectsTodos = true
				}
				rows = slices.Delete(rows, idx, idx+1)
				rowIdx = idx
			} else {
				changed = false
			}
		case idx >= 0:
			if rowAffectsTurnDiff(&rows[idx]) {
				affectsCheckpoint = true
			}
			if rowAffectsPrompts(&rows[idx]) {
				affectsPrompts = true
			}
			if rowAffectsTodos(&rows[idx]) {
				affectsTodos = true
			}
			rows[idx] = *ev.Row
		default:
			if n == 0 || seq > rows[n-1].Sequence {
				rows = append(rows, *ev.Row)
				rowIdx = n
			} else {
				rows, rowIdx = s.placeLiveTimelineRowAt(rows, *ev.Row)
			}
			s.restoreCanceledPrompt(ev.SessionID, *ev.Row)
		}
		if changed {
			if s.timelineMeta == nil {
				s.timelineMeta = make(map[string]*timelineStreamMeta)
			}
			meta := s.timelineMeta[ev.SessionID]
			if meta == nil {
				meta = &timelineStreamMeta{}
				s.timelineMeta[ev.SessionID] = meta
			}
			meta.applySeq++
			if affectsCheckpoint {
				meta.checkpointSeq++
			}
			if affectsPrompts {
				meta.promptSeq++
			}
			if affectsTodos {
				meta.todoSeq++
			}
			meta.slicePtr = sliceDataPtr(rows)
			meta.sliceLen = len(rows)
			sig.Set(rows)
		}
		s.noteLiveTimelineRowDelta(*ev.Row, rowIdx, rows)
	}
	s.voiceTurnEnded(ev)
	if h := s.turnHaptic(ev); h != 0 {
		s.Scope.PlayHaptic(h)
	}
	if ev.Type == protocol.StreamTurnCompleted {
		if ws := s.SelectedWorkspace(); ws != nil {
			s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			// The turn may have cloned one.
			s.SearchRepositories()
		}
		if s.VoiceModeEnabled.GetUntracked() && (ev.SessionID == s.SelectedSessionID.GetUntracked() || ev.SessionID == s.Speech.VoiceSessionID()) {
			rows := s.TimelineSignal(ev.SessionID).GetUntracked()
			for i := len(rows) - 1; i >= 0; i-- {
				if rows[i].Item.Type == protocol.TimelineAssistantMessage && strings.TrimSpace(rows[i].Item.Text) != "" {
					s.SpeakText(rows[i].Item.Text)
					break
				}
			}
		}
	}
}

func (s *AppState) upsertTerminal(ti protocol.TerminalInfo) {
	if ti.WorkspaceID != "" && ti.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		return
	}
	s.terminalRevision++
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
	if st.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		return
	}
	list := append([]protocol.ScriptStatus(nil), s.WorkspaceScripts.GetUntracked()...)
	for i := range list {
		if list[i].ScriptID == st.ScriptID {
			if prev := list[i].StartedAt; prev != nil && (st.StartedAt == nil || prev.After(*st.StartedAt) || (prev.Equal(*st.StartedAt) && !list[i].Running && st.Running)) {
				return
			}
			s.scriptRevision++
			list[i] = st
			s.WorkspaceScripts.Set(list)
			return
		}
	}
	s.scriptRevision++
	list = append(list, st)
	s.WorkspaceScripts.Set(list)
}

func (s *AppState) upsertSchedule(sc protocol.Schedule) {
	// The daemon pushes a schedule after each run it starts or settles; the history on screen follows it instead of staying at Running.
	s.mu.Lock()
	shown := s.scheduleRunsFor == sc.ID
	s.mu.Unlock()
	if shown {
		s.LoadScheduleRuns(sc.ID)
	}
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
