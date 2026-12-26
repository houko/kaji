//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/cluster"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/rolloutlog"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// ClusterSupported reports whether a standalone daemon runs behind a balancer here (see package cluster).
const ClusterSupported = clusterSupported

// MemberFlags are the hidden flags a balancer starts a daemon with. The balancer may be older than the daemon, so they must keep their names and meaning.
type MemberFlags struct {
	Base, Balancer string
}

func (f *MemberFlags) Register(fs *pflag.FlagSet) {
	fs.StringVar(&f.Base, "cluster-member", "", "Run behind a balancer, with sockets at this path")
	fs.StringVar(&f.Balancer, "cluster-balancer", "", "Control socket of the balancer")
	for _, name := range []string{"cluster-member", "cluster-balancer"} {
		_ = fs.MarkHidden(name)
	}
}

// RunDaemon runs a standalone daemon behind a balancer until SIGINT/SIGTERM or a shutdown RPC. This process is the balancer; the daemons are its children.
func RunDaemon(listen string, serviceManaged, webUI bool, webUIDir string) error {
	prepareDaemonEnv()
	mgr, err := config.Open(cmdutil.FlagHome)
	if err != nil {
		return err
	}
	home := mgr.HomeDir()
	if rec, ok := config.RunningDaemon(home); ok {
		return &config.DaemonRunningError{HomeDir: home, Record: &rec}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if serviceManaged {
		// The service names the binary it was installed with. After an update a newer one is selected.
		if newer := newerRelease(home); newer != "" {
			fmt.Printf("Starting the installed update %s\n", newer)
			if err := reexecDaemon(newer); err != nil {
				slog.Warn("start the installed update", "binary", newer, "err", err)
			}
		}
	}
	addr := listen
	if addr == "" {
		addr = mgr.Config().ListenAddr
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	dir, cleanup, err := cluster.SocketDir(home)
	if err != nil {
		_ = ln.Close()
		return err
	}
	defer cleanup()
	defer withdrawAddress(mgr)

	args := []string{"daemon", "run", "--home", home, "--listen", ln.Addr().String()}
	if serviceManaged {
		args = append(args, "--service-managed")
	}
	if webUI {
		args = append(args, "--web-ui")
	}
	if webUIDir != "" {
		args = append(args, "--web-ui-dir", webUIDir)
	}
	before, _ := devrelease.LoadDaemonSelection(home)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	err = cluster.New(cluster.Options{
		Listener: ln,
		Dir:      dir,
		Spawn:    func(spec cluster.Spec) (cluster.Process, error) { return spawnMember(spec, args) },
		Moved: func() bool {
			now, err := config.Open(home)
			return err == nil && listen == "" && now.Config().ListenAddr != addr
		},
		Newer: backendrelease.Newer,
		Previous: func(active string) string {
			prev, _ := previousDaemon(home, active)
			return prev.Version
		},
		RollBack: func(active string) (devrelease.DaemonTarget, func(), error) { return rollBackTarget(home, active) },
		Replaced: func(from, to devrelease.DaemonTarget) {
			before, _ = devrelease.LoadDaemonSelection(home)
			after, err := devrelease.SelectDaemon(home, to)
			if err == nil && before.Current.ID == "" && before.Current.Binary != from.Binary {
				// The daemon was installed by hand, so nothing selected it. It is still the one to roll back to.
				if after.Previous = from; server.BuildChannel() == server.ChannelRelease {
					after.Previous.Repo = backendrelease.Repository
				}
				err = devrelease.SaveDaemonSelection(home, after)
			}
			if err != nil {
				slog.Warn("remember the installed update", "err", err)
			}
		},
		RolledBack: func() {
			if err := devrelease.SaveDaemonSelection(home, before); err != nil {
				slog.Warn("forget the update that failed", "err", err)
			}
		},
	}).Run(ctx, exe)
	if errors.Is(err, cluster.ErrRestart) {
		cleanup()
		withdrawAddress(mgr)
		return reexecDaemon(exe)
	}
	return err
}

// withdrawAddress removes the record by which clients find the daemon behind this balancer.
func withdrawAddress(mgr *config.Manager) {
	if rec, err := mgr.ReadPID(); err == nil && rec.BalancerPID == os.Getpid() {
		mgr.ClearPID()
	}
}

// newerRelease returns the binary that auto-update or a rollout installed for home, when this one is an older release.
func newerRelease(home string) string {
	if _, ok := newerSelection(home); !ok {
		return ""
	}
	return devrelease.ActiveDaemonBinary(home)
}

// newerSelection returns the build selected for home when this binary is a release and an update or `kaji rollout` selected something newer.
func newerSelection(home string) (devrelease.DaemonTarget, bool) {
	if server.BuildChannel() != server.ChannelRelease {
		return devrelease.DaemonTarget{}, false
	}
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		return devrelease.DaemonTarget{}, false
	}
	next := sel.Current
	switch next.Repo {
	case backendrelease.Repository:
		return next, backendrelease.Newer(next.Version, server.Version)
	case rollout.Repo:
		return next, next.Version != server.Version && !backendrelease.Downgrade(server.Version, next.Version)
	}
	return devrelease.DaemonTarget{}, false
}

// memberProcess is a daemon started by the balancer.
type memberProcess struct {
	cmd *exec.Cmd
	// alive is the write end of the daemon's stdin. The daemon stops when it closes, so none outlives a balancer that was killed.
	alive io.Closer
}

func spawnMember(spec cluster.Spec, args []string) (cluster.Process, error) {
	args = append(append([]string(nil), args...), "--cluster-member", spec.Base, "--cluster-balancer", spec.Balancer)
	cmd := exec.Command(spec.Binary, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	ownGroup(cmd)
	alive, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &memberProcess{cmd: cmd, alive: alive}, nil
}

func (p *memberProcess) PID() int { return p.cmd.Process.Pid }

func (p *memberProcess) Wait() int {
	_ = p.cmd.Wait()
	return p.cmd.ProcessState.ExitCode()
}

func (p *memberProcess) Stop() { _ = p.alive.Close() }
func (p *memberProcess) Kill() { _ = p.cmd.Process.Kill() }

// lockWait bounds how long a daemon that takes over waits for the home's lock, which another start of kaji may hold for a moment.
const lockWait = 10 * time.Second

// RunDaemonMember runs a daemon behind a balancer. It takes over the home when the balancer says so and leaves once it has drained.
func RunDaemonMember(flags MemberFlags, publicAddr string, serviceManaged bool, webHandler http.Handler) error {
	// The balancer may be of a version that does not do this.
	prepareDaemonEnv()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := config.ResolveHomeDir(cmdutil.FlagHome)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		stop()
	}()
	// work ends as soon as the daemon starts to hand over.
	work, stopWork := context.WithCancel(ctx)
	defer stopWork()

	balancer := cluster.NewClient(flags.Balancer)
	intents := make(chan server.LifecycleIntent, 1)
	var updater *cluster.Updater
	start := func(ln net.Listener) (cluster.Daemon, error) {
		var d *server.Daemon
		// The daemon may answer clients before the updater is there.
		ready := make(chan struct{})
		opts := server.Options{
			HomeDir:        home,
			ServiceManaged: serviceManaged,
			WorkerBinary:   exe,
			WebUIHandler:   webHandler,
			Listener:       ln,
			PublicAddr:     publicAddr,
			BalancerPID:    os.Getppid(),
			AdoptScripts:   balancer.Scripts,
			WorkerLink:     cluster.WorkerLink(flags.Base),
			ClusterStatus: func() protocol.ClusterStatus {
				st, err := balancer.Status(work)
				if err != nil {
					slog.Warn("ask the balancer for its daemons", "err", err)
				}
				select {
				case <-ready:
					if updater != nil {
						up := updater.Status()
						st.Update = &up
					}
				default:
				}
				return st
			},
			ClusterAction: func(req protocol.ClusterActionRequest) error {
				if req.Action != protocol.ClusterUpdate {
					return balancer.Act(context.Background(), req)
				}
				<-ready
				if updater == nil {
					return errors.New("only official releases update themselves; use `kaji daemon swap` for a build of your own")
				}
				return updater.Check()
			},
			OnLifecycle: func(in server.LifecycleIntent) {
				select {
				case intents <- in:
				default:
				}
			},
		}
		for deadline := time.Now().Add(lockWait); ; time.Sleep(100 * time.Millisecond) {
			if d, err = server.Start(opts); err == nil {
				break
			}
			if !errors.Is(err, config.ErrDaemonRunning) || time.Now().After(deadline) {
				return nil, err
			}
		}
		fmt.Printf("Kaji daemon v%s listening on %s (serverId=%s)\n", server.Version, d.WSURL(), d.ServerID())
		if webHandler != nil {
			fmt.Printf("Web UI: http://%s/\n", d.Addr())
		}
		followDaemon(home, exe, serviceManaged)
		d.StartGC(work)
		if server.BuildChannel() == server.ChannelRelease {
			updater = newUpdater(home, balancer, d.AutoUpdateChanged)
			go updater.Run(work)
		}
		close(ready)
		return drainingDaemon{d, stopWork}, nil
	}
	left := make(chan error, 1)
	go func() {
		left <- cluster.NewMember(cluster.MemberOptions{Base: flags.Base, Version: server.Version, Ready: func() error { return rehearse(home) }, Start: start}).Run(ctx)
	}()
	select {
	case err := <-left:
		return err
	case in := <-intents:
		// The daemon closed itself before delivering the intent.
		stopWork()
		if in.Action == server.LifecycleRestart {
			fmt.Printf("Restarting Kaji daemon (%s)...\n", in.Reason)
			os.Exit(cluster.ExitRestart)
		}
		lctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := balancer.Leaving(lctx); err != nil {
			slog.Warn("tell the balancer that the daemon stops", "err", err)
		}
		fmt.Println("Kaji daemon shut down by request.")
		return nil
	}
}

// previousDaemon returns the version before active, when it is older and still selected as such.
func previousDaemon(home, active string) (devrelease.DaemonTarget, bool) {
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil || !backendrelease.Newer(active, sel.Previous.Version) {
		return devrelease.DaemonTarget{}, false
	}
	return sel.Previous, true
}

// rollBackTarget returns the version before active, checked and ready to run, and makes auto-update skip active until undo.
func rollBackTarget(home, active string) (target devrelease.DaemonTarget, undo func(), err error) {
	prev, ok := previousDaemon(home, active)
	if !ok {
		return target, nil, errors.New("there is no previous version to roll back to")
	}
	bin, _, err := devrelease.VerifyDaemonTarget(home, prev)
	if err != nil {
		return target, nil, fmt.Errorf("the previous version %s cannot be used: %w", prev.Version, err)
	}
	prev.ID, prev.Binary = "", bin
	undo, err = cluster.Skip(home, active, "it was rolled back")
	return prev, undo, err
}

// rehearse checks that this version can work with the config and the database of home, while another daemon uses them.
func rehearse(home string) error {
	if _, err := config.Open(home); err != nil {
		return err
	}
	return store.Rehearse(home)
}

// drainingDaemon stops the updater and the garbage collection when the daemon hands over.
type drainingDaemon struct {
	*server.Daemon
	stopWork func()
}

func (d drainingDaemon) Drain(wait time.Duration) protocol.DaemonPrepareRestartResponse {
	resp := d.Daemon.Drain(wait)
	if resp.Ready {
		d.stopWork()
	}
	return resp
}

func newUpdater(home string, balancer *cluster.Client, changed func(protocol.AutoUpdateStatus)) *cluster.Updater {
	return cluster.NewUpdater(&cluster.Updater{
		Home:    home,
		Version: server.Version,
		Config: func() protocol.AutoUpdateConfig {
			mgr, err := config.Open(home)
			if err != nil {
				// An unreadable config must not turn on what it may turn off.
				return protocol.AutoUpdateConfig{}
			}
			return mgr.Config().AutoUpdate
		},
		Latest: backendrelease.Latest,
		Fetch: func(ctx context.Context, version string) (devrelease.DaemonTarget, error) {
			return fetchRelease(ctx, home, version)
		},
		// Not the updater's context, which ends when this daemon hands over.
		Replace: func(_ context.Context, target devrelease.DaemonTarget) error {
			return balancer.Replace(context.Background(), protocol.ClusterUpdate, target)
		},
		Failed: func(version, reason string, rolledBack bool) {
			name, _ := os.Hostname()
			host := protocol.RolloutHost{Name: name, State: protocol.RolloutHostFailed, Version: server.Version, RolledBack: rolledBack}
			if err := rolloutlog.Append(home, protocol.HookRolloutHostFailed, protocol.HookRollout{Repository: backendrelease.Repository, Version: version, Host: &host, Error: reason}); err != nil {
				slog.Warn("record the failed update", "err", err)
			}
		},
		Changed: changed,
		Log:     slog.Default(),
	})
}

func compatible(a, b protocol.ProtocolRange) bool {
	_, ok := a.Common(b)
	return ok
}

// fetchRelease downloads the signed CLI of a release and runs it in an empty home of its own to see that it works on this machine.
func fetchRelease(ctx context.Context, home, version string) (devrelease.DaemonTarget, error) {
	var zero devrelease.DaemonTarget
	fetch := backendrelease.ForHost(home, version)
	if fetch == nil {
		return zero, fmt.Errorf("%s is not a release", version)
	}
	bin, err := fetch(ctx, sshtunnel.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	if err != nil {
		return zero, err
	}
	if err := os.Chmod(bin.Path, 0o700); err != nil {
		return zero, err
	}
	info, err := devrelease.ProbeBinary(ctx, bin.Path)
	if err != nil {
		return zero, fmt.Errorf("try out %s: %w", filepath.Base(bin.Path), err)
	}
	if info.Version != version {
		return zero, fmt.Errorf("the download is version %s, not %s", info.Version, version)
	}
	if ours, theirs := protocol.SupportedProtocols(), protocol.AnnouncedProtocols(info.MinProtocolVersion, info.ProtocolVersion); !compatible(ours, theirs) {
		return zero, fmt.Errorf("%s speaks protocol version %s and this daemon %s, so apps and tools that work now could no longer connect: it is not installed by itself, install it by hand together with them", version, theirs, ours)
	}
	return devrelease.DaemonTarget{Binary: bin.Path, SHA256: bin.SHA256, Version: version, Repo: backendrelease.Repository, Protocol: info.ProtocolVersion, MinProtocol: info.MinProtocolVersion}, nil
}
