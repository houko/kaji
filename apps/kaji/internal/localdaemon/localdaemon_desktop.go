//go:build !js && !ios && !android

package localdaemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Mode says how the app runs the local daemon.
type Mode string

const (
	// ModeEmbedded runs the daemon inside the app process: it stops when the app quits.
	ModeEmbedded Mode = "embedded"
	// ModeManaged runs the bundled kaji CLI as a detached `kaji daemon run` the app started and may stop on quit.
	ModeManaged Mode = "managed"
	// ModeExternal is a daemon someone else started (`kaji daemon start`, a service); the app only connects to it.
	ModeExternal Mode = "external"
)

const defaultListen = "127.0.0.1:6767"

// LaunchOptions configures Launch.
type LaunchOptions struct {
	Home   string
	Listen string // empty: adopt this home's daemon, else 127.0.0.1:6767 with an ephemeral-port fallback
	// PreferManaged runs the bundled CLI out of process when the build ships one, so agents can outlive the app.
	PreferManaged bool
	// AppVersion is this app's daemon version (server.Version by default): an app-managed daemon of another version is adopted with a PendingUpdate, and Replace swaps it for this version once it is idle.
	AppVersion string
	// StartTimeout bounds a managed daemon's startup; zero uses the control default.
	StartTimeout time.Duration
}

// Launch connects the app to its local daemon: it adopts one already serving the home, else starts the bundled CLI detached when PreferManaged, else embeds the daemon in this process. An app-managed daemon of another version is adopted too, not stopped, since it may be running agents: the handle reports a PendingUpdate and Replace swaps it once it is idle.
func Launch(opts LaunchOptions) (*Handle, error) {
	if opts.AppVersion == "" {
		opts.AppVersion = server.Version
	}
	if opts.Listen == "" {
		if inst, ok, err := control.Find(opts.Home); err == nil && ok && inst.Healthy {
			ownedByApp := inst.DesktopManaged && !inst.Embedded
			if !ownedByApp {
				return &Handle{mode: ModeExternal, home: opts.Home, addr: inst.ListenAddr, pid: inst.PID}, nil
			}
			h := &Handle{mode: ModeManaged, home: opts.Home, addr: inst.ListenAddr, pid: inst.PID, startTimeout: opts.StartTimeout}
			// Bundles can have the same marketing version but different Studio RPCs.
			if opts.AppVersion != "" && (inst.Version != opts.AppVersion || inst.StudioRevision < protocol.StudioProtocolRevision) && ManagedSupported() {
				h.pending = &PendingUpdate{From: inst.Version, To: opts.AppVersion, Executable: inst.Executable}
			}
			return h, nil
		} else if control.Healthy(defaultListen) {
			// A daemon without a PID record for this home (another home, an older build) already serves the default port.
			return &Handle{mode: ModeExternal, home: opts.Home, addr: defaultListen}, nil
		}
	}
	if opts.PreferManaged && ManagedSupported() {
		if h, err := StartManaged(opts.Home, opts.Listen, opts.StartTimeout); err == nil {
			h.startTimeout = opts.StartTimeout
			return h, nil
		}
	}
	listen := opts.Listen
	if listen == "" {
		listen = defaultListen
	}
	h, err := Start(opts.Home, listen)
	if err != nil && opts.Listen == "" {
		// Fall back to an ephemeral port when 6767 is taken by another service.
		h, err = Start(opts.Home, "127.0.0.1:0")
	}
	return h, err
}

// Handle wraps the desktop app's local Kaji daemon, embedded in this process or running as the bundled CLI.
type Handle struct {
	mu          sync.Mutex
	mode        Mode
	home        string
	addr        string
	daemon      *server.Daemon
	pid         int
	keepRunning bool
	forUpdate   bool
	// pending is the update waiting to replace an adopted app-managed daemon of another version (see update_desktop.go).
	pending *PendingUpdate
	// startTimeout bounds a managed daemon's startup; zero uses the control default.
	startTimeout time.Duration
}

// Start launches an in-process Kaji daemon listening on listenAddr (e.g. "127.0.0.1:6767" or "127.0.0.1:0"). A restart request replaces it in place on the same address.
func Start(homeDir, listenAddr string) (*Handle, error) {
	h := &Handle{mode: ModeEmbedded, home: homeDir}
	d, err := h.startEmbedded(listenAddr)
	if err != nil {
		return nil, err
	}
	h.daemon = d
	h.addr = d.Addr()
	h.pid = os.Getpid()
	return h, nil
}

func (h *Handle) startEmbedded(listenAddr string) (*server.Daemon, error) {
	return server.Start(server.Options{
		HomeDir:        h.home,
		ListenAddr:     listenAddr,
		DesktopManaged: true,
		Embedded:       true,
		OnLifecycle:    h.onEmbeddedLifecycle,
	})
}

