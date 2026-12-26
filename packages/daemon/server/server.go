//go:build !js

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
	"github.com/yldm-ai/kaji/packages/daemon/boards"
	"github.com/yldm-ai/kaji/packages/daemon/bots"
	"github.com/yldm-ai/kaji/packages/daemon/browsertools"
	"github.com/yldm-ai/kaji/packages/daemon/canvas"
	"github.com/yldm-ai/kaji/packages/daemon/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/deploy"
	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/githost"
	"github.com/yldm-ai/kaji/packages/daemon/hub"
	"github.com/yldm-ai/kaji/packages/daemon/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/mcpdirectory"
	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/nettunnel"
	"github.com/yldm-ai/kaji/packages/daemon/placement"
	"github.com/yldm-ai/kaji/packages/daemon/plugins"
	"github.com/yldm-ai/kaji/packages/daemon/power"
	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/proxyenv"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/daemon/review"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/scripts"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/session/locks"
	"github.com/yldm-ai/kaji/packages/daemon/skills"
	"github.com/yldm-ai/kaji/packages/daemon/speech"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/terminal"
	"github.com/yldm-ai/kaji/packages/daemon/trash"
	"github.com/yldm-ai/kaji/packages/daemon/tunnels"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
	"github.com/yldm-ai/kaji/packages/daemon/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"golang.org/x/sync/singleflight"
)

var Version = "0.1.0.1"

// Options configures a Kaji daemon server instance.
type Options struct {
	StudioPractice bool
	PracticeLAN    bool // let a practice daemon listen on a private network address, where every client needs an invitation or a password
	HomeDir        string
	ListenAddr     string // overrides config.yaml if non-empty
	DesktopManaged bool
	// ServiceManaged marks a daemon launched by launchd or systemd from `kaji daemon service install`.
	ServiceManaged bool
	// Listener takes the daemon's connections instead of a TCP port of its own; clients reach it at PublicAddr through the balancer process BalancerPID (see package cluster).
	Listener    net.Listener
	PublicAddr  string
	BalancerPID int
	// ClusterStatus reports the daemons behind the same balancer; nil without one.
	ClusterStatus func() protocol.ClusterStatus
	// ClusterAction starts an action on them. It returns before the action replaces this daemon.
	ClusterAction func(protocol.ClusterActionRequest) error
	// AdoptScripts reads the scripts of draining daemons, which this one shows and controls; nil without a balancer.
	AdoptScripts scripts.Source
	// WorkerLink connects to the processes that run sessions and terminals; nil without a balancer.
	WorkerLink   workerlink.Dialer
	WebUIHandler http.Handler // optional embedded web client handler
	// ChangeRequestPollInterval overrides the 20s PR polling interval (tests).
	ChangeRequestPollInterval time.Duration
	// RecapIdle overrides how long a session must be quiet before it gets a recap (tests).
	RecapIdle time.Duration
	// ResourceSampleInterval and ResourceThresholds override the host pressure sampler's 15s interval and default thresholds (tests).
	ResourceSampleInterval time.Duration
	ResourceThresholds     *resources.Thresholds
	// MachineLoad overrides the machine status that placement measures (tests).
	MachineLoad func() protocol.MachineStatus
	// GCBuildCaches and GCDiskFree replace the build caches of the computer and the free space of its disks for garbage collection (tests).
	GCBuildCaches []string
	GCDiskFree    func(dir string) uint64
	// SleepAssertion replaces the OS lock that keeps the computer awake (tests).
	SleepAssertion power.AcquireFunc
	// Cloud replaces the clouds and machines of cloud nodes (tests).
	Cloud *CloudOptions
	// Fleet replaces the addresses that daemons tell each other (tests).
	Fleet *FleetOptions
	// RemoteDesktopBackend replaces the OS screen capture and input backend (tests).
	RemoteDesktopBackend remotedesktop.Backend
	// RemoteDesktopDevices replaces the attached phones and emulators (tests); with a RemoteDesktopBackend and without this there are none.
	RemoteDesktopDevices remotedesktop.Devices
	// RemoteDesktopVideo replaces the video session's worker process (tests).
	RemoteDesktopVideo func(ctx context.Context, stream io.ReadWriteCloser) error
	// OnLifecycle receives restart/shutdown requests after the daemon has closed itself; nil means restart RPCs are refused and shutdown only closes the daemon.
	OnLifecycle func(LifecycleIntent)
	// WorkerBinary is the kaji CLI executable used for detached terminal and agent workers; empty falls back to the current executable when it is the kaji CLI.
	WorkerBinary string
	// Providers are registered beside the configured providers and kept across provider reloads (tests and embedders that bring their own session).
	Providers []providers.Provider
	// DeployTarget replaces the platforms that the targets of a workspace's project file name (tests). The file is still read, and no credential for a platform is needed.
	DeployTarget func(workspaceID, target string) deployer.Target
	// GitHub replaces the GitHub that the daemon signs in to (tests).
	GitHub *GitHubOptions
	// McpDirectory replaces the registry that the daemon searches for MCP servers (tests).
	McpDirectory mcpdirectory.Client
}

// Daemon is the full Paseo-compatible local/remote session orchestration server.
type Daemon struct {
	cfgMgr    *config.Manager
	store     *store.Store
	git       *git.Service
	files     *files.Service
	providers *providers.Registry
	// agentWorkers runs sessions in processes that outlive the daemon; nil where they are not available.
	agentWorkers  *agentworker.Host
	workerUpdates workerUpdates
	sessions      *session.Manager
	profiles      *profiles.Manager
	terminals     *terminal.Manager
	scripts       *scripts.Manager
	schedules     *schedule.Runner
	// boards keeps the Kanban boards and moves their cards as card sessions work (see handlers_boards.go).
	boards *boards.Dispatcher
	// bots manages persistent Orca Bots, their memory/soul files, items, groups, Look Around, and webhooks (see handlers_bots.go).
	bots      *bots.Service
	plugins   *plugins.Manager
	usage     *usage.Service
	workflows *workflows.Engine
	skills    *skills.Manager
	tunnels   *tunnels.Manager
	hub       *hub.Manager
	// cloud owns the machines that this daemon created in public clouds (see cloud.go).
	cloud   *cloud.Manager
	speech  *speech.Service
	mcp     *mcp.Server
	prompts *prompts.Library
	// reviews runs the review session (see handlers_review.go).
	reviews   *review.Runner
	watcher   *workspaceWatcher
	resources *resources.Monitor
	// eventHooks sends session and host events to the configured webhook (see event_hooks.go).
	eventHooks *eventHooks
	// control follows the connected hosts while this daemon is the control center (see control_center.go).
	control       *controlCenter
	hostEvents    *hostEvents
	tasks         *taskLedger
	remoteDesktop *remotedesktop.Service
	// remoteVideo serves a video session on a stream until ctx ends, nil where this daemon cannot; its tickets are apart from the tunnels'.
	remoteVideo        func(ctx context.Context, stream io.ReadWriteCloser) error
	remoteVideoTickets *nettunnel.Service
	gauge              *placement.Gauge
	placing            singleflight.Group
	conn               *connectedHostsState // connected clients, host links/routes, network tunnel

	// secrets keeps the write-only secrets injected into workspace processes and masked in their output (see handlers_secrets.go).
	secrets           *secrets.Service
	preferencesMu     sync.Mutex
	preferencesCached protocol.SessionPreferences
	preferencesRaw    json.RawMessage
	preferencesLoaded bool
	preferencesStored bool

	metadataSvcOnce sync.Once
	metadataSvc     *metadata.Service

	acpPathMu      sync.Mutex
	acpPathEnv     string
	acpPathExpires time.Time
	acpPathCached  map[string]bool

	// awake holds the host sleep assertion per DaemonConfig.KeepAwake.
	awake *power.Holder
	// screenOn keeps the display on while someone watches it (see screenWatchedChanged).
	screenOn   *power.Holder
	screenOnMu sync.Mutex
	unsubAwake func()
	// gate tracks the work that blocks a restart and the prepare_restart hold (see update_gate.go).
	gate updateGate

	browserMu      sync.Mutex
	browserWaiters map[string]chan protocol.BrowserCommandResult
	browserTools   *browsertools.Broker

	prLatchMu   sync.Mutex
	openPRLatch map[string]string
	cr          *changeRequestRuntime
	locks       *locks.Table
	canvases    *canvas.Boards // pictures painted by swarms

	creationOnce sync.Once
	creation     *creationService

	attn attentionRouter
	// ship serializes restack verification (see handlers_ship.go).
	ship shipState
	// snooze wakes snoozed workspaces at their wake time.
	snooze snoozeWaker
	// attnDispatch tracks in-flight attention dispatches and pushes, which read the store; Close waits for them before closing it.
	attnDispatch sync.WaitGroup

	lifecycle worktreeLifecycle
	// replaceProvidersMu orders the replacements of the provider registry (replaceProviders).
	replaceProvidersMu sync.Mutex
	// worktreeOwnersMu guards the record of worktree manager plugins (recordWorktreeOwner).
	worktreeOwnersMu sync.Mutex
	// cleanup runs the workspace cleanup rules daily and remembers measured worktree sizes.
	cleanup workspaceCleanup
	gc      *collector
	// stopSessionArchive ends the job that archives finished sessions.
	stopSessionArchive func()
	moves              sessionMoves
	// stopDatabaseCopies ends the daily copies of the database.
	stopDatabaseCopies func()
	// searchBackfill indexes timelines older than the session search index.
	searchBackfill searchBackfill
	// mirrors runs this host's mirrors of connected hosts' workspaces; mirrorSrc serves this host's workspaces to their mirrors.
	mirrors   mirrorRuntime
	mirrorSrc mirrorSources

	diffSubs checkoutDiffSubs
	// reviewNotesMu serializes the read-modify-write of diff review notes across clients.
	reviewNotesMu sync.Mutex

	kiln       kilnState
	gitHost    *githost.Service
	deploys    *deploy.Service
	googlework googleWorkState
	mcpSignIns mcpSignIns
	pulls      *pullRequestEvents
	imports    *projectImports

	dirSyncOnce sync.Once
	dirSync     *directorySync

	httpServer *http.Server
	listener   net.Listener
	listenAddr string
	opts       Options

	instanceLock    *config.InstanceLock
	localCredential string
	fleet           fleetState
	pages           *controlPagesServer
	// accessMu serializes principal-bound admission with grant updates and revocation.
	accessMu sync.Mutex
	// mcpAuthFailures throttles failed bearer attempts on /mcp/sessions per remote address.
	mcpAuthFailures authFailureLimiter
	// webhookAdmission rate-limits deliveries to schedule and workflow webhook endpoints.
	webhookAdmission *schedule.WebhookAdmission
	// webhookRefusals bounds how many refused deliveries are written to the delivery log.
	webhookRefusals *schedule.WebhookAdmission
	// webhookTests are the test deliveries that are on their way, by delivery id.
	webhookTests sync.Map // string -> chan protocol.HookDelivery

	// arenaChecks judges the entries of arenas with their check command.
	arenaChecks *arenaChecks

	mu         sync.RWMutex
	clients    map[string]*wsClient
	clientSnap atomic.Pointer[[]*wsClient]
	subHub     subscriptionHub
	unsubAg    func()
	unsubHook  func()
	startedAt  time.Time
	closed     bool
	// draining keeps the running scripts when the daemon closes (see Drain).
	draining bool

	rootRealMu    sync.RWMutex
	rootRealCache map[string]cachedRealPath

	healthPrefixOnce sync.Once
	healthPrefix     []byte

	botTemplatesOnce sync.Once
	botTemplatesRaw  json.RawMessage

	log     *slog.Logger
	logFile *config.LogFile
	// lifecycleOnce makes the first restart/shutdown request the only one acted on.
	lifecycleOnce sync.Once
	// tidyingStorage is set while the database is written anew.
	tidyingStorage atomic.Bool
}

type pendingFileUpload struct {
	meta protocol.FileBeginMeta
	buf  []byte
	// move streams a part of a session move package to the staging area instead of buf (see handlers_move.go).
	move *moveUpload
	// add streams a new file of the workspace to its place instead of buf.
	add *files.NewFile
}

type wsClient struct {
	id            string
	clientID      string
	clientType    protocol.ClientType
	transport     relay.Transport
	authenticated bool
	authFlag      atomic.Bool
	permBits      atomic.Uint32
	sendMu        sync.Mutex
	sendClosed    bool
	sendCh        chan outboundFrame
	bufBytes      atomic.Int64
	termBytes     atomic.Int64 // the part of bufBytes that is terminal output
	pageMu        sync.Mutex   // held while a history page waits for its turn
	closedFlag    atomic.Bool
	mu            sync.Mutex
	closed        bool
	termDetach    map[string]func() // what to end when the connection closes, by key (onClose)
	fileUploads   map[uint32]*pendingFileUpload
	labelSub      bool

	meta             connMeta
	connectedAt      time.Time
	appVersion       string
	principalID      string
	principalName    string
	perms            sessionPermissions
	issuedCredential string
	subs             clientSubscriptions
	presence         *protocol.ClientHeartbeat // latest client_heartbeat; nil until the client sends one
	canvasStops      map[string]func()         // session ID -> end of the watch of its canvas
	fileSubs         map[string]func()         // file.subscribe subscription ID -> unsubscribe
	clientsSub       bool                      // observes daemon.clients.changed
	clientsSubAll    bool                      // observation includes CLI/MCP sessions
}

type outboundFrame struct {
	msgType  websocket.MessageType
	data     []byte
	terminal bool // output of a terminal, which termBytes counts
}

