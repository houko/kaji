package protocol

import "encoding/json"

// ClientType identifies the surface connecting to the daemon.
type ClientType string

const (
	ClientMobile  ClientType = "mobile"
	ClientBrowser ClientType = "browser"
	ClientDesktop ClientType = "desktop"
	ClientCLI     ClientType = "cli"
	ClientMCP     ClientType = "mcp"
)

// EnvelopeType is the top-level WebSocket text frame kind.
type EnvelopeType string

const (
	EnvelopeHello          EnvelopeType = "hello"
	EnvelopePing           EnvelopeType = "ping"
	EnvelopePong           EnvelopeType = "pong"
	EnvelopeSession        EnvelopeType = "session"
	EnvelopeRecordingState EnvelopeType = "recording_state"
	EnvelopeStatus         EnvelopeType = "status"
)

// Envelope is the top-level JSON WebSocket frame exchanged between clients and daemon.
type Envelope struct {
	Type       EnvelopeType `json:"type"`
	ClientID   string       `json:"clientId,omitempty"`
	ClientType ClientType   `json:"clientType,omitempty"`
	// ProtocolVersion and MinProtocolVersion are the newest and the oldest wire protocol version a hello's client speaks (see AnnouncedProtocols).
	ProtocolVersion    int                 `json:"protocolVersion,omitempty"`
	MinProtocolVersion int                 `json:"minProtocolVersion,omitempty"`
	AppVersion         string              `json:"appVersion,omitempty"`
	Capabilities       *ClientCapabilities `json:"capabilities,omitempty"`
	AuthToken          string              `json:"authToken,omitempty"`
	Timestamp          int64               `json:"timestamp,omitempty"`
	Payload            json.RawMessage     `json:"payload,omitempty"`
	Recording          bool                `json:"recording,omitempty"`
	ClientInfo         *HelloClientInfo    `json:"clientInfo,omitempty"`
}

// ClientCapabilities advertises optional features supported by a connected socket.
type ClientCapabilities struct {
	Voice              bool `json:"voice,omitempty"`
	PushNotifications  bool `json:"pushNotifications,omitempty"`
	OwnedSubscriptions bool `json:"ownedSubscriptions,omitempty"`
	BinaryTerminal     bool `json:"binaryTerminal,omitempty"`
	BinaryFileTransfer bool `json:"binaryFileTransfer,omitempty"`
}