// onEmbeddedLifecycle restarts the embedded daemon on its previous address; a shutdown leaves it closed until the app starts it again.
func (h *Handle) onEmbeddedLifecycle(in server.LifecycleIntent) {
	if in.Action != server.LifecycleRestart {
		return
	}
	h.mu.Lock()
	addr := h.addr
	h.mu.Unlock()
	var d *server.Daemon
	var err error
	// The old listener was just closed; retry briefly in case the port is still being released.
	for i := 0; i < 20; i++ {
		if d, err = h.startEmbedded(addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return
	}
	h.mu.Lock()
	h.daemon = d
	h.mu.Unlock()
}

// StartManaged launches the bundled kaji CLI as a detached daemon for homeDir, or adopts a healthy one already serving it.
func StartManaged(homeDir, listenAddr string, timeout time.Duration) (*Handle, error) {
	bin := BundledCLI()
	if bin == "" {
		return nil, os.ErrNotExist
	}
	var args []string
	if listenAddr != "" {
		args = append(args, "--listen", listenAddr)
	}
	args = append(args, "--desktop-managed")
	res, err := control.Start(control.StartOptions{Home: homeDir, Binary: bin, Args: args, Timeout: timeout})
	if err != nil {
		return nil, err
	}
	return &Handle{mode: ModeManaged, home: homeDir, addr: res.Instance.ListenAddr, pid: res.Instance.PID}, nil
}

// BundledCLI returns the kaji CLI shipped beside the app executable (macOS Contents/MacOS/<id>.kaji-cli, Windows kaji-cli.exe, Linux kaji-cli), or KAJI_CLI_PATH when set; empty when this build has none.
func BundledCLI() string {
	if p := strings.TrimSpace(os.Getenv("KAJI_CLI_PATH")); p != "" {
		if isExecutable(p) {
			return p
		}
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	candidates := []string{filepath.Join(dir, "kaji-cli"), filepath.Join(dir, "kaji-cli.exe")}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.kaji-cli")); len(matches) > 0 {
		candidates = append(matches, candidates...)
	}
	for _, c := range candidates {
		if c != exe && isExecutable(c) {
			return c
		}
	}
	return ""
}

func isExecutable(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && (info.Mode()&0o111 != 0 || strings.HasSuffix(strings.ToLower(p), ".exe"))
}

// Mode reports whether the daemon is embedded or managed.
func (h *Handle) Mode() Mode {
	if h == nil {
		return ""
	}
	return h.mode
}

// PID is the process the daemon runs in (this app's for an embedded daemon).
func (h *Handle) PID() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pid
}

func (h *Handle) WSURL() string {
	if a := h.Addr(); a != "" {
		return "ws://" + a + "/ws"
	}
	return ""
}

func (h *Handle) Addr() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.addr
}

// SetKeepRunning chooses whether Close leaves a managed daemon running after the app quits.
func (h *Handle) SetKeepRunning(keep bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.keepRunning = keep
	h.mu.Unlock()
}

// PreserveForUpdate stops a managed daemon on quit so its replacement can adopt the existing PTY workers.
func (h *Handle) PreserveForUpdate() {
	h.mu.Lock()
	h.forUpdate = true
	h.mu.Unlock()
}

// Close releases the daemon as the app quits: an embedded daemon closes, keeping terminals in their PTY workers; a managed daemon is stopped unless keep-running is set.
func (h *Handle) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	d, mode, keep, update := h.daemon, h.mode, h.keepRunning, h.forUpdate
	h.mu.Unlock()
	switch mode {
	case ModeEmbedded:
		if d != nil {
			d.Close()
		}
	case ModeManaged:
		if update {
			_ = h.stop(true)
		} else if !keep {
			_ = h.Stop()
		}
	}
}

// Stop shuts the daemon down and closes its terminals, over the shutdown RPC first and by signal otherwise.
func (h *Handle) Stop() error {
	return h.stop(false)
}

func (h *Handle) stop(keepTerminals bool) error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	d, mode, home, addr, update := h.daemon, h.mode, h.home, h.addr, h.forUpdate
	h.mu.Unlock()
	if mode == ModeEmbedded {
		if d != nil {
			d.Shutdown(keepTerminals)
		}
		return nil
	}
	_, err := control.Stop(home, control.StopOptions{
		Timeout: 8 * time.Second,
		Force:   !update,
		RequestShutdown: func(ctx context.Context, _ control.Instance) error {
			cl := client.New(client.Options{URL: "ws://" + addr + "/ws", ClientType: protocol.ClientDesktop}, client.EventHandlers{})
			if err := cl.Connect(ctx); err != nil {
				return err
			}
			defer cl.Close()
			_, err := cl.ShutdownServer(ctx, keepTerminals)
			return err
		},
	})
	return err
}

func Supported() bool { return true }

// ManagedSupported reports whether this build ships a kaji CLI the app can run as a detached daemon.
func ManagedSupported() bool { return BundledCLI() != "" }