// Start bootstraps storage, providers, sessions, PTY worker, MCP server, scheduler, and HTTP/WS listeners.
func Start(opts Options) (*Daemon, error) {
	if opts.StudioPractice {
		if err := preparePracticeHome(opts); err != nil {
			return nil, err
		}
	}
	cfgMgr, err := config.Open(opts.HomeDir)
	if err != nil {
		return nil, err
	}
	if !opts.StudioPractice {
		if _, e := os.Stat(filepath.Join(cfgMgr.HomeDir(), practiceMarker)); e == nil {
			return nil, errors.New("start this isolated home with --studio-practice")
		} else if !os.IsNotExist(e) {
			return nil, e
		}
	}
	if opts.PracticeLAN && !cfgMgr.PasswordConfigured() {
		// Without a password every client on this computer would be the owner. Nobody learns this one: devices pair with an invitation.
		if err := cfgMgr.SetPassword(rand.Text()); err != nil {
			return nil, err
		}
	}
	// Single-instance lock: two daemons must never share one KAJI_HOME (SQLite, PID record, PTY workers).
	lock, err := cfgMgr.AcquireLock()
	if err != nil {
		return nil, err
	}
	st, err := store.OpenVersion(cfgMgr.HomeDir(), Version)
	if err != nil {
		lock.Release()
		return nil, err
	}
	if err := cfgMgr.SaveMigrated(); err != nil {
		_ = st.Close()
		lock.Release()
		return nil, err
	}
	workerBin := opts.WorkerBinary
	if workerBin == "" {
		workerBin = resolvePTYWorkerBinary()
	}
	workers := startAgentWorkers(workerBin, cfgMgr.HomeDir(), opts)
	d := &Daemon{
		cfgMgr:           cfgMgr,
		agentWorkers:     workers,
		gauge:            placement.NewGauge(),
		store:            st,
		git:              git.NewService(),
		files:            files.NewService(),
		providers:        opts.providerRegistry(cfgMgr.Config(), cfgMgr.HomeDir(), workers),
		plugins:          plugins.NewManager(st),
		profiles:         profiles.NewManager(st),
		usage:            usage.NewService(st),
		tunnels:          tunnels.NewManager(),
		hub:              hub.NewManager(st),
		secrets:          secrets.NewService(st, cfgMgr.HomeDir()),
		speech:           speech.NewService(func() protocol.SpeechConfig { return cfgMgr.Config().Speech }).WithHomeDir(cfgMgr.HomeDir()),
		browserWaiters:   make(map[string]chan protocol.BrowserCommandResult),
		browserTools:     browsertools.NewBroker(browsertools.DefaultTimeout),
		openPRLatch:      make(map[string]string),
		opts:             opts,
		webhookAdmission: schedule.NewWebhookAdmission(),
		webhookRefusals:  schedule.NewWebhookAdmission(),
		clients:          make(map[string]*wsClient),
		startedAt:        time.Now().UTC(),
		instanceLock:     lock,
	}
	d.gitHost = githost.New(githost.Options{
		Workspace: d.gitHostWorkspace,
		Refuse: func() error {
			if d.restartHeld() {
				return errRestartHold
			}
			return nil
		},
		Changed: d.busyChanged,
	})
	d.deploys = deploy.New(deploy.Options{
		Workspace: d.gitHostWorkspace,
		Secrets:   d.secrets.Env,
		Redactor: func(workspaceID string) *secrets.Redactor {
			return d.secrets.Redactor(workspaceID, deploy.ServerNames...)
		},
		Refuse: func() error {
			if d.restartHeld() {
				return errRestartHold
			}
			return nil
		},
		Changed: d.busyChanged,
		Target:  opts.DeployTarget,
	})
	d.openLog()
	if err := d.useProxy(nil); err != nil {
		d.logger().Warn("the proxy is not in use", "err", err)
	}
	d.git.Log, d.git.Home = d.log, cfgMgr.HomeDir()
	d.git.WorktreeRoot = d.worktreeRoot
	d.imports = d.newProjectImports()
	d.pulls = &pullRequestEvents{d: d, remotes: make(map[string]string)}
	d.logger().Info("daemon starting", "version", Version, "pid", os.Getpid(), "home", cfgMgr.HomeDir(), "desktopManaged", opts.DesktopManaged)
	d.awake = d.newKeepAwake(opts.SleepAssertion)
	d.screenOn = power.NewDisplayHolder()
	d.skills = skills.NewManager(cfgMgr.HomeDir())
	d.skills.Snapshot = d.git.RemoteSnapshot
	// Refresh installed orchestration skills to this daemon's bundle; never installs fresh or deletes.
	go func() { _, _ = d.skills.AutoUpdate() }()
	d.plugins.SeedBuiltins()
	d.plugins.SyncProviders(d.providers, cfgMgr.Config())
	d.registerOptionProviders(d.providers)
	d.usage.SetPluginFilter(d.plugins.IsEnabled)
	if settings, err := d.plugins.GetSettings("cloudflared-tunnel"); err == nil {
		if bp, _ := settings["binaryPath"].(string); bp != "" {
			d.tunnels.SetBinaryPath("cloudflared", bp)
		}
	}
	am, err := session.NewManager(st, d.providers)
	if err != nil {
		_ = st.Close()
		lock.Release()
		d.closeLog()
		return nil, err
	}
	d.sessions = am
	secret := cfgMgr.KeyPair().SecretKey
	am.SetSessionTokenKey(secret[:])
	am.SetSecretSource(sessionSecrets{d: d})
	am.SetWorktreeEnv(d.sessionWorktreeEnv)
	am.SetSharedMcpServers(d.sharedMcpServers)
	am.SetWorktreeLister(d.git.ListWorktrees)
	am.SetHandoffTokenBudget(func() int { return d.cfgMgr.Config().EffectiveHandoffTokenBudget() })
	am.SetTurnStallMinutes(func() int { return cfgMgr.Config().TurnStallMinutes })
	am.SetLimitConfig(cfgMgr.Config)
	d.initPluginRuntime()
	d.wireLiveUsage()
	d.wireAutoReview()
	d.wireTitleGenerator()
	d.wireRecaps()
	d.wireSuggestedReplies()
	d.wireSessionReader()
	d.workflows = workflows.NewEngine(st, am, func(run protocol.WorkflowRun) {
		d.keepAwakeWorkflowRun(run)
		d.trackWorkflowRun(run)
		d.broadcastSessionEvent(protocol.MsgWorkflowUpdateEvent, run)
	})
	d.terminals = terminal.NewManager(func(info protocol.TerminalInfo) {
		d.broadcastSessionEvent(protocol.MsgTerminalUpdateEvent, info)
	})
	if workerBin != "" {
		d.terminals.SetWorkerLauncher(workerBin, []string{"_pty-worker"}, cfgMgr.HomeDir())
		d.terminals.SetWorkerLink(opts.WorkerLink)
		d.terminals.RestoreDetached()
	}
	d.scripts = scripts.NewManager(func(st protocol.ScriptStatus) {
		d.broadcastSessionEvent(protocol.MsgScriptUpdateEvent, st)
		d.onScriptStatusForTunnels(st)
	})
	d.scripts.SetOutputRedactor(d.secretRedactor)
	d.scripts.SetWorkspaceDir(func(workspaceID string) string {
		ws, _, err := d.store.GetWorkspace(workspaceID)
		if err != nil {
			return ""
		}
		return ws.Cwd
	})
	sched, err := schedule.NewRunner(st, am, func(sc protocol.Schedule) {
		d.broadcastSessionEvent(protocol.MsgScheduleUpdateEvent, sc)
	})
	if err != nil {
		_ = st.Close()
		lock.Release()
		d.closeLog()
		return nil, err
	}
	d.schedules = sched
	sched.SetWorkspaceOps(scheduleWorkspaceOps{d: d})
	sched.SetNotifyAvailable(d.scheduleNotifyAvailable)
	sched.SetLimits(func() protocol.SchedulesConfig { return cfgMgr.Config().Schedules })
	d.boards = d.newBoardDispatcher()
	d.bots = d.newBotsService()
	sched.SetRuntimeListener(func(snap protocol.ScheduleRuntimeSnapshot) {
		d.broadcastSessionEvent(protocol.MsgScheduleRuntimeSnapshot, snap)
		d.busyChanged()
		// A freed run slot may let a board's auto-run start its next card.
		d.boards.Kick()
	})
	d.wireKeepAwake()
	d.wireUpdateGate()
	d.cr = d.newChangeRequestRuntime(opts.ChangeRequestPollInterval)
	sched.SetPRTriggers(d.cr.triggers)
	d.locks = d.newLockTable()
	d.canvases = canvas.NewBoards(st)
	d.prompts = prompts.NewLibrary(st, d.git, am, cfgMgr.Config)
	d.reviews = review.NewRunner(st, am, d.git, d.prompts, cfgMgr.Config, reviewHost{d: d})
	d.mcp = mcp.NewServer(st, am, d.git, mcp.ExtendedDeps{
		Profiles:       d.profiles,
		Prompts:        d.prompts,
		Reviews:        d.reviews,
		Workflows:      d.workflows,
		ChangeRequests: d.cr.watches,
		Locks:          d.locks,
		Canvases:       d.canvases,
		Browser:        daemonBrowserTools{d: d},
		Computer:       daemonComputerTools{d: d},
		Ops:            daemonOps{d: d},
		Boards:         d.boards,
		Bots:           d.bots,
		MachineStatus:  func(ctx context.Context) protocol.MachineStatus { return d.resources.MachineStatus(ctx) },
		HostLoad:       d.hostLoad,
		Config:         cfgMgr.Config,
		Principal:      d.activePrincipal,
		ReadDir:        func(ctx context.Context, dir string) error { return d.checkReadable(ctx, dir) },
	})
	if w, werr := newWorkspaceWatcher(d.git, func(cwd string, status protocol.CheckoutStatus) {
		d.broadcastSessionEvent(protocol.MsgCheckoutStatusEvent, map[string]any{
			"cwd":    cwd,
			"status": status,
		})
		d.maybeAutoArchiveMergedPR(cwd, status)
	}); werr == nil {
		d.watcher = w
		d.watcher.SetOnDirty(d.files.InvalidateGitStatus)
		d.watcher.SetOnTouch(func(root string) {
			d.touchWorkspaceMirrors(root)
			d.refreshCheckoutDiffs(root)
		})
		d.watcher.StartPoll(prPollInterval, d.autoArchivePollRoots)
		if existingWS, err := st.ListWorkspaces(false); err == nil {
			for _, ws := range existingWS {
				d.watcher.Watch(ws.Cwd)
			}
		}
	}

	d.unsubAg = am.Subscribe("daemon-ws-hub", session.Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) {
			d.broadcastSessionUpdate(&snap)
			d.retireSessionPush(snap)
			d.followPointer(snap)
		},
		OnAttention: func(sig session.AttentionSignal) {
			d.goAttention(func() { d.dispatchSessionAttention(sig) })
		},
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			d.broadcastStreamEvent(&ev)
		},
		OnTurnSettled: func(ev session.TurnSettled) {
			d.boards.TurnSettled(ev)
			d.settleShipTurn(ev)
			if (ev.Failed || ev.Canceled) && !ev.Continues && ev.Session.Labels[protocol.LabelCanvas] != "" {
				d.canvases.Drop(ev.Session.ID)
			}
		},
		OnDeleted: func(sessionID string) {
			d.attn.forgetSession(sessionID)
			d.canvases.Forget(sessionID)
			d.canvases.Drop(sessionID)
			_ = d.store.DeleteCanvas(sessionID)
			d.retireSessionPush(protocol.SessionSnapshot{ID: sessionID})
			d.broadcastSessionEvent(protocol.MsgSessionDeletedEvent, map[string]string{"sessionId": sessionID})
		},
	})
	d.watchAgentWorkers()
	d.startLocks()
	d.scheduleSnoozeWake()
	d.wireWorkflowHooks()
	d.arenaChecks = startArenaChecks(d)
	d.gc = newCollector(cfgMgr.HomeDir())
	d.startEventHooks()
	// It reports merged pull requests as events.
	d.cr.start()
	d.startResources()
	d.startRemoteDesktop(workerBin)
	d.schedules.SetBotChat(func(ctx context.Context, botID, prompt, source string) (string, error) {
		res, err := d.bots.Chat(ctx, protocol.BotChatRequest{
			BotID:  botID,
			Prompt: prompt,
			Source: source,
		})
		if err != nil {
			return "", err
		}
		return res.Session.ID, nil
	})
	d.schedules.ResumeQueuedTriggers()
	d.boards.Start()
	cut := d.sessions.TakeCutTurns()
	for _, ev := range cut {
		d.boards.TurnSettled(ev)
	}
	d.bots.Start()
	for _, ev := range cut {
		d.bots.TurnCut(ev)
	}
	d.reviews.Start()
	d.recoverShipState()
	d.scheduleWorkspaceCleanup()
	d.stopSessionArchive = d.startSessionArchive()
	d.startSearchBackfill()
	d.stopDatabaseCopies = startDatabaseCopies(cfgMgr.HomeDir())

	addr := opts.ListenAddr
	if addr == "" {
		addr = cfgMgr.Config().ListenAddr
	}
	if addr == "" {
		addr = "127.0.0.1:6767"
	}
	ln := opts.Listener
	if ln == nil {
		ln, err = net.Listen("tcp", addr)
	}
	if err != nil {
		d.logger().Error("daemon listen failed", "addr", addr, "err", err)
		d.Close()
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	d.listener = ln
	d.listenAddr = ln.Addr().String()
	if opts.Listener != nil {
		d.listenAddr = opts.PublicAddr
	}
	d.configureSessionTools()
	d.configureServiceBindHost()
	d.scripts.SetListenHost(d.listenAddr)

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", d.handleWS)
	d.pages = newControlPagesServer(d)
	d.startConnectedHosts()
	// Placement asks it which hosts take work.
	if err := d.startCloud(); err != nil {
		d.logger().Error("read cloud nodes; their machines are not watched", "error", err)
	}
	d.startPlacement()
	d.hostEvents.start()
	mux.HandleFunc("/health", d.handleHealth)
	d.handlePages(mux, false)
	mux.Handle("/hooks/activity", d.authMiddleware(http.HandlerFunc(d.handleHookActivity)))
	mux.HandleFunc(protocol.WebhookPathPrefix, d.handleScheduleWebhook)
	mux.HandleFunc(botWebhookPathPrefix, d.handleBotWebhook)
	mux.HandleFunc(terminalActivityPath, d.handleTerminalActivity)
	d.setupTerminalActivity()
	mux.Handle("/mcp/sessions", d.sessionMCPHandler())
	mux.Handle(mcpServersPath+"{scope}/{name}", d.signedInMcpHandler())
	mux.Handle(plugins.ToolsPathPrefix, d.plugins.ToolsHandler())
	if opts.WebUIHandler != nil {
		mux.Handle("/", opts.WebUIHandler)
	} else {
		mux.HandleFunc("/", d.handleIndex)
	}

	if opts.AdoptScripts != nil {
		if err := d.scripts.Adopt(opts.AdoptScripts); err != nil {
			d.logger().Warn("the scripts of draining daemons are not shown", "err", err)
		}
	}

	if cred, err := cfgMgr.WriteLocalCredential(); err == nil {
		d.localCredential = cred
	}

	d.httpServer = &http.Server{
		Handler:           d.securityMiddleware(mux),
		ReadHeaderTimeout: 15 * time.Second,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			if c, ok := conn.(interface{ SetWriteBuffer(bytes int) error }); ok {
				_ = c.SetWriteBuffer(socketSendBytes)
			}
			relay.KeepReadBuffer(conn)
			return ctx
		},
	}

	buildSHA, _ := ExecutableSHA256()
	_ = cfgMgr.WritePID(config.PIDRecord{
		StudioRevision: protocol.StudioProtocolRevision,
		PID:            os.Getpid(),
		ListenAddr:     d.listenAddr,
		ServerID:       cfgMgr.ServerID(),
		Version:        Version,
		BuildSHA256:    buildSHA,
		DesktopManaged: opts.DesktopManaged,
		ServiceManaged: opts.ServiceManaged,
		StartedAt:      d.startedAt,
		Executable:     daemonExecutable(),
		BalancerPID:    opts.BalancerPID,
	})

	go func() {
		_ = d.httpServer.Serve(ln)
	}()
	d.pages.start()
	d.startPluginRuntime()
	d.schedules.ResumeRuns()
	// Prompts the previous daemon held for its restart start now.
	d.sessions.ReattachSessions()
	go d.sessions.ResumeHeldTurns()
	// Sessions whose turn ended with the previous daemon continue. Not before the port is open: a daemon that cannot open it closes at once, and closing marks the sessions that go on in their workers too.
	go d.sessions.ResumeRecoveredSessions("")
	if opts.StudioPractice {
		d.bots.StartPractice(func(err error) { d.logger().Error("studio rehearsal paused", "error", err) })
	}
	d.logger().Info("daemon listening", "addr", d.listenAddr, "serverId", cfgMgr.ServerID())
	return d, nil
}

// Addr returns the actual bound TCP address (host:port).
func (d *Daemon) Addr() string { return d.listenAddr }

// WSURL returns the WebSocket endpoint URL for local clients.
func (d *Daemon) WSURL() string { return "ws://" + d.listenAddr + "/ws" }

// PublicKeyBase64 returns the daemon's X25519 static public key encoded as standard base64.
func (d *Daemon) PublicKeyBase64() string { return relay.EncodeKeyBase64(d.cfgMgr.KeyPair().PublicKey) }

// ServerID returns the daemon's stable server identifier.
func (d *Daemon) ServerID() string { return d.cfgMgr.ServerID() }

func (d *Daemon) rebuildClientSnapLocked() {
	if len(d.clients) == 0 {
		d.clientSnap.Store(nil)
		return
	}
	snap := make([]*wsClient, 0, len(d.clients))
	for _, c := range d.clients {
		snap = append(snap, c)
	}
	d.clientSnap.Store(&snap)
}

// addClient registers a connection, unless the daemon is closing.
func (d *Daemon) addClient(c *wsClient) bool {
	c.subs.attach(&d.subHub, c)
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		c.subs.detach()
		return false
	}
	if d.clients == nil {
		d.clients = make(map[string]*wsClient)
	}
	d.clients[c.id] = c
	d.rebuildClientSnapLocked()
	d.mu.Unlock()
	return true
}

func (d *Daemon) removeClient(c *wsClient) {
	d.mu.Lock()
	delete(d.clients, c.id)
	d.rebuildClientSnapLocked()
	d.mu.Unlock()
	c.subs.detach()
}

func (d *Daemon) clientsSnapshot() []*wsClient {
	if p := d.clientSnap.Load(); p != nil {
		return *p
	}
	return nil
}

// Close gracefully stops the HTTP/WS server, terminals, scripts, schedules, and SQLite database.
func (d *Daemon) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	clients := make([]*wsClient, 0, len(d.clients))
	for _, c := range d.clients {
		clients = append(clients, c)
	}
	d.clients = make(map[string]*wsClient)
	d.clientSnap.Store(nil)
	d.mu.Unlock()
	d.subHub.clear()
	if d.pages != nil {
		d.pages.close()
	}
	if d.hostEvents != nil {
		d.hostEvents.close()
	}
	if d.eventHooks != nil {
		d.eventHooks.close()
	}
	if d.sessions != nil {
		d.sessions.CaptureRunningForRestart()
	}
	if d.agentWorkers != nil {
		// Turns that run in workers go on; the next daemon takes them up again.
		d.agentWorkers.Detach()
	}
	// After running turns were marked for resume: stopping the providers kills their helper processes (Claude sessions), which ends those turns.
	if d.providers != nil {
		d.providers.Close()
	}
	d.stopMirrors()
	if d.cloud != nil {
		d.cloud.Close()
	}
	d.stopConnectedHosts()
	d.kiln.cancelAll()
	if d.remoteDesktop != nil {
		// Gives a fitted window its place back.
		d.remoteDesktop.StopStreams("")
	}
	d.gitHost.Close()
	d.deploys.Close()
	d.googlework.closeAll()
	d.imports.close()
	if d.tunnels != nil {
		d.tunnels.CloseAll()
	}
	d.files.Close()
	if d.plugins != nil {
		d.plugins.Close()
	}
	if d.watcher != nil {
		d.watcher.Close()
	}
	if d.cr != nil {
		d.cr.close()
	}
	if d.locks != nil {
		d.locks.Close()
	}
	if d.resources != nil {
		d.resources.Close()
	}
	if d.unsubAg != nil {
		d.unsubAg()
	}
	if d.reviews != nil {
		d.reviews.Close()
	}
	if d.unsubHook != nil {
		d.unsubHook()
	}
	if d.arenaChecks != nil {
		d.arenaChecks.close()
	}
	if d.unsubAwake != nil {
		d.unsubAwake()
	}
	d.closeUpdateGate()
	for _, c := range clients {
		c.close()
	}
	// After the clients are gone, so that they resend the request instead of being told that it failed.
	d.creationService().close()
	if d.workflows != nil {
		d.workflows.Close()
	}
	if d.schedules != nil {
		d.schedules.Close()
	}
	if d.boards != nil {
		d.boards.Close()
	}
	if d.bots != nil {
		d.bots.Close()
	}
	d.stopWorkspaceCleanup()
	if d.gc != nil {
		d.gc.stop()
	}
	if d.stopSessionArchive != nil {
		d.stopSessionArchive()
	}
	d.stopSearchBackfill()
	if d.stopDatabaseCopies != nil {
		d.stopDatabaseCopies()
		d.stopDatabaseCopies = nil
	}
	d.lifecycle.stopAll()
	if d.awake != nil {
		d.awake.Close()
	}
	proxyenv.Set(nil, nil)
	if d.screenOn != nil {
		d.screenOn.Close()
	}
	if d.scripts != nil && !d.draining {
		d.scripts.Close()
	}
	if d.terminals != nil {
		d.terminals.DetachAll()
	}
	if d.httpServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = d.httpServer.Shutdown(ctx)
		cancel()
	}
	if d.cfgMgr != nil {
		if d.opts.BalancerPID == 0 {
			d.cfgMgr.ClearPIDIfOwned(os.Getpid(), d.startedAt)
		}
		d.cfgMgr.DeleteLocalCredential()
	}
	d.stopSnoozeWake()
	d.attnDispatch.Wait()
	if d.sessions != nil {
		d.sessions.SaveText()
		d.sessions.CloseCheckpoints()
	}
	if d.store != nil {
		_ = d.store.Close()
	}
	d.logger().Info("daemon stopped")
	d.closeLog()
	d.instanceLock.Release()
}