// ServerFeatures advertises daemon capabilities returned in status.server_info.
type ServerFeatures struct {
	ScriptRunTarget bool `json:"scriptRunTarget,omitempty"`
	// Storage means the daemon.storage requests measure and tidy what the daemon keeps on the disk.
	Storage bool `json:"storage,omitempty"`
	// ChatBots means a bot can have a connector whose kind is a ChatService.
	ChatBots bool `json:"chatBots,omitempty"`
	// ChatApps means that these are also the kinds whose NeedsApp is true.
	ChatApps bool `json:"chatApps,omitempty"`
	// RunningScripts means script.running.request lists the scripts that run in every workspace.
	RunningScripts bool `json:"runningScripts,omitempty"`
	// SessionFiles means session.files.request lists the files a session wrote or edited.
	SessionFiles bool `json:"sessionFiles,omitempty"`
	// ScriptOutput means script.output.request reads a script's output from an offset on.
	ScriptOutput bool `json:"scriptOutput,omitempty"`
	// ChildSessionModel means the daemon follows DaemonConfig.ChildSessionModel.
	ChildSessionModel bool `json:"childSessionModel,omitempty"`
	// BackupModels means the daemon follows DaemonConfig.BackupModels.
	BackupModels bool `json:"backupModels,omitempty"`
	// QuickReplies means the daemon keeps DaemonConfig.QuickReplies.
	QuickReplies bool `json:"quickReplies,omitempty"`
	// SendFailedChecks means the daemon follows DaemonConfig.SendFailedChecks.
	SendFailedChecks    bool `json:"sendFailedChecks,omitempty"`
	DispatchAttachments bool `json:"dispatchAttachments,omitempty"`
	TaskRules           bool `json:"taskRules,omitempty"`
	IdempotentArena     bool `json:"idempotentArena,omitempty"`
	OwnedSubscriptions  bool `json:"ownedSubscriptions"`
	DirectorySync       bool `json:"directorySync"`
	WorkspaceLabels     bool `json:"workspaceLabels"`
	Worktrees           bool `json:"worktrees"`
	TerminalBinary      bool `json:"terminalBinary"`
	FileTransfer        bool `json:"fileTransfer"`
	Schedules           bool `json:"schedules"`
	// ScheduleOnce means schedules can run once at a time (Schedule.At) and limit how long a run takes.
	ScheduleOnce bool `json:"scheduleOnce,omitempty"`
	Plugins      bool `json:"plugins"`
	Voice        bool `json:"voice"`
	MCPTools     bool `json:"mcpTools"`
	// Timeline sync: selective session_stream delivery, cursor freshness checks, and whole-turn tail/before pages.
	SelectiveSessionTimeline bool `json:"selectiveSessionTimeline,omitempty"`
	TimelineFreshnessCheck   bool `json:"timelineFreshnessCheck,omitempty"`
	WholeTurnTimeline        bool `json:"wholeTurnTimeline,omitempty"`
	// StudioProfile advertises bot.studio.profile.request and the profile in Studio operations.
	StudioProfile bool `json:"studioProfile,omitempty"`
	// WebhookLog means webhook endpoints keep a delivery log, take a test delivery, and know senders that make their own secret (WebhookSenderSecret).
	WebhookLog bool `json:"webhookLog,omitempty"`
	// DaemonLifecycle advertises restart_server_request, shutdown_server_request, diagnostics.request and daemon.logs.request.
	DaemonLifecycle bool `json:"daemonLifecycle,omitempty"`
	// TerminalsSurviveRestart means terminals run in detached PTY workers that outlive a daemon restart.
	TerminalsSurviveRestart bool `json:"terminalsSurviveRestart,omitempty"`
	// UpdateGate advertises daemon.busy.request and daemon.prepare_restart.request, so an updating client can wait for the daemon to be idle.
	UpdateGate bool `json:"updateGate,omitempty"`
	// ArenaChecks means an arena can judge its entries with a command and the daemon remembers whose work was kept.
	ArenaChecks bool `json:"arenaChecks,omitempty"`
	// Cluster advertises daemon.cluster.get_status.request and daemon.cluster.action.request.
	Cluster bool `json:"cluster,omitempty"`
	// AgentWorker advertises session.worker.get.request, on hosts where sessions run in worker processes.
	AgentWorker bool `json:"sessionWorker,omitempty"`
	// Placement means the daemon reports its load and follows CreateWorkspaceRequest.Placement.
	Placement bool `json:"placement,omitempty"`
	// HostRules means the daemon keeps labels and taints in its placement config and follows the HostRules of a PlacementRequest, which an older daemon would ignore.
	HostRules bool `json:"hostRules,omitempty"`
	// Proxy means the daemon follows DaemonConfig.Proxy.
	Proxy bool `json:"proxy,omitempty"`
	// ProxyTest advertises proxy.test.request.
	ProxyTest bool `json:"proxyTest,omitempty"`
	// WorktreeFolder means the daemon keeps and follows DaemonConfig.Worktrees.
	WorktreeFolder bool `json:"worktreeFolder,omitempty"`
	// CloudNodes advertises the cloud.* requests.
	CloudNodes bool `json:"cloudNodes,omitempty"`
	// ControlCenter advertises the control.* requests.
	ControlCenter bool `json:"controlCenter,omitempty"`
	// ControlPages advertises control.pages.request and control.link.create.request.
	ControlPages bool `json:"controlPages,omitempty"`
	// TaskLedger advertises the task.* requests.
	TaskLedger bool `json:"taskLedger,omitempty"`
	// RemoteDesktop advertises the remote_desktop.* requests and frames.
	RemoteDesktop bool `json:"remoteDesktop,omitempty"`
	// RemoteDesktopVideo advertises remote_desktop.video.request and the remote_desktop_video_hello socket.
	RemoteDesktopVideo bool `json:"remoteDesktopVideo,omitempty"`
	// RemoteDesktopFit means a stream can show the window in front in the shape of the client's screen (RemoteDesktopStartRequest.FitWidth).
	RemoteDesktopFit bool `json:"remoteDesktopFit,omitempty"`
	// ProjectIcons advertises project.icon.request.
	ProjectIcons bool `json:"projectIcons,omitempty"`
	// Kiln advertises the kiln.* 3D build, stage movie export, and GLB read RPCs.
	Kiln bool `json:"kiln,omitempty"`
	// GoogleWork advertises the googlework.* OAuth and Google Workspace RPCs.
	GoogleWork bool `json:"googleWork,omitempty"`
	// ProjectImport advertises project.import, project.sync and the github.* sign-in requests.
	ProjectImport bool `json:"projectImport,omitempty"`
	// RepositorySkills advertises the agent.skills.repository.* requests.
	RepositorySkills bool `json:"repositorySkills,omitempty"`
	// DemoWorkspace advertises workspace.create_demo.request.
	DemoWorkspace bool `json:"demoWorkspace,omitempty"`
	// GitHost advertises the git_host.* requests, which a full Git view of a checkout runs on.
	GitHost bool `json:"gitHost,omitempty"`
	// IssueCards means a board card can be made from an issue (BoardCardUpsertRequest.Issue).
	IssueCards bool `json:"issueCards,omitempty"`
	// BoardProjects advertises the board.project.* requests.
	BoardProjects bool `json:"boardProjects,omitempty"`
	// BoardPause means a board can have hours in which it starts nothing (BoardAutoRunSetRequest.Pause).
	BoardPause bool `json:"boardPause,omitempty"`
	// BoardIssues advertises the board.issues.* requests and board.issue.open.request.
	BoardIssues bool `json:"boardIssues,omitempty"`
	// Loops advertises the schedule.loop.* requests and schedules that end on a condition (Schedule.Until).
	Loops bool `json:"loops,omitempty"`
	// ScheduleProfile means the new sessions of a schedule can start from a session profile (Schedule.ProfileID).
	ScheduleProfile bool `json:"scheduleProfile,omitempty"`
	// SessionBrief advertises session.brief.request.
	SessionBrief bool `json:"sessionBrief,omitempty"`
	// StoredRules advertises the rule.* requests: the daemon keeps the rules and gives them to every session it starts.
	StoredRules bool `json:"storedRules,omitempty"`
	// SaveFileData advertises versioned uploads (FileBeginMeta.Save).
	SaveFileData bool `json:"saveFileData,omitempty"`
	// Deploy advertises the deploy.* requests.
	Deploy bool `json:"deploy,omitempty"`
	// AddFiles advertises uploads that never replace a file (FileBeginMeta.Add).
	AddFiles bool `json:"addFiles,omitempty"`
	// Trash means the daemon can move files to the trash of its computer (FileDeleteRequest.Trash) and back.
	Trash bool `json:"trash,omitempty"`
	// FileRanges advertises downloads of a part of a file (FileBeginMeta.Length).
	FileRanges bool `json:"fileRanges,omitempty"`
	// RunningTerminals advertises terminal.running.request.
	RunningTerminals bool `json:"runningTerminals,omitempty"`
	// IdempotentSteer means a repeated SteerSessionRequest.ClientMessageID is not delivered again.
	IdempotentSteer bool `json:"idempotentSteer,omitempty"`
	// FileQuotes means the daemon gives the session the text of an AttachmentFileQuote.
	FileQuotes bool `json:"fileQuotes,omitempty"`
	// TerminalQuotes means the daemon gives the session the text of an AttachmentTerminalQuote.
	TerminalQuotes bool `json:"terminalQuotes,omitempty"`
	// ImprovePrompts advertises session.metadata.improve_prompt.request.
	ImprovePrompts bool `json:"improvePrompts,omitempty"`
	// TranslateReplies advertises session.metadata.translate.request.
	TranslateReplies bool `json:"translateReplies,omitempty"`
	// SuggestReplies advertises session.metadata.suggest_replies.request.
	SuggestReplies bool `json:"suggestReplies,omitempty"`
	// SwarmStatus advertises swarm.status.request and swarm.events.request.
	SwarmStatus bool `json:"swarmStatus,omitempty"`
	// McpDirectory advertises mcp_directory.search.request.
	McpDirectory bool `json:"mcpDirectory,omitempty"`
	// FleetSync advertises hub.fleet.sync.request.
	FleetSync bool `json:"fleetSync,omitempty"`
}

