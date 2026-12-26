//go:build !js && !ios && !android

package localdaemon

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localbuild"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Mode says how the app runs the local daemon.
type Mode string

const (
	// ModeManaged runs the kaji CLI as a detached `kaji daemon run` the app started and may stop on quit.
	ModeManaged Mode = "managed"
	// ModeExternal is a daemon someone else started (`kaji daemon start`, a service); the app only connects to it.
	ModeExternal Mode = "external"
)

const defaultListen = "127.0.0.1:6767"

// LaunchOptions configures Launch.
type LaunchOptions struct {
	Home   string
	Listen string // empty: adopt this home's daemon, else 127.0.0.1:6767 with an ephemeral-port fallback
	// OwnHome keeps an app whose environment names a home on the daemon of that home. Otherwise Launch prefers this computer's daemon (service.HostHome) whenever one runs. Home always keeps the app.
	OwnHome bool
	// ConnectOnly never starts a daemon and takes a running one as someone else's.
	ConnectOnly bool
	// PreferManaged is retained for callers; local daemons always run out of process via kaji-cli.
	PreferManaged bool
	// AppVersion is this app's version: an app-managed daemon of another version is adopted with a PendingUpdate, and Replace swaps it once it is idle. A newer daemon is kept.
	AppVersion string
	// StartTimeout bounds a managed daemon's startup; zero uses the control default.
	StartTimeout time.Duration
}

// Launch connects the app to its local daemon. It attaches to this computer's daemon when one runs, wherever the service that runs it keeps its home, so that the app shows the sessions the CLI and other computers see; an app variant with a home of its own, such as Kaji Studio, does too unless the user chose otherwise. Without one it adopts one already serving the home, else starts the active kaji-cli detached. An app-managed daemon of another version is adopted too, not stopped, since it may be running sessions: the handle reports a PendingUpdate and Replace swaps it once it is idle. A daemon known to be newer stays without one, so that two versions of the app on one home do not keep swapping it and old code does not open new data, unless the user picked the older build. Returns ErrNoDaemonBinary if no kaji-cli executable exists.
func Launch(opts LaunchOptions) (*Handle, error) {
	if opts.Listen == "" {
		if opts.Home == "" && !(opts.OwnHome && HasOwnHome()) {
			if h := attachHost(opts.Home); h != nil {
				return h, nil
			}
		}
		if inst, ok, err := control.Find(opts.Home); err == nil && ok && answers(inst) {
			if !inst.DesktopManaged || opts.ConnectOnly {
				return &Handle{mode: ModeExternal, home: opts.Home, addr: inst.ListenAddr, pid: inst.PID}, nil
			}
			h := &Handle{mode: ModeManaged, home: opts.Home, addr: inst.ListenAddr, pid: inst.PID, startTimeout: opts.StartTimeout}
			active := ActiveCLI(opts.Home)
			targetVer := opts.AppVersion
			if selVer, selBin, ok := devrelease.SelectedDaemon(opts.Home); ok && sameExecutable(active, selBin) && selVer != "" {
				targetVer = selVer
			}
			// Bundles can have the same marketing version but different Studio RPCs or binary digests.
			if active != "" && !sameExecutable(inst.Executable, active) {
				var activeSHA string
				shaMismatch := false
				if inst.BuildSHA256 != "" {
					if sum, err := devrelease.Digest(active); err == nil && sum != "" {
						activeSHA = sum
						shaMismatch = activeSHA != inst.BuildSHA256
					}
				}
				versionOrStudioMismatch := targetVer != "" && (inst.Version != targetVer || inst.StudioRevision < protocol.StudioProtocolRevision)
				if versionOrStudioMismatch || shaMismatch {
					to := targetVer
					if to == "" {
						to = inst.Version
					}
					p := &PendingUpdate{From: inst.Version, To: to, Executable: inst.Executable, picked: userPicked(opts.Home, active, inst.Executable)}
					if shaMismatch {
						p.TargetSHA256 = activeSHA
					}
					if p.picked || !keepNewer(inst, to) {
						h.pending = p
					}
				}
			}
			return h, nil
		} else if control.Healthy(defaultListen) {
			// A daemon without a PID record for this home (another home, an older build) already serves the default port.
			return external(opts.Home, defaultListen), nil
		}
	}
	if opts.ConnectOnly {
		return external(opts.Home, cmp.Or(opts.Listen, defaultListen)), nil
	}
	if bin := ActiveCLI(opts.Home); bin == "" {
		return nil, ErrNoDaemonBinary
	} else {
		h, err := startManagedWithBin(opts.Home, bin, opts.Listen, opts.StartTimeout)
		if err != nil && opts.Listen == "" && isAddrInUseErr(err) {
			// Fall back to an ephemeral port when 6767 is taken by another service.
			h, err = startManagedWithBin(opts.Home, bin, "127.0.0.1:0", opts.StartTimeout)
		}
		return h, err
	}
}