type healthResponse struct {
	Status    string `json:"status"`
	ServerID  string `json:"serverId"`
	Version   string `json:"version"`
	UptimeSec int    `json:"uptimeSec"`
}

var (
	contentTypeJSONHeaderVal = []string{"application/json"}[:1:1]
	healthBufPool            = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 256)
			return &b
		},
	}
)

func (d *Daemon) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header()["Content-Type"] = contentTypeJSONHeaderVal
	d.healthPrefixOnce.Do(func() {
		serverID := d.cfgMgr.ServerID()
		b := make([]byte, 0, 128)
		b = append(b, `{"status":"ok","serverId":`...)
		b = appendJSONString(b, serverID)
		b = append(b, `,"version":`...)
		b = appendJSONString(b, Version)
		b = append(b, `,"uptimeSec":`...)
		d.healthPrefix = b
	})
	uptime := int(time.Since(d.startedAt).Seconds())
	bp := healthBufPool.Get().(*[]byte)
	b := append((*bp)[:0], d.healthPrefix...)
	b = strconv.AppendInt(b, int64(uptime), 10)
	b = append(b, '}')
	_, _ = w.Write(b)
	if cap(b) <= 4096 {
		*bp = b[:0]
		healthBufPool.Put(bp)
	}
}

func (d *Daemon) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Kaji Daemon</title></head><body style="font-family:system-ui;padding:32px"><h1>Kaji Daemon v%s</h1><p>Server ID: <code>%s</code></p><p>WebSocket endpoint: <code>%s</code></p><p>MCP endpoint: <code>/mcp/sessions</code></p><p><a href="%s">Status of all daemons</a></p></body></html>`, Version, d.cfgMgr.ServerID(), d.WSURL(), protocol.FleetPath)
}

// authMiddleware lets the owner in: with the local credential, with the password, or on a daemon without one from this computer.
func (d *Daemon) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		allowed := config.MatchesLocalCredential(d.localCredential, token)
		if !allowed {
			if d.cfgMgr.PasswordConfigured() {
				allowed = d.cfgMgr.VerifyPassword(token)
			} else {
				allowed = isLocalRequest(r)
			}
		}
		if !allowed {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Origin and Host are enforced by securityMiddleware before the upgrade (Paseo's allowlist semantics), so coder/websocket's own same-host check is skipped: it would reject allowed loopback aliases and configured origins.
func (d *Daemon) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	meta := connMetaFor(r.RemoteAddr)
	meta.forwarded = meta.transport == protocol.SessionTransportLocal && !isLocalRequest(r)
	d.serveTransport(r.Context(), relay.RawTransport{Conn: conn}, meta)
}

func (d *Daemon) handleNoiseWS(w http.ResponseWriter, r *http.Request, meta connMeta) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	hctx, hcancel := context.WithTimeout(r.Context(), 15*time.Second)
	st, err := relay.HandshakeServer(hctx, conn, d.cfgMgr.KeyPair())
	hcancel()
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "e2ee handshake failed")
		return
	}
	d.serveTransport(r.Context(), st, meta)
}

// socketSendBytes bounds what the system holds of a connection's output. By itself it takes several megabytes and lets the next write go on only once a good part of them is gone, which on a slow connection takes longer than writeTimeout although the client reads all the time.
const socketSendBytes = 512 << 10

// writeTimeout is how long a client may take to receive a message of size bytes. It grows with the message, so a slow connection gets a large one as well, such as the files of a pull.
func writeTimeout(size int) time.Duration {
	const slowestBytesPerSecond = 32 << 10
	return 15*time.Second + time.Duration(size)*time.Second/slowestBytesPerSecond
}

func (d *Daemon) serveTransport(parentCtx context.Context, transport relay.Transport, meta connMeta) {
	client := &wsClient{
		id:          "sock-" + uuid.NewString()[:8],
		transport:   transport,
		sendCh:      make(chan outboundFrame, 256),
		termDetach:  make(map[string]func()),
		fileUploads: make(map[uint32]*pendingFileUpload),
		meta:        meta,
		connectedAt: time.Now().UTC(),
	}
	// Only a client on this computer can inherit passwordless owner access before hello.
	if meta.onThisComputer() && !d.cfgMgr.PasswordConfigured() {
		owner := ownerAdmission()
		client.principalID = owner.principalID
		client.setAuthLocked(true, newSessionPermissions(owner.permissions))
	}

	if !d.addClient(client) {
		// The listener stays open almost until the end of Close. A client served now would talk to a daemon without sessions and store, and stay connected to it.
		_ = transport.Close(websocket.StatusGoingAway, "the daemon is closing")
		return
	}

	defer func() {
		d.removeClient(client)
		d.plugins.ReleaseOwner(client.id)
		d.browserTools.UnregisterConnection(client.id)
		d.remoteDesktop.StopClient(client.id)
		d.gitHost.ReleaseClient(client.id)
		client.close()
		d.closeClientRoutes(client)
		d.notifyClientsChanged()
	}()

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	// Dedicated writer goroutine enforces serialized writes using a reusable watchdog timer
	// to avoid per-frame context.WithTimeout / time.Timer allocations while keeping ctx on
	// coder/websocket's zero-goroutine context.AfterFunc fast path.
	go func() {
		defer cancel()
		watchdog := newWriteWatchdog(cancel)
		defer watchdog.disarm()
		for frame := range client.sendCh {
			if client.bufBytes.Add(-int64(len(frame.data))) < 0 {
				client.bufBytes.Store(0)
			}
			if frame.terminal {
				client.termBytes.Add(-int64(len(frame.data)))
			}
			watchdog.arm(writeTimeout(len(frame.data)))
			err := transport.Write(ctx, frame.msgType, frame.data)
			watchdog.disarm()
			if err != nil {
				return
			}
		}
	}()

	for {
		msgType, data, err := transport.Read(ctx)
		if err != nil {
			return
		}
		if msgType == websocket.MessageBinary {
			if !client.isAuthenticated() {
				_ = transport.Close(websocket.StatusPolicyViolation, "unauthorized")
				return
			}
			if !binaryFrameAllowed(client.permissions(), data) {
				continue
			}
			d.handleBinaryFrame(client, data)
			continue
		}
		env, sm, hasSession, err := decodeInboundEnvelope(data)
		if err != nil {
			continue
		}
		switch env.Type {
		case protocol.EnvelopeHello:
			// The versions are compared first, so a hello that cannot work does not use up a pairing invitation.
			version, err := protocol.NegotiateProtocol(protocol.AnnouncedProtocols(env.MinProtocolVersion, env.ProtocolVersion), protocol.SupportedProtocols())
			if err != nil {
				writeAndClose(ctx, transport, helloRejection(err), protocol.HelloProtocolMismatch)
				return
			}
			if err := d.admitHello(client, env); err != nil {
				writeAndClose(ctx, transport, helloRejection(err), "unauthorized")
				return
			}
			client.subs.setOwned(env.Capabilities != nil && env.Capabilities.OwnedSubscriptions)
			client.mu.Lock()
			client.meta.clientInfo = env.ClientInfo
			client.mu.Unlock()
			d.sendServerInfo(client, version)
			d.notifyClientsChanged()
		case protocol.EnvelopeTunnelHello:
			// The socket becomes a multiplexed TCP tunnel; the tunnel session owns it from here on.
			if d.attachNetTunnel(ctx, client, env) {
				return
			}
		case protocol.EnvelopeRemoteDesktopVideoHello:
			// The socket becomes a video session, as a tunnel's does.
			d.attachRemoteVideo(client, env)
			return
		case protocol.EnvelopePing:
			var pong []byte
			if env.Timestamp != 0 {
				pong = make([]byte, 0, 48)
				pong = append(pong, `{"type":"pong","timestamp":`...)
				pong = strconv.AppendInt(pong, env.Timestamp, 10)
				pong = append(pong, '}')
			} else {
				pong = []byte(`{"type":"pong"}`)
			}
			client.enqueue(websocket.MessageText, pong)
		case protocol.EnvelopeSession:
			if !client.isAuthenticated() {
				_ = transport.Close(websocket.StatusPolicyViolation, "unauthorized")
				return
			}
			if !hasSession {
				var err error
				if sm, err = unmarshalSessionMessageFallback(env.Payload); err != nil {
					continue
				}
			}
			if d.rejectInbound(client, sm) {
				continue
			}
			// Heartbeats are applied in arrival order (a goroutine each could let an older one overwrite a newer presence).
			if sm.Type == protocol.MsgClientHeartbeat {
				d.handleAttentionSessionRPC(client, sm)
				continue
			}
			// Remote desktop input is applied in arrival order too: a pointer down, move and up out of order is a different gesture.
			if sm.Type == protocol.MsgRemoteDesktopInput {
				d.handleRemoteDesktopInput(client, sm)
				continue
			}
			if sm.Type == protocol.MsgHubRouteFrame && d.conn != nil {
				// Routed frames must reach the destination in order, so they skip the per-message goroutine.
				d.enqueueRouteFrame(client, sm)
				continue
			}
			go d.handleSessionRPC(ctx, client, sm)
		}
	}
}

func (c *wsClient) isAuthenticated() bool {
	if c.authFlag.Load() {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.authenticated
}

func (c *wsClient) closeSend() {
	c.sendMu.Lock()
	if !c.sendClosed {
		c.sendClosed = true
		c.closedFlag.Store(true)
		close(c.sendCh)
	}
	c.sendMu.Unlock()
}

func (c *wsClient) enqueue(msgType websocket.MessageType, data []byte) {
	c.enqueueFrame(outboundFrame{msgType: msgType, data: data})
}

func (c *wsClient) enqueueFrame(frame outboundFrame) {
	if c.closedFlag.Load() {
		return
	}
	n := int64(len(frame.data))
	c.sendMu.Lock()
	if c.sendClosed {
		c.sendMu.Unlock()
		return
	}
	if c.bufBytes.Load()+n > protocol.MaxOutboundBufferBytes {
		c.sendClosed = true
		c.closedFlag.Store(true)
		close(c.sendCh)
		c.sendMu.Unlock()
		go func() {
			_ = c.transport.Close(websocket.StatusPolicyViolation, "outbound buffer limit exceeded")
		}()
		return
	}
	c.bufBytes.Add(n)
	if frame.terminal {
		c.termBytes.Add(n)
	}
	select {
	case c.sendCh <- frame:
	default:
		c.sendClosed = true
		c.closedFlag.Store(true)
		close(c.sendCh)
		c.sendMu.Unlock()
		go func() {
			_ = c.transport.Close(websocket.StatusPolicyViolation, "outbound queue full")
		}()
		return
	}
	c.sendMu.Unlock()
}

// onClose has fn end something this client started, at the latest when its connection closes, and takes the place of what key named before. Requests are served beside the connection, so one can finish after it closed; then fn runs at once and onClose returns false.
func (c *wsClient) onClose(key string, fn func()) bool {
	c.mu.Lock()
	open := !c.closed
	var old func()
	if open {
		old = c.termDetach[key]
		c.termDetach[key] = fn
	}
	c.mu.Unlock()
	if !open {
		fn()
	} else if old != nil {
		old()
	}
	return open
}

func (c *wsClient) close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
	}
	c.closeSend()
	detaches := make([]func(), 0, len(c.termDetach))
	for _, fn := range c.termDetach {
		detaches = append(detaches, fn)
	}
	c.termDetach = nil
	for _, up := range c.fileUploads {
		if up.move != nil {
			up.move.abort()
		}
		if up.add != nil {
			up.add.Abort()
		}
	}
	c.fileUploads = nil
	for _, fn := range c.fileSubs {
		detaches = append(detaches, fn)
	}
	c.fileSubs = nil
	for _, fn := range c.canvasStops {
		detaches = append(detaches, fn)
	}
	c.canvasStops = nil
	c.mu.Unlock()
	for _, fn := range detaches {
		fn()
	}
	_ = c.transport.Close(websocket.StatusNormalClosure, "closed")
}

func (d *Daemon) sendServerInfo(client *wsClient, sessionProtocol int) {
	host, _ := os.Hostname()
	client.mu.Lock()
	principalID := client.principalID
	perms := client.perms.list()
	client.mu.Unlock()
	payload, _ := json.Marshal(protocol.ServerInfoPayload{
		Status:             "server_info",
		ServerID:           d.cfgMgr.ServerID(),
		Hostname:           host,
		Version:            Version,
		BuildSHA256:        developmentDigest(),
		ProtocolVersion:    protocol.ProtocolVersion,
		MinProtocolVersion: protocol.MinProtocolVersion,
		SessionProtocol:    sessionProtocol,
		OS:                 runtime.GOOS,
		Arch:               runtime.GOARCH,
		HomeDir:            d.cfgMgr.HomeDir(),
		Generation:         d.store.Generation(),
		Features: protocol.ServerFeatures{
			ScriptRunTarget:          true,
			ChatBots:                 true,
			ChatApps:                 true,
			Storage:                  true,
			RunningScripts:           true,
			ScriptOutput:             true,
			SessionFiles:             true,
			ChildSessionModel:        true,
			BackupModels:             true,
			QuickReplies:             true,
			SendFailedChecks:         true,
			DispatchAttachments:      true,
			TaskRules:                true,
			IdempotentArena:          true,
			OwnedSubscriptions:       true,
			DirectorySync:            true,
			WorkspaceLabels:          true,
			Worktrees:                true,
			TerminalBinary:           true,
			FileTransfer:             true,
			Schedules:                true,
			Plugins:                  true,
			Voice:                    true,
			MCPTools:                 true,
			SelectiveSessionTimeline: true,
			TimelineFreshnessCheck:   true,
			WholeTurnTimeline:        true,
			ScheduleOnce:             true,
			ArenaChecks:              true,
			DaemonLifecycle:          true,
			StudioProfile:            true,
			WebhookLog:               true,
			TerminalsSurviveRestart:  d.terminals.SurvivesRestart(),
			UpdateGate:               true,
			Cluster:                  true,
			AgentWorker:              d.agentWorkers != nil,
			Placement:                true,
			HostRules:                true,
			Proxy:                    true,
			ProxyTest:                true,
			WorktreeFolder:           true,
			CloudNodes:               true,
			ControlCenter:            true,
			TaskLedger:               true,
			ControlPages:             true,
			RemoteDesktop:            true,
			RemoteDesktopVideo:       d.remoteVideo != nil,
			RemoteDesktopFit:         d.remoteDesktop.CanFit(),
			ProjectIcons:             true,
			Kiln:                     true,
			GoogleWork:               true,
			ProjectImport:            true,
			RepositorySkills:         true,
			DemoWorkspace:            true,
			GitHost:                  true,
			IssueCards:               true,
			BoardProjects:            true,
			BoardPause:               true,
			BoardIssues:              true,
			Loops:                    true,
			ScheduleProfile:          true,
			SessionBrief:             true,
			StoredRules:              true,
			SaveFileData:             true,
			Deploy:                   true,
			AddFiles:                 true,
			Trash:                    trash.Supported,
			FileRanges:               true,
			RunningTerminals:         true,
			IdempotentSteer:          true,
			FileQuotes:               true,
			TerminalQuotes:           true,
			ImprovePrompts:           true,
			TranslateReplies:         true,
			SuggestReplies:           true,
			SwarmStatus:              true,
			McpDirectory:             true,
			FleetSync:                d.sharesHosts(),
		},
		Access:           &protocol.SessionAccess{PrincipalID: principalID, Permissions: perms},
		IssuedCredential: client.takeIssuedCredential(),
	})
	env, _ := json.Marshal(protocol.Envelope{
		Type:    protocol.EnvelopeStatus,
		Payload: payload,
	})
	client.enqueue(websocket.MessageText, env)
}

type pooledSessionEncoder struct {
	buf      bytes.Buffer
	enc      *json.Encoder
	scratch  []byte
	snap     protocol.SessionSnapshot
	streamEv protocol.SessionStreamEvent
}

var sessionEncoderPool = sync.Pool{
	New: func() any {
		pe := &pooledSessionEncoder{
			scratch: make([]byte, 0, 4096),
		}
		pe.buf.Grow(4096)
		pe.enc = json.NewEncoder(&pe.buf)
		return pe
	},
}

const maxPooledSessionBufCap = 256 << 10

func getSessionEncoder() *pooledSessionEncoder {
	pe := sessionEncoderPool.Get().(*pooledSessionEncoder)
	pe.buf.Reset()
	return pe
}

func putSessionEncoder(pe *pooledSessionEncoder) {
	if cap(pe.scratch) > maxPooledSessionBufCap {
		pe.scratch = nil
	}
	if pe.buf.Cap() <= maxPooledSessionBufCap {
		sessionEncoderPool.Put(pe)
	}
}

func isPlainJSONString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

func (pe *pooledSessionEncoder) writeString(s string) error {
	if isPlainJSONString(s) {
		pe.buf.WriteByte('"')
		pe.buf.WriteString(s)
		pe.buf.WriteByte('"')
		return nil
	}
	pe.scratch = appendJSONString(pe.scratch[:0], s)
	pe.buf.Write(pe.scratch)
	return nil
}

func (pe *pooledSessionEncoder) writeValue(v any) error {
	switch x := v.(type) {
	case json.RawMessage:
		if len(x) == 0 {
			pe.buf.WriteString("null")
			return nil
		}
		pe.buf.Write(x)
		return nil
	case protocol.SessionSnapshot:
		if out, ok := appendSessionSnapshotJSONFast(pe.scratch[:0], &x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
		pe.snap = x
		err := pe.enc.Encode(&pe.snap)
		pe.snap = protocol.SessionSnapshot{}
		if err != nil {
			return err
		}
		b := pe.buf.Bytes()
		if len(b) > 0 && b[len(b)-1] == '\n' {
			pe.buf.Truncate(len(b) - 1)
		}
		return nil
	case *protocol.SessionSnapshot:
		if x == nil {
			pe.buf.WriteString("null")
			return nil
		}
		if out, ok := appendSessionSnapshotJSONFast(pe.scratch[:0], x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
	case protocol.SessionStreamEvent:
		if out, ok := appendSessionStreamEventJSONFast(pe.scratch[:0], &x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
		pe.streamEv = x
		err := pe.enc.Encode(&pe.streamEv)
		pe.streamEv = protocol.SessionStreamEvent{}
		if err != nil {
			return err
		}
		b := pe.buf.Bytes()
		if len(b) > 0 && b[len(b)-1] == '\n' {
			pe.buf.Truncate(len(b) - 1)
		}
		return nil
	case *protocol.SessionStreamEvent:
		if x == nil {
			pe.buf.WriteString("null")
			return nil
		}
		if out, ok := appendSessionStreamEventJSONFast(pe.scratch[:0], x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
	case protocol.FetchTimelineResponse:
		if out, ok := appendFetchTimelineResponseJSONFast(pe.scratch[:0], &x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
	case *protocol.FetchTimelineResponse:
		if x == nil {
			pe.buf.WriteString("null")
			return nil
		}
		if out, ok := appendFetchTimelineResponseJSONFast(pe.scratch[:0], x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
	case protocol.UsageHistory:
		if out, ok := appendUsageHistoryJSONFast(pe.scratch[:0], &x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
	case *protocol.UsageHistory:
		if x == nil {
			pe.buf.WriteString("null")
			return nil
		}
		if out, ok := appendUsageHistoryJSONFast(pe.scratch[:0], x); ok {
			pe.scratch = out
			pe.buf.Write(out)
			return nil
		}
	}
	if err := pe.enc.Encode(v); err != nil {
		return err
	}
	b := pe.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		pe.buf.Truncate(len(b) - 1)
	}
	return nil
}

func (pe *pooledSessionEncoder) cloneBytes() []byte {
	src := pe.buf.Bytes()
	out := make([]byte, len(src))
	copy(out, src)
	return out
}

func appendFastString(dst []byte, s string) []byte {
	if isPlainJSONString(s) {
		dst = append(dst, '"')
		dst = append(dst, s...)
		return append(dst, '"')
	}
	return appendJSONString(dst, s)
}

func cloneSliceExact(src []byte) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	return out
}

func appendSessionReplyHeader(dst []byte, respType, reqID, errText, code string, hasData bool) []byte {
	dst = append(dst, `{"type":"session","payload":{"type":`...)
	dst = appendFastString(dst, respType)
	if reqID != "" {
		dst = append(dst, `,"requestId":`...)
		dst = appendFastString(dst, reqID)
	}
	if errText != "" {
		dst = append(dst, `,"error":`...)
		dst = appendFastString(dst, errText)
	}
	if code != "" {
		dst = append(dst, `,"code":`...)
		dst = appendFastString(dst, code)
	}
	if hasData {
		dst = append(dst, `,"data":`...)
	}
	return dst
}

func marshalSessionEvent(eventType string, data any) ([]byte, error) {
	if raw, ok := data.(json.RawMessage); ok {
		n := len(raw)
		if n == 0 {
			n = 4
		}
		out := make([]byte, 0, 48+len(eventType)+n)
		out = append(out, `{"type":"session","payload":{"type":`...)
		out = appendFastString(out, eventType)
		out = append(out, `,"data":`...)
		if len(raw) == 0 {
			out = append(out, "null"...)
		} else {
			out = append(out, raw...)
		}
		return append(out, `}}`...), nil
	}
	pe := getSessionEncoder()
	// Fast paths encode directly into pe.scratch (skipping pe.buf) and clone once into an exact-sized slice.
	switch x := data.(type) {
	case protocol.SessionSnapshot:
		buf := append(pe.scratch[:0], `{"type":"session","payload":{"type":`...)
		buf = appendFastString(buf, eventType)
		buf = append(buf, `,"data":`...)
		if next, ok := appendSessionSnapshotJSONFast(buf, &x); ok {
			next = append(next, `}}`...)
			pe.scratch = next
			out := cloneSliceExact(next)
			putSessionEncoder(pe)
			return out, nil
		}
		pe.scratch = buf[:0]
	case *protocol.SessionSnapshot:
		if x != nil {
			buf := append(pe.scratch[:0], `{"type":"session","payload":{"type":`...)
			buf = appendFastString(buf, eventType)
			buf = append(buf, `,"data":`...)
			if next, ok := appendSessionSnapshotJSONFast(buf, x); ok {
				next = append(next, `}}`...)
				pe.scratch = next
				out := cloneSliceExact(next)
				putSessionEncoder(pe)
				return out, nil
			}
			pe.scratch = buf[:0]
		}
	case protocol.SessionStreamEvent:
		buf := append(pe.scratch[:0], `{"type":"session","payload":{"type":`...)
		buf = appendFastString(buf, eventType)
		buf = append(buf, `,"data":`...)
		if next, ok := appendSessionStreamEventJSONFast(buf, &x); ok {
			next = append(next, `}}`...)
			pe.scratch = next
			out := cloneSliceExact(next)
			putSessionEncoder(pe)
			return out, nil
		}
		pe.scratch = buf[:0]
	case *protocol.SessionStreamEvent:
		if x != nil {
			buf := append(pe.scratch[:0], `{"type":"session","payload":{"type":`...)
			buf = appendFastString(buf, eventType)
			buf = append(buf, `,"data":`...)
			if next, ok := appendSessionStreamEventJSONFast(buf, x); ok {
				next = append(next, `}}`...)
				pe.scratch = next
				out := cloneSliceExact(next)
				putSessionEncoder(pe)
				return out, nil
			}
			pe.scratch = buf[:0]
		}
	}
	pe.buf.WriteString(`{"type":"session","payload":{"type":`)
	if err := pe.writeString(eventType); err != nil {
		putSessionEncoder(pe)
		return nil, err
	}
	pe.buf.WriteString(`,"data":`)
	if err := pe.writeValue(data); err != nil {
		putSessionEncoder(pe)
		return nil, err
	}
	pe.buf.WriteString(`}}`)
	out := pe.cloneBytes()
	putSessionEncoder(pe)
	return out, nil
}

func marshalSessionReply(respType, reqID, errText, code string, hasData bool, data any) ([]byte, error) {
	if !hasData {
		out := make([]byte, 0, 80+len(respType)+len(reqID)+len(errText)+len(code))
		out = appendSessionReplyHeader(out, respType, reqID, errText, code, false)
		return append(out, `}}`...), nil
	}
	if raw, ok := data.(json.RawMessage); ok {
		n := len(raw)
		if n == 0 {
			n = 4
		}
		out := make([]byte, 0, 96+len(respType)+len(reqID)+len(errText)+len(code)+n)
		out = appendSessionReplyHeader(out, respType, reqID, errText, code, true)
		if len(raw) == 0 {
			out = append(out, "null"...)
		} else {
			out = append(out, raw...)
		}
		return append(out, `}}`...), nil
	}
	pe := getSessionEncoder()
	// Fast paths encode directly into pe.scratch (skipping pe.buf) and clone once into an exact-sized slice.
	switch x := data.(type) {
	case protocol.FetchTimelineResponse:
		buf := appendSessionReplyHeader(pe.scratch[:0], respType, reqID, errText, code, true)
		if next, ok := appendFetchTimelineResponseJSONFast(buf, &x); ok {
			next = append(next, `}}`...)
			pe.scratch = next
			out := cloneSliceExact(next)
			putSessionEncoder(pe)
			return out, nil
		}
		pe.scratch = buf[:0]
	case *protocol.FetchTimelineResponse:
		if x != nil {
			buf := appendSessionReplyHeader(pe.scratch[:0], respType, reqID, errText, code, true)
			if next, ok := appendFetchTimelineResponseJSONFast(buf, x); ok {
				next = append(next, `}}`...)
				pe.scratch = next
				out := cloneSliceExact(next)
				putSessionEncoder(pe)
				return out, nil
			}
			pe.scratch = buf[:0]
		}
	case protocol.UsageHistory:
		buf := appendSessionReplyHeader(pe.scratch[:0], respType, reqID, errText, code, true)
		if next, ok := appendUsageHistoryJSONFast(buf, &x); ok {
			next = append(next, `}}`...)
			pe.scratch = next
			out := cloneSliceExact(next)
			putSessionEncoder(pe)
			return out, nil
		}
		pe.scratch = buf[:0]
	case *protocol.UsageHistory:
		if x != nil {
			buf := appendSessionReplyHeader(pe.scratch[:0], respType, reqID, errText, code, true)
			if next, ok := appendUsageHistoryJSONFast(buf, x); ok {
				next = append(next, `}}`...)
				pe.scratch = next
				out := cloneSliceExact(next)
				putSessionEncoder(pe)
				return out, nil
			}
			pe.scratch = buf[:0]
		}
	case protocol.SessionSnapshot:
		buf := appendSessionReplyHeader(pe.scratch[:0], respType, reqID, errText, code, true)
		if next, ok := appendSessionSnapshotJSONFast(buf, &x); ok {
			next = append(next, `}}`...)
			pe.scratch = next
			out := cloneSliceExact(next)
			putSessionEncoder(pe)
			return out, nil
		}
		pe.scratch = buf[:0]
	case *protocol.SessionSnapshot:
		if x != nil {
			buf := appendSessionReplyHeader(pe.scratch[:0], respType, reqID, errText, code, true)
			if next, ok := appendSessionSnapshotJSONFast(buf, x); ok {
				next = append(next, `}}`...)
				pe.scratch = next
				out := cloneSliceExact(next)
				putSessionEncoder(pe)
				return out, nil
			}
			pe.scratch = buf[:0]
		}
	}
	pe.buf.WriteString(`{"type":"session","payload":{"type":`)
	if err := pe.writeString(respType); err != nil {
		putSessionEncoder(pe)
		return nil, err
	}
	if reqID != "" {
		pe.buf.WriteString(`,"requestId":`)
		if err := pe.writeString(reqID); err != nil {
			putSessionEncoder(pe)
			return nil, err
		}
	}
	if errText != "" {
		pe.buf.WriteString(`,"error":`)
		if err := pe.writeString(errText); err != nil {
			putSessionEncoder(pe)
			return nil, err
		}
	}
	if code != "" {
		pe.buf.WriteString(`,"code":`)
		if err := pe.writeString(code); err != nil {
			putSessionEncoder(pe)
			return nil, err
		}
	}
	if hasData {
		pe.buf.WriteString(`,"data":`)
		if err := pe.writeValue(data); err != nil {
			putSessionEncoder(pe)
			return nil, err
		}
	}
	pe.buf.WriteString(`}}`)
	out := pe.cloneBytes()
	putSessionEncoder(pe)
	return out, nil
}

// stopping reports whether the daemon is being closed.
func (d *Daemon) stopping() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.closed
}

// resendable are the requests a client sends again, under the same key, once it is connected to the next daemon.
func resendable(respType string) bool {
	return respType == protocol.MsgCreateWorkspaceResp || respType == protocol.MsgCreateSessionResp || respType == protocol.MsgSendSessionMsgResp
}

func (d *Daemon) sendSessionReply(client *wsClient, respType, reqID string, data any, err error) {
	if err != nil && resendable(respType) && d.stopping() {
		// What fails now fails because the daemon stops. The connection closes next, which tells the client to send the request again.
		d.logger().Info("left a request to the next daemon", "response", respType, "err", err)
		return
	}
	if err != nil {
		var code string
		var errData any
		// A typed failure also travels as data (and code when present), so clients keep structured codes and details; older clients read the error text only.
		var ce *protocol.CheckoutError
		var ke *protocol.KilnError
		var ge *protocol.GoogleWorkError
		var de *protocol.DeployError
		switch {
		case errors.As(err, &ce):
			errData = ce
		case errors.As(err, &ke):
			code = ke.Code
			errData = ke
		case errors.As(err, &ge):
			code = ge.Code
			errData = ge
		case errors.As(err, &de):
			code = de.Code
			errData = de
		}
		d.logger().Warn("rpc failed", "response", respType, "err", err)
		envBytes, _ := marshalSessionReply(protocol.MsgRPCError, reqID, err.Error(), code, errData != nil, errData)
		client.enqueue(websocket.MessageText, envBytes)
		return
	}
	if data != nil {
		envBytes, merr := marshalSessionReply(respType, reqID, "", "", true, data)
		if merr != nil {
			envBytes, _ = marshalSessionReply(protocol.MsgRPCError, reqID, merr.Error(), "", false, nil)
		}
		client.enqueue(websocket.MessageText, envBytes)
		return
	}
	envBytes, _ := marshalSessionReply(respType, reqID, "", "", false, nil)
	client.enqueue(websocket.MessageText, envBytes)
}

// sendHistoryPage replies with a page of a history once the socket has room for it. Several chats that read at once, as after a reconnect, would together pass the outbound limit and close the connection, which makes them all read again.
func (d *Daemon) sendHistoryPage(client *wsClient, respType, reqID string, page any, err error) {
	client.pageMu.Lock()
	defer client.pageMu.Unlock()
	if !client.waitOutboundBelow(protocol.MaxOutboundBufferBytes / 2) {
		page, err = nil, errors.New("the connection stopped taking data")
	}
	d.sendSessionReply(client, respType, reqID, page, err)
}

func (d *Daemon) sendEnvelopeMessage(client *wsClient, sm protocol.SessionMessage) {
	envBytes, _ := marshalSessionReply(sm.Type, sm.RequestID, sm.Error, sm.Code, len(sm.Data) > 0, sm.Data)
	client.enqueue(websocket.MessageText, envBytes)
}

func marshalStreamEventBytes(ev *protocol.SessionStreamEvent) ([]byte, error) {
	const prefix = `{"type":"session","payload":{"type":"` + protocol.MsgSessionStreamEvent + `","data":`
	pe := getSessionEncoder()
	buf := append(pe.scratch[:0], prefix...)
	if next, ok := appendSessionStreamEventJSONFast(buf, ev); ok {
		next = append(next, `}}`...)
		pe.scratch = next
		out := cloneSliceExact(next)
		putSessionEncoder(pe)
		return out, nil
	}
	pe.scratch = buf[:0]
	pe.buf.WriteString(prefix)
	if err := pe.enc.Encode(ev); err != nil {
		putSessionEncoder(pe)
		return nil, err
	}
	b := pe.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		pe.buf.Truncate(len(b) - 1)
	}
	pe.buf.WriteString(`}}`)
	cloned := pe.cloneBytes()
	putSessionEncoder(pe)
	return cloned, nil
}

func marshalSessionUpdateBytes(snap *protocol.SessionSnapshot) ([]byte, error) {
	const prefix = `{"type":"session","payload":{"type":"` + protocol.MsgSessionUpdateEvent + `","data":`
	pe := getSessionEncoder()
	buf := append(pe.scratch[:0], prefix...)
	if next, ok := appendSessionSnapshotJSONFast(buf, snap); ok {
		next = append(next, `}}`...)
		pe.scratch = next
		out := cloneSliceExact(next)
		putSessionEncoder(pe)
		return out, nil
	}
	pe.scratch = buf[:0]
	pe.buf.WriteString(prefix)
	if err := pe.enc.Encode(snap); err != nil {
		putSessionEncoder(pe)
		return nil, err
	}
	b := pe.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		pe.buf.Truncate(len(b) - 1)
	}
	pe.buf.WriteString(`}}`)
	cloned := pe.cloneBytes()
	putSessionEncoder(pe)
	return cloned, nil
}

// unmarshalSessionMessageFallback keeps json.Unmarshal off serveTransport's stack frame
// so fast-path SessionMessages never escape to the heap.
func unmarshalSessionMessageFallback(payload json.RawMessage) (protocol.SessionMessage, error) {
	var sm protocol.SessionMessage
	err := json.Unmarshal(payload, &sm)
	return sm, err
}

// broadcastStreamEvent fans out a SessionStreamEvent without interface boxing when zero clients
// or zero subscribers are listening, and uses the zero-reflection fast encoder when delivering.
func (d *Daemon) broadcastStreamEvent(ev *protocol.SessionStreamEvent) {
	if len(d.clientsSnapshot()) == 0 {
		return
	}
	subs := d.subHub.timelineSubscribers(ev.SessionID)
	legacy := d.subHub.legacySnapshot()
	if len(subs) == 0 && len(legacy) == 0 {
		return
	}
	outMask := outboundPermMask(protocol.MsgSessionStreamEvent)
	var envBytes []byte
	for _, c := range subs {
		if !c.permissions().allowsMask(outMask) {
			continue
		}
		if envBytes == nil {
			var err error
			envBytes, err = marshalStreamEventBytes(ev)
			if err != nil {
				return
			}
		}
		c.enqueue(websocket.MessageText, envBytes)
	}
	for _, c := range legacy {
		if !c.permissions().allowsMask(outMask) {
			continue
		}
		if envBytes == nil {
			var err error
			envBytes, err = marshalStreamEventBytes(ev)
			if err != nil {
				return
			}
		}
		c.enqueue(websocket.MessageText, envBytes)
	}
}

// broadcastSessionUpdate fans out a SessionSnapshot update without interface boxing.
func (d *Daemon) broadcastSessionUpdate(snap *protocol.SessionSnapshot) {
	all := d.clientsSnapshot()
	if len(all) == 0 {
		return
	}
	outMask := outboundPermMask(protocol.MsgSessionUpdateEvent)
	var envBytes []byte
	for _, c := range all {
		if !c.permissions().allowsMask(outMask) {
			continue
		}
		if envBytes == nil {
			var err error
			envBytes, err = marshalSessionUpdateBytes(snap)
			if err != nil {
				return
			}
		}
		c.enqueue(websocket.MessageText, envBytes)
	}
}

func (d *Daemon) broadcastSessionEvent(eventType string, data any) {
	all := d.clientsSnapshot()
	if len(all) == 0 {
		return
	}
	outMask := outboundPermMask(eventType)

	if eventType == protocol.MsgSessionStreamEvent {
		sessionID := sessionEventSessionID(eventType, data)
		subs := d.subHub.timelineSubscribers(sessionID)
		legacy := d.subHub.legacySnapshot()
		if len(subs) == 0 && len(legacy) == 0 {
			return
		}
		var envBytes []byte
		for _, c := range subs {
			if !c.permissions().allowsMask(outMask) {
				continue
			}
			if envBytes == nil {
				var err error
				envBytes, err = marshalSessionEvent(eventType, data)
				if err != nil {
					return
				}
			}
			c.enqueue(websocket.MessageText, envBytes)
		}
		for _, c := range legacy {
			if !c.permissions().allowsMask(outMask) {
				continue
			}
			if envBytes == nil {
				var err error
				envBytes, err = marshalSessionEvent(eventType, data)
				if err != nil {
					return
				}
			}
			c.enqueue(websocket.MessageText, envBytes)
		}
		return
	}

	if isSubscribableSessionEvent(eventType) {
		subs := d.subHub.eventSubscribers(eventType)
		legacy := d.subHub.legacySnapshot()
		if len(subs) == 0 && len(legacy) == 0 {
			return
		}
		var envBytes []byte
		for _, c := range subs {
			if !c.permissions().allowsMask(outMask) {
				continue
			}
			if envBytes == nil {
				var err error
				envBytes, err = marshalSessionEvent(eventType, data)
				if err != nil {
					return
				}
			}
			c.enqueue(websocket.MessageText, envBytes)
		}
		for _, c := range legacy {
			if !c.permissions().allowsMask(outMask) {
				continue
			}
			if envBytes == nil {
				var err error
				envBytes, err = marshalSessionEvent(eventType, data)
				if err != nil {
					return
				}
			}
			c.enqueue(websocket.MessageText, envBytes)
		}
		return
	}

	var envBytes []byte
	for _, c := range all {
		if !c.permissions().allowsMask(outMask) {
			continue
		}
		if envBytes == nil {
			var err error
			envBytes, err = marshalSessionEvent(eventType, data)
			if err != nil {
				return
			}
		}
		c.enqueue(websocket.MessageText, envBytes)
	}
}

func (d *Daemon) handleBinaryFrame(client *wsClient, raw []byte) {
	if len(raw) == 0 {
		return
	}
	if op := protocol.FileTransferOpcode(raw[0]); op >= protocol.FileOpBegin && op <= protocol.FileOpError {
		d.handleFileTransferFrame(client, raw)
		return
	}
	if protocol.IsRemoteDesktopOpcode(raw[0]) {
		d.handleRemoteDesktopFrame(client, raw)
		return
	}
	frame, err := protocol.DecodeTerminalFrame(raw)
	if err != nil {
		return
	}
	switch frame.Opcode {
	case protocol.TerminalOpInput:
		_ = d.terminals.WriteInputBySlot(frame.Slot, client.id, frame.Payload)
	case protocol.TerminalOpResize:
		dims, err := protocol.DecodeTerminalResize(frame.Payload)
		if err == nil {
			_ = d.terminals.ResizeBySlot(frame.Slot, dims.Rows, dims.Cols)
		}
	}
}

// readTransfer reads the workspace file a client downloads, the version of it that meta.Blob names or the part that meta.Length asks for, and tells the size of the whole.
func (d *Daemon) readTransfer(ctx context.Context, meta protocol.FileBeginMeta) (data []byte, size int64, err error) {
	switch {
	case meta.Blob != "":
		data, err = d.git.FileVersion(ctx, meta.Cwd, meta.Path, meta.Blob, protocol.MaxFileDownloadBytes)
	case meta.Length != 0:
		return d.files.ReadRange(meta.Cwd, meta.Path, meta.Offset, meta.Length)
	default:
		data, err = d.files.ReadBytes(meta.Cwd, meta.Path)
	}
	return data, int64(len(data)), err
}

func (d *Daemon) handleFileTransferFrame(client *wsClient, raw []byte) {
	frame, err := protocol.DecodeFileTransferFrame(raw)
	if err != nil {
		return
	}
	sendErr := func(msg string) {
		client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpError, frame.StreamID, []byte(msg)))
	}
	sendAdded := func(path string, err error) {
		var result []byte
		if err == nil {
			result, err = json.Marshal(protocol.FileAddResult{Path: path})
		}
		if err != nil {
			sendErr(err.Error())
			return
		}
		client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpEnd, frame.StreamID, result))
	}
	switch frame.Opcode {
	case protocol.FileOpBegin:
		var meta protocol.FileBeginMeta
		if err := json.Unmarshal(frame.Payload, &meta); err != nil {
			sendErr("invalid file transfer metadata")
			return
		}
		if meta.MirrorPackage != "" {
			// Mirror packages only travel from this host to the mirror.
			if meta.Direction != "download" {
				sendErr("mirror parts can only be downloaded")
				return
			}
			go d.sendMirrorPart(client, frame.StreamID, meta)
			return
		}
		if meta.MoveID != "" {
			// Move parts only travel to the destination; a download-direction begin passed the read-only permission check.
			if meta.Direction == "download" {
				sendErr("move parts cannot be downloaded")
				return
			}
			up, err := d.beginMoveUpload(meta)
			if err != nil {
				sendErr(err.Error())
				return
			}
			client.mu.Lock()
			if client.fileUploads == nil {
				client.fileUploads = make(map[uint32]*pendingFileUpload)
			}
			prev := client.fileUploads[frame.StreamID]
			client.fileUploads[frame.StreamID] = &pendingFileUpload{meta: meta, move: up}
			client.mu.Unlock()
			// A begin that reuses a stream replaces its upload; close the staging file it left open (without removing it, since the new upload may have reopened the same path).
			if prev != nil && prev.move != nil {
				_ = prev.move.file.Close()
			}
			return
		}
		if meta.Cwd == "" || meta.Path == "" {
			sendErr("cwd and path are required")
			return
		}
		if meta.Direction == "download" {
			if !client.permissions().has(protocol.PermWorkspaceWrite) {
				if err := d.checkReadable(context.Background(), meta.Cwd, meta.Path); err != nil {
					sendErr(err.Error())
					return
				}
			}
			go d.sendFile(client, frame.StreamID, meta)
			return
		}
		if meta.Add && meta.Folder {
			path, err := d.files.AddFolder(meta.Cwd, meta.Path)
			sendAdded(path, err)
			return
		}
		var add *files.NewFile
		if meta.Add {
			var err error
			if add, err = d.files.AddFile(meta.Cwd, meta.Path, meta.Size, meta.Executable); err != nil {
				sendErr(err.Error())
				return
			}
		} else if meta.Size > 16*1024*1024 {
			sendErr("upload exceeds 16 MiB limit")
			return
		}
		client.mu.Lock()
		if client.fileUploads == nil {
			client.fileUploads = make(map[uint32]*pendingFileUpload)
		}
		prev, closed := client.fileUploads[frame.StreamID], client.closed
		up := &pendingFileUpload{meta: meta, add: add}
		if add == nil {
			up.buf = make([]byte, 0, min(int(meta.Size), 1024*1024))
		}
		client.fileUploads[frame.StreamID] = up
		client.mu.Unlock()
		if prev != nil && prev.add != nil {
			prev.add.Abort()
		}
		if closed && add != nil {
			// The connection ended meanwhile, and what it had begun is cleared already.
			add.Abort()
		}

	case protocol.FileOpChunk:
		client.mu.Lock()
		up := client.fileUploads[frame.StreamID]
		if up != nil && up.move != nil {
			if err := up.move.write(frame.Payload); err != nil {
				delete(client.fileUploads, frame.StreamID)
				client.mu.Unlock()
				up.move.abort()
				sendErr(err.Error())
				return
			}
		} else if up != nil && up.add != nil {
			if _, err := up.add.Write(frame.Payload); err != nil {
				delete(client.fileUploads, frame.StreamID)
				client.mu.Unlock()
				up.add.Abort()
				sendErr(err.Error())
				return
			}
		} else if up != nil {
			if len(up.buf)+len(frame.Payload) > 16*1024*1024 {
				delete(client.fileUploads, frame.StreamID)
				client.mu.Unlock()
				sendErr("upload exceeds 16 MiB limit")
				return
			}
			up.buf = append(up.buf, frame.Payload...)
		}
		client.mu.Unlock()

	case protocol.FileOpEnd:
		client.mu.Lock()
		up := client.fileUploads[frame.StreamID]
		delete(client.fileUploads, frame.StreamID)
		client.mu.Unlock()
		if up == nil {
			sendErr("unknown upload stream")
			return
		}
		if up.move != nil {
			if err := up.move.finish(); err != nil {
				sendErr(err.Error())
				return
			}
			client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpEnd, frame.StreamID, nil))
			return
		}
		if up.add != nil {
			sendAdded(up.add.Finish())
			return
		}
		if up.meta.Save {
			result, err := json.Marshal(d.files.SaveBytes(up.meta.Cwd, up.meta.Path, up.buf, up.meta.ExpectedRevision))
			if err != nil {
				sendErr(err.Error())
				return
			}
			client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpEnd, frame.StreamID, result))
			return
		}
		if err := d.files.WriteBytes(up.meta.Cwd, up.meta.Path, up.buf); err != nil {
			sendErr(err.Error())
			return
		}
		client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpEnd, frame.StreamID, nil))
	}
}

// sendFile streams what readTransfer reads to the session that asked for it, waiting for its socket to drain between chunks: queueing a large file at once would pass the outbound limit and close the session.
func (d *Daemon) sendFile(client *wsClient, streamID uint32, meta protocol.FileBeginMeta) {
	send := func(op protocol.FileTransferOpcode, payload []byte) {
		client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(op, streamID, payload))
	}
	data, size, err := d.readTransfer(context.Background(), meta)
	if err != nil {
		send(protocol.FileOpError, []byte(err.Error()))
		return
	}
	begin, _ := json.Marshal(protocol.FileBeginMeta{Cwd: meta.Cwd, Path: meta.Path, Size: size, Offset: meta.Offset, Length: meta.Length, Direction: "download"})
	send(protocol.FileOpBegin, begin)
	for off := 0; off < len(data); off += protocol.FileTransferChunkSize {
		if !client.waitOutboundBelow(protocol.MaxOutboundBufferBytes / 2) {
			send(protocol.FileOpError, []byte("the connection stopped taking data"))
			return
		}
		send(protocol.FileOpChunk, data[off:min(off+protocol.FileTransferChunkSize, len(data))])
	}
	send(protocol.FileOpEnd, nil)
}

var builtinSlashCommands = []protocol.SlashCommand{
	{Name: "clear", Description: "Start a fresh turn context", Source: "builtin"},
	{Name: "rewind", Description: "Rewind conversation to an earlier message", Source: "builtin"},
	{Name: "fork", Description: "Fork conversation into a new session", Source: "builtin"},
	{Name: "handoff", Description: "Hand off current context to another provider", Source: "builtin", ArgsHint: "<provider>"},
	{Name: "mode", Description: "Switch execution mode (default, plan, full-access)", Source: "builtin", ArgsHint: "<mode>"},
	{Name: "review", Description: "Review current workspace git diff", Source: "builtin"},
	{Name: "goal", Description: "Keep the session working toward an objective until it is verifiably done; pause, resume or clear it", Source: "builtin", ArgsHint: "<objective> | pause | resume | clear"},
	{Name: "loop", Description: "Send the session the same prompt again and again until a number of runs, a time or a condition; stop ends it", Source: "builtin", ArgsHint: "[interval] <prompt> | stop"},
	{Name: "compact", Description: "Compact the conversation's context, keeping what the instructions name", Source: "builtin", ArgsHint: "[instructions]"},
	{Name: "btw", Description: "Ask a quick question in a side chat while the session keeps working", Source: "builtin", ArgsHint: "<question>"},
	{Name: "export", Description: "Copy the conversation as Markdown", Source: "builtin"},
}

var rawJSONBuiltinSlashCommands = func() json.RawMessage {
	b, _ := json.Marshal(builtinSlashCommands)
	return json.RawMessage(b)
}()

type daemonStatusResponse struct {
	ServerID        string                   `json:"serverId"`
	Version         string                   `json:"version"`
	Channel         string                   `json:"channel"`
	Commit          string                   `json:"commit"`
	ListenAddr      string                   `json:"listenAddr"`
	HomeDir         string                   `json:"homeDir"`
	UptimeSec       int                      `json:"uptimeSec"`
	Sessions        int                      `json:"sessions"`
	RunningSessions int                      `json:"runningSessions"`
	Terminals       int                      `json:"terminals"`
	PID             int                      `json:"pid"`
	StartedAt       time.Time                `json:"startedAt"`
	DesktopManaged  bool                     `json:"desktopManaged"`
	ServiceManaged  bool                     `json:"serviceManaged"`
	LogPath         string                   `json:"logPath"`
	KeepAwake       protocol.KeepAwakeStatus `json:"keepAwake"`
	Draining        bool                     `json:"draining"`
	Workers         *int                     `json:"workers,omitempty"`
	Cluster         *protocol.ClusterStatus  `json:"cluster,omitempty"`
	GC              protocol.GCStatus        `json:"gc"`
}

func (d *Daemon) handleSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) {
	if err := d.checkReadPaths(ctx, client, sm); err != nil {
		d.sendSessionReply(client, protocol.MsgRPCError, sm.RequestID, nil, err)
		return
	}
	if err := checkAbsoluteDir(sm); err != nil {
		d.sendSessionReply(client, protocol.MsgRPCError, sm.RequestID, nil, err)
		return
	}
	if route, ok := sessionSubRoutes[sm.Type]; ok {
		if route(d, ctx, client, sm) {
			return
		}
		d.sendSessionReply(client, protocol.MsgRPCError, sm.RequestID, nil, fmt.Errorf("unsupported RPC %q", sm.Type))
		return
	}
	switch sm.Type {
	// --- Projects ---
	case protocol.MsgProjectListReq:
		list, err := d.store.ListProjects()
		d.sendSessionReply(client, protocol.MsgProjectListResp, sm.RequestID, list, err)

	case protocol.MsgProjectCreateReq:
		var req protocol.CreateProjectRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectCreateResp, sm.RequestID, nil, err)
			return
		}
		proj, err := d.createProject(ctx, req)
		d.sendSessionReply(client, protocol.MsgProjectCreateResp, sm.RequestID, proj, err)

	case protocol.MsgProjectRenameReq:
		var req struct {
			ProjectID string `json:"projectId"`
			Name      string `json:"name"`
		}
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectRenameResp, sm.RequestID, nil, err)
			return
		}
		saved, ok, err := d.store.UpdateProject(req.ProjectID, func(p *protocol.Project) bool {
			p.Name = strings.TrimSpace(req.Name)
			return true
		})
		if err == nil && !ok {
			err = errors.New("project not found")
		}
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgProjectUpdateEvent, saved)
		}
		d.sendSessionReply(client, protocol.MsgProjectRenameResp, sm.RequestID, saved, err)

	case protocol.MsgProjectUpdateReq:
		var p protocol.Project
		if err := json.Unmarshal(sm.Data, &p); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectUpdateResp, sm.RequestID, nil, err)
			return
		}
		if err := p.Cleanup.Validate(); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectUpdateResp, sm.RequestID, nil, err)
			return
		}
		if err := p.ValidateShip(); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectUpdateResp, sm.RequestID, nil, err)
			return
		}
		if err := d.checkNewSharedPaths(p); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectUpdateResp, sm.RequestID, nil, err)
			return
		}
		saved, ok, err := d.store.UpdateProject(p.ID, func(cur *protocol.Project) bool {
			// The client sends the whole project from its own copy, which may be older than what the daemon found out or recorded itself. No client edits these fields.
			p.Path, p.IsGitRepo, p.RemoteURL, p.AllowedSetupHashes, p.CreatedAt = cur.Path, cur.IsGitRepo, cur.RemoteURL, cur.AllowedSetupHashes, cur.CreatedAt
			*cur = p
			return true
		})
		if err == nil && !ok {
			err = errors.New("project not found")
		}
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgProjectUpdateEvent, saved)
		}
		d.sendSessionReply(client, protocol.MsgProjectUpdateResp, sm.RequestID, protocol.ProjectUpdateResponse{Project: saved, UnlinkedPaths: d.unlinkedSharedPaths(ctx, saved)}, err)

	case protocol.MsgProjectRemoveReq:
		var req struct {
			ProjectID string `json:"projectId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		servers, _ := d.store.ListMcpServers(protocol.SecretScopeProject, req.ProjectID)
		err := d.store.DeleteProject(req.ProjectID)
		if err == nil {
			for _, srv := range servers {
				err = errors.Join(err, d.endMcpSignIn(ctx, srv))
			}
		}
		d.sendSessionReply(client, protocol.MsgProjectRemoveResp, sm.RequestID, rawJSONRemovedTrue, err)

	case protocol.MsgDirSuggestReq:
		var req struct {
			Cwd   string `json:"cwd"`
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		list := d.files.SuggestDirectories(req.Cwd, req.Query, req.Limit)
		d.sendSessionReply(client, protocol.MsgDirSuggestResp, sm.RequestID, list, nil)

	// --- Workspaces & Labels ---
	case protocol.MsgFetchWorkspacesReq:
		var req struct {
			IncludeArchived bool `json:"includeArchived"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		list, err := d.store.ListWorkspaces(req.IncludeArchived)
		if err == nil {
			d.readCheckouts(ctx, list)
		}
		d.sendSessionReply(client, protocol.MsgFetchWorkspacesResp, sm.RequestID, list, err)

	case protocol.MsgCreateWorkspaceReq:
		var req protocol.CreateWorkspaceRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCreateWorkspaceResp, sm.RequestID, nil, err)
			return
		}
		req = d.applyIssuePrompt(ctx, req)
		req.CreatedBy = workspaceCreator(client)
		create := d.createWorkspaceHere
		if req.Placement != nil {
			create = d.placeWorkspace
		}
		resp, err := create(ctx, client, req)
		d.sendSessionReply(client, protocol.MsgCreateWorkspaceResp, sm.RequestID, resp, err)

	case protocol.MsgCreateDemoWorkspaceReq:
		d.handleCreateDemoWorkspace(ctx, client, sm)

	case protocol.MsgRenameWorkspaceReq:
		var req struct {
			WorkspaceID string `json:"workspaceId"`
			Title       string `json:"title"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		saved, err := d.renameWorkspace(req.WorkspaceID, req.Title)
		d.sendSessionReply(client, protocol.MsgRenameWorkspaceResp, sm.RequestID, saved, err)

	case protocol.MsgPinWorkspaceReq:
		var req struct {
			WorkspaceID string `json:"workspaceId"`
			Pinned      bool   `json:"pinned"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		saved, err := d.changeWorkspace(req.WorkspaceID, func(ws *protocol.Workspace) { ws.Pinned = req.Pinned })
		d.sendSessionReply(client, protocol.MsgPinWorkspaceResp, sm.RequestID, saved, err)

	case protocol.MsgArchiveWorkspaceReq:
		var req struct {
			WorkspaceID    string `json:"workspaceId"`
			RemoveWorktree bool   `json:"removeWorktree"`
			Force          bool   `json:"force"`
			Wait           bool   `json:"wait"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
		if err != nil || !ok {
			d.sendSessionReply(client, protocol.MsgArchiveWorkspaceResp, sm.RequestID, nil, errors.New("workspace not found"))
			return
		}
		saved, err := d.archiveWorkspace(ws, req.RemoveWorktree, req.Force)
		if err == nil {
			d.plugins.Notify(plugins.HookWorkspaceArchiveAfter, saved.Cwd, map[string]any{"workspace": hookWorkspace(saved)})
			if req.RemoveWorktree && req.Wait {
				if rmErr := d.waitWorktreeRemoval(saved.ID); errors.Is(rmErr, errWorkspaceRestored) {
					err = fmt.Errorf("workspace %s %w", saved.ID, rmErr)
				} else if rmErr != nil {
					err = fmt.Errorf("the workspace is archived, but its worktree is still at %s: %w", saved.Cwd, rmErr)
				}
			}
		}
		d.sendSessionReply(client, protocol.MsgArchiveWorkspaceResp, sm.RequestID, saved, err)

	case protocol.MsgUndoArchiveReq:
		var req struct {
			WorkspaceID string `json:"workspaceId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		saved, err := d.undoArchiveWorkspace(ctx, req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgUndoArchiveResp, sm.RequestID, saved, err)

	case protocol.MsgLabelListReq:
		client.mu.Lock()
		client.labelSub = true
		client.mu.Unlock()
		list, err := d.store.ListLabels()
		d.sendSessionReply(client, protocol.MsgLabelListResp, sm.RequestID, list, err)

	case protocol.MsgLabelUpdateReq:
		var lbl protocol.WorkspaceLabel
		if err := json.Unmarshal(sm.Data, &lbl); err != nil {
			d.sendSessionReply(client, protocol.MsgLabelUpdateResp, sm.RequestID, nil, err)
			return
		}
		if lbl.ID == "" {
			lbl.ID = "lbl-" + uuid.NewString()[:8]
		}
		saved, err := d.store.SaveLabel(lbl)
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgLabelUpdateEvent, saved)
		}
		d.sendSessionReply(client, protocol.MsgLabelUpdateResp, sm.RequestID, saved, err)

	case protocol.MsgLabelAssignReq:
		var req struct {
			WorkspaceID string   `json:"workspaceId"`
			LabelIDs    []string `json:"labelIds"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		saved, err := d.changeWorkspace(req.WorkspaceID, func(ws *protocol.Workspace) { ws.LabelIDs = req.LabelIDs })
		d.sendSessionReply(client, protocol.MsgLabelAssignResp, sm.RequestID, saved, err)

	case protocol.MsgLabelDeleteReq:
		var req struct {
			LabelID string `json:"labelId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.store.DeleteLabel(req.LabelID)
		d.sendSessionReply(client, protocol.MsgLabelDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)

	// --- Sessions ---
	case protocol.MsgFetchSessionsReq:
		var req struct {
			WorkspaceID     string `json:"workspaceId"`
			IncludeArchived bool   `json:"includeArchived"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		list := d.sessions.List(req.WorkspaceID, req.IncludeArchived)
		d.sendSessionReply(client, protocol.MsgFetchSessionsResp, sm.RequestID, list, nil)

	case protocol.MsgFetchSessionReq:
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		ag, ok := d.sessions.Get(req.SessionID)
		if !ok {
			d.sendSessionReply(client, protocol.MsgFetchSessionResp, sm.RequestID, nil, errors.New("session not found"))
			return
		}
		d.sendSessionReply(client, protocol.MsgFetchSessionResp, sm.RequestID, ag, nil)

	case protocol.MsgCreateSessionReq:
		var req protocol.CreateSessionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCreateSessionResp, sm.RequestID, nil, err)
			return
		}
		if req.Cwd == "" && req.WorkspaceID != "" {
			if ws, ok, _ := d.store.GetWorkspace(req.WorkspaceID); ok {
				req.Cwd = ws.Cwd
			}
		}
		if strings.TrimSpace(req.IdempotencyKey) != "" {
			ag, err := d.createSessionKeyed(ctx, client, req)
			d.sendSessionReply(client, protocol.MsgCreateSessionResp, sm.RequestID, ag, err)
			d.tasks.createdBy(ag.ID, protocol.TaskDispatcher{Kind: string(workspaceCreator(client))})
			d.wakeOnUserInput(ag, err, req.Prompt)
			return
		}
		ag, err := d.sessions.Create(req)
		d.sendSessionReply(client, protocol.MsgCreateSessionResp, sm.RequestID, ag, err)
		d.tasks.createdBy(ag.ID, protocol.TaskDispatcher{Kind: string(workspaceCreator(client))})
		d.wakeOnUserInput(ag, err, req.Prompt)

	case protocol.MsgSendSessionMsgReq:
		var req protocol.SendSessionMessageRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSendSessionMsgResp, sm.RequestID, nil, err)
			return
		}
		ag, err := d.sessions.SendMessage(req)
		d.sendSessionReply(client, protocol.MsgSendSessionMsgResp, sm.RequestID, ag, err)
		d.wakeOnUserInput(ag, err, req.Text)

	case protocol.MsgCreationSubscribeReq:
		d.handleCreationSubscribe(ctx, client, sm)

	case protocol.MsgAbortSessionReq:
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.sessions.Abort(req.SessionID)
		d.sendSessionReply(client, protocol.MsgAbortSessionResp, sm.RequestID, rawJSONAbortedTrue, err)

	case protocol.MsgUpdateSessionReq:
		var req protocol.UpdateSessionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgUpdateSessionResp, sm.RequestID, nil, err)
			return
		}
		ag, err := d.sessions.Update(req)
		d.sendSessionReply(client, protocol.MsgUpdateSessionResp, sm.RequestID, ag, err)

	case protocol.MsgArchiveSessionReq:
		var req struct {
			SessionID string `json:"sessionId"`
			Archived  bool   `json:"archived"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		ag, err := d.sessions.Archive(req.SessionID, req.Archived)
		d.sendSessionReply(client, protocol.MsgArchiveSessionResp, sm.RequestID, ag, err)

	case protocol.MsgDeleteSessionReq:
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.sessions.Delete(req.SessionID)
		d.sendSessionReply(client, protocol.MsgDeleteSessionResp, sm.RequestID, rawJSONDeletedTrue, err)

	case protocol.MsgRewindSessionReq:
		var req protocol.RewindSessionRequest
		_ = json.Unmarshal(sm.Data, &req)
		ag, err := d.sessions.Rewind(req)
		d.sendSessionReply(client, protocol.MsgRewindSessionResp, sm.RequestID, ag, err)

	case protocol.MsgRewindPreviewReq:
		var req protocol.RewindPreviewRequest
		_ = json.Unmarshal(sm.Data, &req)
		preview, err := d.sessions.RewindPreview(req)
		d.sendSessionReply(client, protocol.MsgRewindPreviewResp, sm.RequestID, preview, err)

	case protocol.MsgForkSessionReq:
		var req protocol.ForkSessionRequest
		_ = json.Unmarshal(sm.Data, &req)
		ag, err := d.sessions.Fork(req)
		d.sendSessionReply(client, protocol.MsgForkSessionResp, sm.RequestID, ag, err)

	case protocol.MsgWaitForFinishReq:
		var req protocol.WaitForFinishRequest
		_ = json.Unmarshal(sm.Data, &req)
		timeout := 60 * time.Second
		if req.TimeoutMs > 0 {
			timeout = time.Duration(req.TimeoutMs) * time.Millisecond
		}
		wctx, cancel := context.WithTimeout(ctx, timeout)
		res, err := d.sessions.WaitForQueuedMessage(wctx, req.SessionID, req.QueuedMessageID)
		cancel()
		d.sendSessionReply(client, protocol.MsgWaitForFinishResp, sm.RequestID, res, err)

	case protocol.MsgFetchTimelineReq:
		var req protocol.FetchTimelineRequest
		_ = json.Unmarshal(sm.Data, &req)
		res, err := d.sessions.FetchTimeline(req)
		d.sendHistoryPage(client, protocol.MsgFetchTimelineResp, sm.RequestID, res, err)

	case protocol.MsgPermissionRespReq:
		var req protocol.PermissionResponseRequest
		_ = json.Unmarshal(sm.Data, &req)
		err := d.sessions.ResolvePermission(req)
		d.sendSessionReply(client, protocol.MsgPermissionRespResp, sm.RequestID, rawJSONResolvedTrue, err)

	case protocol.MsgFetchProviderSessionsReq:
		var req struct {
			Cwd string `json:"cwd"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		list := d.providers.ListAllSessions(ctx, req.Cwd)
		d.sendSessionReply(client, protocol.MsgFetchProviderSessionsResp, sm.RequestID, list, nil)

	case protocol.MsgProvidersListReq:
		list := d.providers.Snapshots(ctx)
		d.sendSessionReply(client, protocol.MsgProvidersListResp, sm.RequestID, list, nil)

	case protocol.MsgListCommandsReq:
		pluginCmds := d.plugins.SlashCommands()
		provCmds := d.providerSlashCommands(ctx, sm.Data)
		if len(pluginCmds) == 0 && len(provCmds) == 0 {
			d.sendSessionReply(client, protocol.MsgListCommandsResp, sm.RequestID, rawJSONBuiltinSlashCommands, nil)
		} else {
			cmds := make([]protocol.SlashCommand, 0, len(builtinSlashCommands)+len(pluginCmds)+len(provCmds))
			cmds = append(cmds, builtinSlashCommands...)
			cmds = append(cmds, pluginCmds...)
			cmds = append(cmds, provCmds...)
			d.sendSessionReply(client, protocol.MsgListCommandsResp, sm.RequestID, cmds, nil)
		}

	// --- Git / Checkout ---
	case protocol.MsgCheckoutStatusReq:
		var req struct {
			Cwd        string `json:"cwd"`
			BaseBranch string `json:"baseBranch"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		if d.watcher != nil {
			d.watcher.Watch(req.Cwd)
		}
		st := d.git.Status(ctx, req.Cwd, d.baseRefFor(req.Cwd, req.BaseBranch))
		d.sendSessionReply(client, protocol.MsgCheckoutStatusResp, sm.RequestID, st, nil)

	case protocol.MsgCheckoutDiffReq:
		var req protocol.CheckoutDiffRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.git.DiffWithOptions(ctx, req.Cwd, git.DiffOptions{Mode: req.Mode, BaseRef: d.baseRefFor(req.Cwd, req.BaseRef), IgnoreWhitespace: req.IgnoreWhitespace, FromRef: req.FromRef, ToRef: req.ToRef, Paths: req.Paths, LoadGenerated: req.LoadGenerated})
		resp.Mode = req.Mode
		d.sendSessionReply(client, protocol.MsgCheckoutDiffResp, sm.RequestID, resp, err)

	case protocol.MsgCheckoutCommitsReq:
		var req protocol.CheckoutCommitsRequest
		_ = json.Unmarshal(sm.Data, &req)
		commits, err := d.git.Commits(ctx, req)
		d.sendSessionReply(client, protocol.MsgCheckoutCommitsResp, sm.RequestID, commits, err)

	case protocol.MsgCheckoutBranchesReq:
		var req struct {
			Cwd string `json:"cwd"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		branches, err := d.git.Branches(ctx, req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutBranchesResp, sm.RequestID, branches, err)

	case protocol.MsgFolderRepositoriesReq:
		var req protocol.FolderRepositoriesRequest
		_ = json.Unmarshal(sm.Data, &req)
		repositories, err := d.git.FolderRepositories(ctx, req.Cwd, req.Fresh)
		d.sendSessionReply(client, protocol.MsgFolderRepositoriesResp, sm.RequestID, repositories, err)

	case protocol.MsgCheckoutSwitchReq:
		var req struct {
			Cwd    string `json:"cwd"`
			Branch string `json:"branch"`
			Create bool   `json:"create"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.git.SwitchBranch(ctx, req.Cwd, req.Branch, req.Create)
		d.files.InvalidateGitStatus(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutSwitchResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgCheckoutStageReq:
		var req struct {
			Cwd   string   `json:"cwd"`
			Paths []string `json:"paths"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.git.Stage(ctx, req.Cwd, req.Paths)
		d.files.InvalidateGitStatus(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutStageResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgCheckoutUnstageReq:
		var req struct {
			Cwd   string   `json:"cwd"`
			Paths []string `json:"paths"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.git.Unstage(ctx, req.Cwd, req.Paths)
		d.files.InvalidateGitStatus(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutUnstageResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgCheckoutDiscardReq:
		var req struct {
			Cwd   string   `json:"cwd"`
			Paths []string `json:"paths"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.git.Discard(ctx, req.Cwd, req.Paths)
		d.files.InvalidateGitStatus(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutDiscardResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgCheckoutCommitReq:
		var req struct {
			Cwd     string `json:"cwd"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		if strings.TrimSpace(req.Message) == "" {
			// Only staged changes are committed; without any there is nothing to describe, so skip the model call and let git report it.
			if !d.git.HasStagedChanges(ctx, req.Cwd) {
				d.sendSessionReply(client, protocol.MsgCheckoutCommitResp, sm.RequestID, rawJSONOKFalse, errors.New("nothing staged to commit"))
				return
			}
			msg, genErr := d.metadataService().CommitMessageOrFallback(ctx, req.Cwd, d.metadataSelectionForCwd(req.Cwd))
			if genErr != nil {
				d.sendSessionReply(client, protocol.MsgCheckoutCommitResp, sm.RequestID, rawJSONOKFalse, genErr)
				return
			}
			req.Message = msg
		}
		err := d.git.Commit(ctx, req.Cwd, req.Message)
		d.files.InvalidateGitStatus(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutCommitResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgCheckoutPushReq:
		var req struct {
			Cwd string `json:"cwd"`
			// Force pushes with --force-with-lease; a plain force push is never offered.
			Force bool `json:"force"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		var err error
		if req.Force {
			err = d.git.ForcePush(ctx, req.Cwd)
		} else {
			err = d.git.Push(ctx, req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutPushResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgCheckoutPullReq:
		var req struct {
			Cwd string `json:"cwd"`
			// Rebase replays local commits onto the upstream instead of the fast-forward-only pull.
			Rebase bool `json:"rebase"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		var err error
		if req.Rebase {
			err = d.git.PullRebase(ctx, req.Cwd)
		} else {
			err = d.git.Pull(ctx, req.Cwd)
		}
		d.files.InvalidateGitStatus(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutPullResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgCheckoutStashReq:
		var req struct {
			Cwd     string `json:"cwd"`
			Action  string `json:"action"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		out, err := d.git.Stash(ctx, req.Cwd, req.Action, req.Message)
		d.files.InvalidateGitStatus(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutStashResp, sm.RequestID, struct {
			Output string `json:"output"`
		}{Output: out}, err)

	case protocol.MsgCheckoutPRCreateReq:
		var req struct {
			Cwd   string `json:"cwd"`
			Title string `json:"title"`
			Body  string `json:"body"`
			Base  string `json:"base"`
			Draft bool   `json:"draft"`
			// SessionID is the session that is to follow the change request, if any.
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Body) == "" {
			gen, genErr := d.metadataService().PullRequestOrFallback(ctx, req.Cwd, req.Base, d.metadataSelectionForCwd(req.Cwd))
			if genErr != nil {
				d.sendSessionReply(client, protocol.MsgCheckoutPRCreateResp, sm.RequestID, nil, genErr)
				return
			}
			if strings.TrimSpace(req.Title) == "" {
				req.Title = gen.Title
			}
			if strings.TrimSpace(req.Body) == "" {
				req.Body = gen.Body
			}
		}
		pr, err := d.git.CreateChangeRequest(ctx, req.Cwd, req.Title, req.Body, req.Base, req.Draft)
		d.sendSessionReply(client, protocol.MsgCheckoutPRCreateResp, sm.RequestID, pr, err)
		if err == nil && pr != nil && req.SessionID != "" {
			d.cr.followOpenedChangeRequest(req.SessionID, pr.URL)
		}

	case protocol.MsgCheckoutPRMergeReq:
		var req struct {
			Cwd             string `json:"cwd"`
			Number          int    `json:"number"`
			Method          string `json:"method"`
			ExpectedHeadSHA string `json:"expectedHeadSha"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.git.MergeChangeRequest(ctx, req.Cwd, req.Number, req.Method, req.ExpectedHeadSHA)
		d.sendSessionReply(client, protocol.MsgCheckoutPRMergeResp, sm.RequestID, rawJSONMergedTrue, err)

	// --- Files ---
	case protocol.MsgFileListReq:
		var req struct {
			Cwd  string `json:"cwd"`
			Path string `json:"path"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		list, err := d.files.List(req.Cwd, req.Path)
		d.sendSessionReply(client, protocol.MsgFileListResp, sm.RequestID, list, err)

	case protocol.MsgFileReadReq:
		var req struct {
			Cwd  string `json:"cwd"`
			Path string `json:"path"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		res, err := d.files.Read(req.Cwd, req.Path)
		d.sendSessionReply(client, protocol.MsgFileReadResp, sm.RequestID, res, err)

	case protocol.MsgFileWriteReq:
		var req struct {
			Cwd     string `json:"cwd"`
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.files.Write(req.Cwd, req.Path, req.Content)
		d.sendSessionReply(client, protocol.MsgFileWriteResp, sm.RequestID, rawJSONSavedTrue, err)

	case protocol.MsgFileDeleteReq:
		var req protocol.FileDeleteRequest
		_ = json.Unmarshal(sm.Data, &req)
		if req.Trash {
			res, err := d.files.Trash(req.Cwd, req.Path)
			d.sendSessionReply(client, protocol.MsgFileDeleteResp, sm.RequestID, res, err)
			return
		}
		err := d.files.Delete(req.Cwd, req.Path)
		d.sendSessionReply(client, protocol.MsgFileDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)

	case protocol.MsgFileRestoreReq:
		var req protocol.FileRestoreRequest
		_ = json.Unmarshal(sm.Data, &req)
		err := d.files.RestoreTrashed(req.Cwd, req.UndoID)
		d.sendSessionReply(client, protocol.MsgFileRestoreResp, sm.RequestID, rawJSONOKTrue, err)

	case protocol.MsgFileRenameReq:
		var req struct {
			Cwd     string `json:"cwd"`
			OldPath string `json:"oldPath"`
			NewPath string `json:"newPath"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.files.Rename(req.Cwd, req.OldPath, req.NewPath)
		d.sendSessionReply(client, protocol.MsgFileRenameResp, sm.RequestID, rawJSONRenamedTrue, err)

	// --- Terminals ---
	case protocol.MsgTerminalListReq:
		var req struct {
			WorkspaceID string `json:"workspaceId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		list := d.terminals.List(req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgTerminalListResp, sm.RequestID, list, nil)

	case protocol.MsgTerminalCreateReq:
		var req protocol.CreateTerminalRequest
		_ = json.Unmarshal(sm.Data, &req)
		if err := d.setTerminalCwd(&req); err != nil {
			d.sendSessionReply(client, protocol.MsgTerminalCreateResp, sm.RequestID, nil, err)
			return
		}
		var profile *protocol.TerminalProfile
		if req.ProfileID != "" {
			for _, p := range d.cfgMgr.Config().TerminalProfiles {
				if p.ID == req.ProfileID {
					cp := p
					profile = &cp
					break
				}
			}
			if profile == nil {
				d.sendSessionReply(client, protocol.MsgTerminalCreateResp, sm.RequestID, nil, fmt.Errorf("terminal profile not found: %s", req.ProfileID))
				return
			}
		}
		if wsEnv := d.workspaceProcessEnv(req.WorkspaceID, req.Cwd); len(wsEnv) > 0 {
			if profile == nil {
				profile = &protocol.TerminalProfile{}
			}
			merged := make(map[string]string, len(wsEnv)+len(profile.Env))
			for k, v := range wsEnv {
				merged[k] = v
			}
			for k, v := range profile.Env {
				merged[k] = v
			}
			profile.Env = d.withWorkspaceSecrets(req.WorkspaceID, merged)
		}
		profile, err := d.applyTerminalCreateHook(ctx, req, profile)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgTerminalCreateResp, sm.RequestID, nil, err)
			return
		}
		info, err := d.terminals.Create(req, profile)
		d.sendSessionReply(client, protocol.MsgTerminalCreateResp, sm.RequestID, info, err)

	case protocol.MsgTerminalAttachReq:
		var req struct {
			TerminalID string `json:"terminalId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		st, info, err := d.attachTerminal(client, req.TerminalID)
		d.sendSessionReply(client, protocol.MsgTerminalAttachResp, sm.RequestID, info, err)
		if err == nil {
			go st.send()
		}

	case protocol.MsgTerminalKillReq:
		var req struct {
			TerminalID string `json:"terminalId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.terminals.Kill(req.TerminalID)
		d.sendSessionReply(client, protocol.MsgTerminalKillResp, sm.RequestID, rawJSONKilledTrue, err)

	case protocol.MsgTerminalCaptureReq:
		var req protocol.TerminalCaptureRequest
		_ = json.Unmarshal(sm.Data, &req)
		res, err := d.terminals.CaptureLines(req)
		res = d.redactTerminalCapture(req.TerminalID, res)
		d.sendSessionReply(client, protocol.MsgTerminalCaptureResp, sm.RequestID, res, err)

	// --- Scripts ---
	case protocol.MsgScriptListReq:
		var req struct {
			WorkspaceID string `json:"workspaceId"`
			Cwd         string `json:"cwd"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		list, err := d.scripts.ListStatuses(req.WorkspaceID, req.Cwd)
		// What is wrong with kaji.yaml travels beside the scripts that still run instead of replacing them; an older client reads only the list.
		reply := protocol.SessionMessage{Type: protocol.MsgScriptListResp, RequestID: sm.RequestID}
		reply.Data, _ = protocol.MarshalSessionPayload(list)
		if err != nil {
			reply.Error = err.Error()
		}
		d.sendEnvelopeMessage(client, reply)

	case protocol.MsgScriptRunningReq:
		running := d.scripts.Running()
		for i := range running {
			running[i].OutputTail = ""
		}
		d.sendSessionReply(client, protocol.MsgScriptRunningResp, sm.RequestID, running, nil)

	case protocol.MsgScriptOutputReq:
		var req protocol.ScriptOutputRequest
		_ = json.Unmarshal(sm.Data, &req)
		out, err := d.scripts.Output(req)
		d.sendSessionReply(client, protocol.MsgScriptOutputResp, sm.RequestID, out, err)

	case protocol.MsgScriptStartReq:
		var req struct {
			WorkspaceID string `json:"workspaceId"`
			Cwd         string `json:"cwd"`
			ScriptID    string `json:"scriptId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		if err := d.assertWorkspaceAutomationAllowed(req.WorkspaceID, req.Cwd); err != nil {
			d.sendSessionReply(client, protocol.MsgScriptStartResp, sm.RequestID, nil, err)
			return
		}
		st, err := d.scripts.StartWithEnv(req.WorkspaceID, req.Cwd, req.ScriptID, d.workspaceProcessEnv(req.WorkspaceID, req.Cwd))
		d.sendSessionReply(client, protocol.MsgScriptStartResp, sm.RequestID, st, err)

	case protocol.MsgScriptStopReq:
		var req struct {
			StartedAt   *time.Time `json:"startedAt,omitempty"`
			WorkspaceID string     `json:"workspaceId"`
			Cwd         string     `json:"cwd"`
			ScriptID    string     `json:"scriptId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		var err error
		if req.StartedAt != nil {
			err = d.scripts.StopRun(req.WorkspaceID, req.Cwd, req.ScriptID, *req.StartedAt)
		} else {
			err = d.scripts.Stop(req.WorkspaceID, req.Cwd, req.ScriptID)
		}
		d.sendSessionReply(client, protocol.MsgScriptStopResp, sm.RequestID, rawJSONStoppedTrue, err)

	// --- Schedules ---
	case protocol.MsgScheduleListReq:
		list, err := d.schedules.List()
		d.sendSessionReply(client, protocol.MsgScheduleListResp, sm.RequestID, list, err)

	case protocol.MsgScheduleCreateReq:
		var sc protocol.Schedule
		_ = json.Unmarshal(sm.Data, &sc)
		saved, err := d.schedules.Create(sc)
		d.sendSessionReply(client, protocol.MsgScheduleCreateResp, sm.RequestID, saved, err)

	case protocol.MsgScheduleUpdateReq:
		var sc protocol.Schedule
		_ = json.Unmarshal(sm.Data, &sc)
		saved, err := d.schedules.Update(sc)
		d.sendSessionReply(client, protocol.MsgScheduleUpdateResp, sm.RequestID, saved, err)

	case protocol.MsgScheduleDeleteReq:
		var req struct {
			ScheduleID string `json:"scheduleId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.schedules.Delete(req.ScheduleID)
		d.sendSessionReply(client, protocol.MsgScheduleDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)

	case protocol.MsgScheduleRunOnceReq:
		var req struct {
			ScheduleID string `json:"scheduleId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		run, err := d.schedules.RunOnce(req.ScheduleID)
		d.sendSessionReply(client, protocol.MsgScheduleRunOnceResp, sm.RequestID, run, err)

	case protocol.MsgScheduleLoopStartReq:
		var req protocol.LoopStartRequest
		_ = json.Unmarshal(sm.Data, &req)
		sc, err := d.schedules.StartLoop(req)
		d.sendSessionReply(client, protocol.MsgScheduleLoopStartResp, sm.RequestID, sc, err)

	case protocol.MsgScheduleLoopStopReq:
		var req protocol.LoopStopRequest
		_ = json.Unmarshal(sm.Data, &req)
		sc, err := d.schedules.StopLoop(req.ScheduleID)
		d.sendSessionReply(client, protocol.MsgScheduleLoopStopResp, sm.RequestID, sc, err)

	case protocol.MsgScheduleLogsReq:
		var req struct {
			ScheduleID string `json:"scheduleId"`
			Limit      int    `json:"limit"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		runs, err := d.schedules.Logs(req.ScheduleID, req.Limit)
		d.sendSessionReply(client, protocol.MsgScheduleLogsResp, sm.RequestID, runs, err)

	case protocol.MsgScheduleRuntimeReq:
		d.sendSessionReply(client, protocol.MsgScheduleRuntimeResp, sm.RequestID, d.schedules.Runtime(), nil)

	// --- Plugins ---
	case protocol.MsgPluginListReq:
		list, err := d.plugins.List()
		d.sendSessionReply(client, protocol.MsgPluginListResp, sm.RequestID, list, err)

	case protocol.MsgPluginInstallReq:
		var req struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		p, err := d.plugins.InstallFromDirectory(req.Path)
		d.sendSessionReply(client, protocol.MsgPluginInstallResp, sm.RequestID, p, err)

	case protocol.MsgPluginToggleReq:
		var req struct {
			PluginID string `json:"pluginId"`
			Enabled  bool   `json:"enabled"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		p, err := d.plugins.SetEnabled(req.PluginID, req.Enabled)
		if err == nil {
			d.plugins.SyncProviders(d.providers, d.cfgMgr.Config())
		}
		d.sendSessionReply(client, protocol.MsgPluginToggleResp, sm.RequestID, p, err)

	case protocol.MsgPluginRemoveReq:
		var req struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.plugins.Remove(req.PluginID)
		d.sendSessionReply(client, protocol.MsgPluginRemoveResp, sm.RequestID, rawJSONRemovedTrue, err)

	// --- Daemon Config & Pairing ---
	case protocol.MsgDaemonStatusReq:
		status := daemonStatusResponse{
			ServerID:        d.cfgMgr.ServerID(),
			Version:         Version,
			Channel:         BuildChannel(),
			Commit:          BuildCommit(),
			ListenAddr:      d.listenAddr,
			HomeDir:         d.cfgMgr.HomeDir(),
			UptimeSec:       int(time.Since(d.startedAt).Seconds()),
			Sessions:        d.activeSessionCount(),
			RunningSessions: d.runningSessionCount(),
			Terminals:       len(d.terminals.List("")),
			PID:             os.Getpid(),
			StartedAt:       d.startedAt,
			DesktopManaged:  d.opts.DesktopManaged,
			ServiceManaged:  d.opts.ServiceManaged,
			LogPath:         d.cfgMgr.LogPath(),
			KeepAwake:       d.awake.Status(),
			Draining:        d.restartHeld(),
			GC:              d.gcStatus(),
		}
		if d.agentWorkers != nil {
			wc := d.agentWorkers.Count()
			status.Workers = &wc
		}
		if d.opts.ClusterStatus != nil {
			cs := d.clusterStatus()
			status.Cluster = &cs
		}
		d.sendSessionReply(client, protocol.MsgDaemonStatusResp, sm.RequestID, status, nil)

	case protocol.MsgDaemonConfigGetReq:
		d.sendSessionReply(client, protocol.MsgDaemonConfigGetResp, sm.RequestID, d.clientConfig(d.cfgMgr.Config()), nil)

	case protocol.MsgDaemonConfigSetReq:
		// A client that predates auto_update, placement, projects, proxy, worktrees, turn_repeat_calls, turn_retries, backup_models, archive_finished_after or quick_replies sends the config without it, which must not change it.
		current := d.cfgMgr.Config()
		next := protocol.DaemonConfig{AutoUpdate: current.AutoUpdate, Projects: current.Projects, Proxy: current.Proxy, Worktrees: current.Worktrees, TurnRepeatCalls: current.TurnRepeatCalls, TurnRetries: current.TurnRetries, BackupModels: slices.Clone(current.BackupModels), ArchiveFinishedAfter: current.ArchiveFinishedAfter, QuickReplies: slices.Clone(current.QuickReplies)}
		err := json.Unmarshal(sm.Data, &next)
		if err == nil {
			next.Placement, err = placementFromClient(sm.Data, current.Placement)
		}
		var proxy *url.URL
		if err == nil {
			proxy, err = takeProxyPassword(&next.Proxy)
		}
		if err == nil && next.Worktrees != current.Worktrees {
			err = checkWorktreeFolder(next.Worktrees)
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgDaemonConfigSetResp, sm.RequestID, nil, err)
			return
		}
		hooksWereEnabled := d.cfgMgr.Config().EnableTerminalAgentHooks
		saved, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
			preserveEnvironments(&next, *c)
			passHash, gc, webhook, center, pulls, rollout, clouds, pool, private := c.PasswordHash, c.GC, c.EventWebhook, c.ControlCenter, c.PullRequestEvents, c.Rollout, c.Cloud, c.CloudPool, c.PrivateHosts
			*c = next
			c.PasswordHash, c.GC, c.EventWebhook, c.ControlCenter, c.PullRequestEvents, c.Rollout, c.Cloud, c.CloudPool, c.PrivateHosts = passHash, gc, webhook, center, pulls, rollout, clouds, pool, private
		})
		if err == nil && saved.EnableTerminalAgentHooks != hooksWereEnabled {
			go applyTerminalAgentHooks(saved.EnableTerminalAgentHooks)
		}
		if err == nil {
			err = d.useProxy(proxy)
			d.replaceProviders()
			d.plugins.SetGlobalEnabled(saved.PluginsEnabled)
			d.awake.SetMode(saved.KeepAwakeMode())
			d.resources.SetEnabled(saved.HostPressureWarnings)
			d.remoteDesktopConfigChanged(saved)
			go d.schedules.LimitsChanged()
		}
		d.sendSessionReply(client, protocol.MsgDaemonConfigSetResp, sm.RequestID, d.clientConfig(saved), err)

	case protocol.MsgTailnetReq:
		var req protocol.TailnetRequest
		var status protocol.TailnetStatus
		err := json.Unmarshal(sm.Data, &req)
		if !client.meta.onThisComputer() || d.conn.tailnet == nil {
			err = fmt.Errorf("manage Tailscale from the host computer")
		}
		if err == nil {
			status, err = d.conn.tailnet.Manage(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgTailnetResp, sm.RequestID, status, err)

	case protocol.MsgDaemonPairingReq:
		offer := d.pairingOffer()
		d.sendSessionReply(client, protocol.MsgDaemonPairingResp, sm.RequestID, offer, nil)

	case protocol.MsgDaemonReloadReq:
		cfg, err := d.cfgMgr.Reload()
		if err == nil {
			err = d.useProxy(nil)
			d.replaceProviders()
			d.plugins.SetGlobalEnabled(cfg.PluginsEnabled)
			d.awake.SetMode(cfg.KeepAwakeMode())
			d.resources.SetEnabled(cfg.HostPressureWarnings)
			d.remoteDesktopConfigChanged(cfg)
			go d.schedules.LimitsChanged()
		}
		d.sendSessionReply(client, protocol.MsgDaemonReloadResp, sm.RequestID, d.clientConfig(cfg), err)

	case protocol.MsgImportProviderSessionReq:
		var req protocol.CreateSessionRequest
		_ = json.Unmarshal(sm.Data, &req)
		ag, err := d.sessions.Create(req)
		d.sendSessionReply(client, protocol.MsgImportProviderSessionResp, sm.RequestID, ag, err)

	default:
		if d.handleAccessSessionRPC(client, sm) || d.handleTimelineSyncRPC(ctx, client, sm) || d.handleAttentionSessionRPC(client, sm) || d.handleWorkspaceStatusRPC(client, sm) || d.handleMuteLabelsRPC(client, sm) || d.handleScheduleWebhookRPC(client, sm) {
			return
		}
		if d.handleLifecycleSessionRPC(ctx, client, sm) {
			return
		}
		if !d.handleWorktreeLifecycleRPC(ctx, client, sm) && !d.handleWorkspaceCleanupRPC(ctx, client, sm) && !d.handleGCRPC(client, sm) && !d.handleExtendedSessionRPC(ctx, client, sm) && !d.handleMetadataSessionRPC(ctx, client, sm) && !d.handleSessionOpsRPC(ctx, client, sm) && !d.handleBrowserHostRPC(ctx, client, sm) && !d.handleResourcesSessionRPC(ctx, client, sm) && !d.handlePlacementRPC(ctx, client, sm) && !d.handleControlRPC(ctx, client, sm) && !d.handleTaskRPC(ctx, client, sm) && !d.handleRemoteDesktopSessionRPC(client, sm) && !d.handleSessionMoveRPC(ctx, client, sm) && !d.handleSessionReadRPC(ctx, client, sm) && !d.handleMirrorRPC(ctx, client, sm) && !d.handleKilnRPC(ctx, client, sm) && !d.handleGoogleWorkRPC(ctx, client, sm) && !d.handleProjectImportRPC(ctx, client, sm) && !d.handleCanvasRPC(client, sm) && !d.handleSwarmRPC(client, sm) && !d.handleGitHostRPC(ctx, client, sm) {
			d.sendSessionReply(client, protocol.MsgRPCError, sm.RequestID, nil, fmt.Errorf("unsupported RPC %q", sm.Type))
		}
	}
}

func requireDirectory(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("directory %q does not exist", path)
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a directory", path)
	}
	return nil
}

// notARepository refuses a worktree of dir, which git knows nothing about.
func notARepository(dir string) error {
	return fmt.Errorf("%s is not a Git repository, which a worktree needs", dir)
}

func (d *Daemon) createProject(ctx context.Context, req protocol.CreateProjectRequest) (protocol.Project, error) {
	abs, err := filepath.Abs(req.Path)
	if err != nil {
		return protocol.Project{}, err
	}
	if err := requireDirectory(abs); err != nil {
		return protocol.Project{}, err
	}
	if existing, ok, err := d.store.FindProjectByPath(abs); err != nil {
		return protocol.Project{}, fmt.Errorf("the record of the project at %s cannot be read: %w", abs, err)
	} else if ok {
		return existing, nil
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = filepath.Base(abs)
	}
	isGit := d.git.IsGitRepo(ctx, abs)
	proj := protocol.Project{
		ID:            "proj-" + uuid.NewString()[:8],
		Name:          name,
		Path:          abs,
		IsGitRepo:     isGit,
		WorktreeSetup: req.WorktreeSetup,
	}
	if isGit {
		proj.DefaultBranch = d.git.DefaultBranch(ctx, abs)
		proj.RemoteURL = d.git.RemoteURL(ctx, abs)
	}
	saved, err := d.store.SaveProject(proj)
	if err == nil {
		d.broadcastSessionEvent(protocol.MsgProjectUpdateEvent, saved)
	}
	return saved, err
}

func (d *Daemon) createWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	savedWS, err := d.provisionWorkspace(ctx, req, "")
	if err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	resp := protocol.CreateWorkspaceResponse{Workspace: savedWS}
	if req.InitialSession != nil || strings.TrimSpace(req.InitialPrompt) != "" {
		cfg := protocol.SessionConfig{Provider: "demo"}
		if req.InitialSession != nil {
			cfg = *req.InitialSession
		}
		ag, err := d.sessions.Create(protocol.CreateSessionRequest{
			WorkspaceID: savedWS.ID,
			Cwd:         savedWS.Cwd,
			Config:      cfg,
			Prompt:      req.InitialPrompt, Attachments: req.InitialAttachments,
		})
		if err == nil {
			resp.Session = &ag
		}
	}
	return resp, nil
}

// provisionWorkspace resolves the project, optionally creates a worktree, and saves the workspace under wsID (generated when empty). Errors raised before any side effect are wrapped in creationRejectedError.
func (d *Daemon) provisionWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest, wsID string) (protocol.Workspace, error) {
	return d.provisionWorkspaceInGroup(ctx, req, wsID, "")
}

func (d *Daemon) provisionWorkspaceInGroup(ctx context.Context, req protocol.CreateWorkspaceRequest, wsID, groupID string) (protocol.Workspace, error) {
	if a := req.InitialSession; a != nil && a.Provider == "" && a.ProfileID == "" {
		return protocol.Workspace{}, creationRejectedError{session.ErrNoProvider}
	}
	var proj *protocol.Project
	if req.ProjectID != "" {
		p, ok, err := d.store.GetProject(req.ProjectID)
		if err != nil {
			return protocol.Workspace{}, creationRejectedError{fmt.Errorf("the record of project %s cannot be read: %w", req.ProjectID, err)}
		}
		if ok {
			proj = &p
		}
	}
	cwd := req.Cwd
	if cwd == "" && proj != nil {
		cwd = proj.Path
	}
	if cwd == "" {
		return protocol.Workspace{}, creationRejectedError{errors.New("workspace requires cwd or projectId")}
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return protocol.Workspace{}, creationRejectedError{err}
	}
	// A worktree is made from the project's checkout, so the request's own directory may be gone then.
	source := absCwd
	if req.CreateWorktree && proj != nil {
		source = proj.Path
	}
	if err := requireDirectory(source); err != nil {
		return protocol.Workspace{}, creationRejectedError{err}
	}
	// Asked now, because a project may have become a repository after it was added. Whoever asked for a worktree must not get a session that edits the directory itself.
	var repositories []string
	if req.CreateWorktree && !d.git.IsGitRepo(ctx, source) {
		if repositories, err = d.folderWorktreeSources(ctx, source, req, groupID); err != nil {
			return protocol.Workspace{}, creationRejectedError{err}
		}
	}
	if proj == nil {
		p, err := d.createProject(ctx, protocol.CreateProjectRequest{Path: absCwd})
		if err == nil {
			proj = &p
		} else if req.CreateWorktree {
			// Without its project the workspace would open in the main checkout instead of a worktree.
			return protocol.Workspace{}, creationRejectedError{err}
		}
	}
	if req.ParentWorkspaceID != "" {
		projectID := ""
		if proj != nil {
			projectID = proj.ID
		}
		if err := validateWorkspaceParent(d.store.GetWorkspace, wsID, req.ParentWorkspaceID, projectID); err != nil {
			return protocol.Workspace{}, creationRejectedError{err}
		}
	}

	kind := protocol.WorkspaceKindDirectory
	branch := ""
	baseBranch := req.BaseBranch
	if d.git.IsGitRepo(ctx, absCwd) {
		kind = protocol.WorkspaceKindLocalCheckout
		if baseBranch == "" {
			baseBranch = d.git.DefaultBranch(ctx, absCwd)
		}
	}
	var untrusted *protocol.UntrustedWorkspaceSource
	if len(repositories) > 0 {
		wctx, release := d.creationService().untilStopped(ctx)
		absCwd, branch, err = d.createFolderWorktrees(wctx, proj.Path, repositories, req)
		release()
		if err != nil {
			return protocol.Workspace{}, err
		}
	} else if req.CreateWorktree {
		wctx, release := d.creationService().untilStopped(ctx)
		wt, err := d.createWorkspaceWorktree(wctx, proj.Path, req, baseBranch)
		release()
		var failed *git.WorktreeAddError
		if errors.As(err, &failed) && !failed.Left {
			// Nothing of the worktree is left, so the same request may run again.
			return protocol.Workspace{}, creationRejectedError{err}
		}
		if err != nil {
			return protocol.Workspace{}, err
		}
		absCwd, branch, baseBranch, untrusted = wt.Path, wt.Branch, wt.BaseBranch, wt.UntrustedSource
		if wt.UntrustedSource == nil {
			d.dispatchWorkflowHook(hookWorktreeCreated, wt.Path, map[string]string{"repoRoot": proj.Path, "worktreeDir": wt.Path, "branch": wt.Branch, "baseBranch": wt.BaseBranch})
		}
		kind = protocol.WorkspaceKindWorktree
	} else if kind == protocol.WorkspaceKindLocalCheckout {
		// Opening an existing fork checkout keeps it gated.
		untrusted = d.git.CheckoutUntrustedSource(ctx, absCwd)
	}
	st := d.git.Status(ctx, absCwd, baseBranch)
	if branch == "" {
		branch = st.Branch
	}
	title, titleSource := strings.TrimSpace(req.Title), req.TitleSource
	switch {
	case title == "":
		title, titleSource = protocol.WorkspacePlaceholderTitle(branch, absCwd), protocol.TitleSourceAuto
	case titleSource == "":
		titleSource = protocol.TitleSourceUser
	}
	if wsID == "" {
		wsID = "ws-" + uuid.NewString()[:8]
	}
	ws := protocol.Workspace{
		ID:             wsID,
		Title:          title,
		TitleSource:    titleSource,
		Cwd:            absCwd,
		Kind:           kind,
		Branch:         branch,
		BaseBranch:     baseBranch,
		CheckoutStatus: &st,
	}
	if groupID != "" {
		ws.ArenaGroupID = groupID
		ws.ArenaPrompt = req.InitialPrompt
		ws.ArenaStart = d.git.BranchCommit(ctx, absCwd, branch)
	}
	ws.UntrustedSource = untrusted
	ws.ParentWorkspaceID = req.ParentWorkspaceID
	ws.CreatedBy = req.CreatedBy
	if req.CallerSessionID != "" {
		if _, ok := d.sessions.Get(req.CallerSessionID); ok {
			ws.CreatorSessionID = req.CallerSessionID
		}
	}
	if proj != nil {
		ws.ProjectID = proj.ID
	}
	if kind == protocol.WorkspaceKindWorktree {
		ws.OriginalWorkDir = proj.Path
		d.prepareWorktreeLifecycle(&ws, proj)
	}
	if len(repositories) > 0 {
		ws.OriginalWorkDir, ws.RepositoryWorktrees = proj.Path, repositories
	}
	savedWS, err := d.store.SaveWorkspace(ws)
	if err != nil {
		return protocol.Workspace{}, err
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, savedWS)
	d.plugins.Notify(plugins.HookWorkspaceCreateAfter, savedWS.Cwd, map[string]any{"workspace": hookWorkspace(savedWS)})
	if req.InitialSession != nil || strings.TrimSpace(req.InitialPrompt) != "" {
		cfg := protocol.SessionConfig{Provider: "demo"}
		if req.InitialSession != nil {
			cfg = *req.InitialSession
		}
		autoName := workspaceAutoName{workspaceID: savedWS.ID, prompt: req.InitialPrompt, selection: &metadata.Candidate{Provider: cfg.Provider, Model: cfg.Model, ThinkingOptionID: cfg.ThinkingOption}}
		if strings.TrimSpace(req.Title) == "" {
			autoName.placeholderTitle = savedWS.Title
		}
		// Only a branch createWorkspaceWorktree auto-named is a placeholder; checked-out branches and PRs keep their names.
		if kind == protocol.WorkspaceKindWorktree && req.BranchName == "" && req.CheckoutSource == nil && req.PRNumber <= 0 && req.WorktreeAction != protocol.WorktreeActionCheckout {
			autoName.placeholderBranch = branch
		}
		d.scheduleWorkspaceAutoName(autoName)
	}
	if kind == protocol.WorkspaceKindWorktree {
		d.startCreatedWorktreeSetup(savedWS)
	}
	return savedWS, nil
}

func nonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return "workspace"
}

// startAgentWorkers reattaches the agent workers a previous daemon left running. Without a kaji executable, or on a platform without detached processes, it returns nil and sessions run in the daemon.
func startAgentWorkers(workerBin, home string, opts Options) *agentworker.Host {
	if workerBin == "" || opts.StudioPractice {
		return nil
	}
	host, err := agentworker.NewHost(agentworker.HostOptions{Command: []string{workerBin, "_agent-worker"}, Dir: filepath.Join(home, "agent-workers"), Version: Version, Link: opts.WorkerLink})
	if err != nil {
		log.Printf("sessions run in the daemon: %v", err)
		return nil
	}
	host.Restore()
	return host
}

// resolvePTYWorkerBinary returns the local `kaji` CLI executable when running outside `go test`,
// enabling detached PTY workers that survive daemon restarts.
func resolvePTYWorkerBinary() string {
	if exe, err := os.Executable(); err == nil {
		base := filepath.Base(exe)
		if base == "kaji" || base == "kaji.exe" {
			return exe
		}
	}
	return ""
}