// Protocols is the range of wire protocol versions the daemon speaks.
func (p ServerInfoPayload) Protocols() ProtocolRange {
	return AnnouncedProtocols(p.MinProtocolVersion, p.ProtocolVersion)
}

// ServerInfoPayload is sent immediately after accepting a hello handshake.
type ServerInfoPayload struct {
	BuildSHA256 string `json:"buildSHA256,omitempty"`
	Status      string `json:"status"` // "server_info"
	ServerID    string `json:"serverId"`
	Hostname    string `json:"hostname"`
	Version     string `json:"version"`
	// ProtocolVersion and MinProtocolVersion are the newest and the oldest wire protocol version the daemon speaks (see AnnouncedProtocols).
	ProtocolVersion    int `json:"protocolVersion,omitempty"`
	MinProtocolVersion int `json:"minProtocolVersion,omitempty"`
	// SessionProtocol is the version this connection uses, the newest both sides speak. The client fills it in for daemons that do not send it.
	SessionProtocol int            `json:"sessionProtocol,omitempty"`
	OS              string         `json:"os,omitempty"`
	Arch            string         `json:"arch,omitempty"`
	HomeDir         string         `json:"homeDir,omitempty"`
	Generation      int64          `json:"generation"`
	Features        ServerFeatures `json:"features"`
	// Access describes the authority granted to this session (a pointer keeps the payload comparable for reactive signals).
	Access *SessionAccess `json:"access,omitempty"`
	// IssuedCredential is set once, when the hello redeemed a pairing invitation: the client stores it and sends it as its auth token from then on.
	IssuedCredential string `json:"issuedCredential,omitempty"`
}

// MaxOutboundBufferBytes is the per-socket outbound high-water mark (8 MiB).
const MaxOutboundBufferBytes = 8 * 1024 * 1024

// TerminalSoftBackpressureBytes is the terminal soft backpressure threshold (4 MiB).
const TerminalSoftBackpressureBytes = 4 * 1024 * 1024