// keepNewer reports whether the running daemon inst is a newer build than version and new enough for this app's RPCs.
func keepNewer(inst control.Instance, version string) bool {
	return backendrelease.Downgrade(inst.Version, version) && inst.StudioRevision >= protocol.StudioProtocolRevision
}

// userPicked reports whether the user chose the CLI active for home over the one that runs: with $KAJI_CLI_PATH, by selecting a backend, or by switching the app to a local build or back from one. A downloaded backend is selected by the app itself and does not count.
func userPicked(home, active, running string) bool {
	if strings.TrimSpace(os.Getenv("KAJI_CLI_PATH")) != "" {
		return true
	}
	if sel, err := devrelease.LoadDaemonSelection(home); err == nil && sel.Current.Repo != backendrelease.Repository && sameExecutable(active, devrelease.ActiveDaemonBinary(home)) {
		return true
	}
	builds, err := localbuild.Open(home)
	if err != nil {
		return false
	}
	sel, err := builds.Load()
	if err != nil {
		return false
	}
	return sel.Current.ID != "" || sel.Previous.ID != "" && sameExecutable(running, devrelease.Binary(builds.Release(sel.Previous.ID), "kaji-cli"))
}

func isAddrInUseErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "address already in use") || strings.Contains(msg, "bind:")
}

// Handle wraps the desktop app's local Kaji daemon running as a kaji-cli process.
type Handle struct {
	mu   sync.Mutex
	mode Mode
	home string
	// foreign marks this computer's daemon in a home that is not the app's: the app never stops, updates or replaces it.
	foreign     bool
	addr        string
	pid         int
	keepRunning bool
	forUpdate   bool
	// pending is the update waiting to replace an adopted app-managed daemon of another version (see update_desktop.go).
	pending *PendingUpdate
	// startTimeout bounds a managed daemon's startup; zero uses the control default.
	startTimeout time.Duration
}

// StartManaged launches the active kaji CLI as a detached daemon for homeDir, or adopts a healthy one already serving it.
func StartManaged(homeDir, listenAddr string, timeout time.Duration) (*Handle, error) {
	bin := ActiveCLI(homeDir)
	if bin == "" {
		return nil, ErrNoDaemonBinary
	}
	return startManagedWithBin(homeDir, bin, listenAddr, timeout)
}

func startManagedWithBin(homeDir, bin, listenAddr string, timeout time.Duration) (*Handle, error) {
	var args []string
	if listenAddr != "" {
		args = append(args, "--listen", listenAddr)
	}
	args = append(args, "--desktop-managed")
	res, err := control.Start(control.StartOptions{Home: homeDir, Binary: bin, Args: args, Timeout: timeout})
	if err != nil {
		return nil, err
	}
	return &Handle{mode: ModeManaged, home: homeDir, addr: res.Instance.ListenAddr, pid: res.Instance.PID, startTimeout: timeout}, nil
}

// ActiveCLI resolves the kaji-cli binary to run for home:
// 1. $KAJI_CLI_PATH (when set)
// 2. verified <home>/daemon-builds/selected.json matching protocol.ProtocolVersion, unless the bundled CLI supersedes it (backendrelease.Superseded)
// 3. sibling BundledCLI() beside the desktop executable.
func ActiveCLI(home string) string {
	if p := strings.TrimSpace(os.Getenv("KAJI_CLI_PATH")); p != "" {
		if isExecutable(p) {
			return p
		}
		return ""
	}
	path, _ := selectedCLI(home, core.App().Version, bundledSiblingCLI())
	return path
}

// ActiveVersion is the version of the CLI ActiveCLI resolves, "" when there is none or $KAJI_CLI_PATH names it.
func ActiveVersion(home string) string {
	if strings.TrimSpace(os.Getenv("KAJI_CLI_PATH")) != "" {
		return ""
	}
	path, version := selectedCLI(home, core.App().Version, bundledSiblingCLI())
	if path == "" {
		return ""
	}
	return version
}

func selectedCLI(home, version, bundled string) (path, cliVersion string) {
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		return bundled, version
	}
	t := sel.Current
	if bundled != "" && backendrelease.Superseded(t, version) {
		return bundled, version
	}
	if path, v, err := devrelease.VerifyDaemonTarget(home, t); err == nil {
		return path, v
	}
	return bundled, version
}

// BundledCLI returns the kaji CLI shipped beside the app executable (macOS Contents/MacOS/<id>.kaji-cli, Windows kaji-cli.exe, Linux kaji-cli), or KAJI_CLI_PATH when set; empty when this build has none.
func BundledCLI() string {
	if p := strings.TrimSpace(os.Getenv("KAJI_CLI_PATH")); p != "" {
		if isExecutable(p) {
			return p
		}
		return ""
	}
	return bundledSiblingCLI()
}

var (
	bundledSiblingOnce sync.Once
	bundledSiblingPath string
)

func bundledSiblingCLI() string {
	bundledSiblingOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			return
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
				bundledSiblingPath = c
				return
			}
		}
	})
	return bundledSiblingPath
}

func isExecutable(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && (info.Mode()&0o111 != 0 || strings.HasSuffix(strings.ToLower(p), ".exe"))
}

func sameExecutable(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		_, err := os.Stat(a)
		return err == nil
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// Mode reports whether the daemon is managed or external.
func (h *Handle) Mode() Mode {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.mode
}

// Home is the home directory of the daemon, "" for the one the environment names.
func (h *Handle) Home() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.home
}

// Foreign reports whether the daemon is this computer's, in another home than the app's own.
func (h *Handle) Foreign() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.foreign
}

// PID is the process the daemon runs in.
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

// Refresh re-reads the home's PID record and /health after an out-of-band CLI swap or restart, updating the handle's addr, pid, and mode.
func (h *Handle) Refresh() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	home := h.home
	h.mu.Unlock()
	inst, ok, err := control.Find(home)
	if err != nil {
		return err
	}
	if !ok || !inst.Healthy {
		return fmt.Errorf("no healthy daemon running for %s", home)
	}
	h.mu.Lock()
	h.addr = inst.ListenAddr
	h.pid = inst.PID
	if inst.DesktopManaged && !h.foreign {
		h.mode = ModeManaged
	} else {
		h.mode = ModeExternal
	}
	if h.pending != nil && inst.Version == h.pending.To && inst.StudioRevision >= protocol.StudioProtocolRevision && (h.pending.TargetSHA256 == "" || inst.BuildSHA256 == h.pending.TargetSHA256) {
		h.pending = nil
	}
	// Another version of the app may have brought a daemon newer than the one waiting here.
	if h.pending != nil && !h.pending.picked && keepNewer(inst, h.pending.To) {
		h.pending = nil
	}
	h.mu.Unlock()
	return nil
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
	if h == nil {
		return
	}
	h.mu.Lock()
	h.forUpdate = true
	h.mu.Unlock()
}

// Close releases the daemon as the app quits: a managed daemon is stopped unless keep-running is set.
func (h *Handle) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	mode, keep, update := h.mode, h.keepRunning, h.forUpdate
	h.mu.Unlock()
	if mode != ModeManaged {
		return
	}
	if update {
		_ = h.stop(true)
	} else if !keep {
		_ = h.Stop()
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
	home, addr, update := h.home, h.addr, h.forUpdate
	h.mu.Unlock()
	wsURL := "ws://" + addr + "/ws"
	_, err := control.Stop(home, control.StopOptions{
		// The usual time to stop: a daemon that is deploying needs most of it to give back what it holds on the platform.
		Force: !update && !keepTerminals,
		RequestShutdown: func(ctx context.Context, inst control.Instance) error {
			target := wsURL
			if inst.ListenAddr != "" {
				target = "ws://" + inst.ListenAddr + "/ws"
			}
			cl := client.New(client.Options{
				URL:        target,
				ClientType: protocol.ClientDesktop,
				AuthToken:  LocalCredential(home, target),
			}, client.EventHandlers{})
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

// ManagedSupported reports whether a kaji CLI binary is available to run as a detached daemon.
func ManagedSupported() bool { return ActiveCLI("") != "" }
