//go:build !js && !ios && !android

package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/inetaf/tcpproxy"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/scripts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	standbyTimeout = 30 * time.Second
	// activateTimeout covers the copy and migration of a large database.
	activateTimeout = 90 * time.Second
	drainTimeout    = 60 * time.Second
	// readyTimeout covers the rehearsal on a copy of a large database.
	readyTimeout  = 90 * time.Second
	healthTimeout = 10 * time.Second
	// holdTimeout is how long a connection waits for a member while one takes over from another.
	holdTimeout = 2 * time.Minute
	stopTimeout = 20 * time.Second
	// endTimeout covers scripts that need a while to stop.
	endTimeout = 30 * time.Second
	// scriptsTimeout leaves the daemon that asks (see scripts.Manager.Adopt) time for the answer.
	scriptsTimeout = 3 * time.Second
	// trialPeriod is how long a new daemon counts as unproven: when it crashes within it, the previous one comes back.
	trialPeriod = 10 * time.Minute
	// maxCrashes is how many times within crashPeriod a crashed daemon is started again. After that the balancer ends too, for the service manager to deal with.
	maxCrashes  = 5
	crashPeriod = 10 * time.Minute
	// maxSocketPath keeps socket paths within the limit of the platform with the shortest one (104 bytes on macOS).
	maxSocketPath = 92
)

// ErrRestart is returned by Run when the balancer itself has to start again, because the daemon's configured address changed.
var ErrRestart = errors.New("the daemon restarts on another address")

// Process is a member's process.
type Process interface {
	PID() int
	// Wait returns the exit code, which is negative for a process ended by a signal.
	Wait() int
	// Stop asks the process to end, and Kill ends it.
	Stop()
	Kill()
}

// Spec says how to start a member.
type Spec struct {
	Binary string
	// Base is the path of the member's sockets without their extension, and Balancer the balancer's control socket.
	Base, Balancer string
}

// Options configures a Balancer.
type Options struct {
	// Listener is the daemon's public address.
	Listener net.Listener
	// Dir is a private directory for the sockets.
	Dir   string
	Spawn func(Spec) (Process, error)
	// Moved reports whether the daemon is configured to listen elsewhere by now; it is asked when a member restarts.
	Moved func() bool
	// Newer reports whether offered is a later version than active. An update to one that is not is refused.
	Newer func(offered, active string) bool
	// Previous names the version a rollback from active goes to, or "". RollBack returns it ready to run and makes auto-update skip active until undo.
	Previous func(active string) string
	RollBack func(active string) (target devrelease.DaemonTarget, undo func(), err error)
	// Replaced hears that another version took over, and RolledBack that it crashed soon after and the previous daemon is back.
	Replaced   func(from, to devrelease.DaemonTarget)
	RolledBack func()
	Log        *slog.Logger
}

type member struct {
	proc    Process
	client  *Client
	binary  string
	base    string
	version string
	state   string // guarded by Balancer.mu
	code    int    // valid once exited is closed
	workers *workerRoutes
	// scripts are those the member reported last; guarded by Balancer.mu.
	scripts []scripts.Snapshot
	exited  chan struct{}
	started time.Time
}

var proxyProtoHeader = []byte("PROXY TCP4 127.0.0.1 127.0.0.1 1 1\r\n")

// Balancer holds the public address of a daemon and decides which member gets what: it passes connections of clients on to the active one, connects that one with the workers, and replaces members.
type Balancer struct {
	opts Options
	pid  int
	// change is held while a member starts or takes over.
	change sync.Mutex

	mu      sync.Mutex
	next    int
	members []*member
	active  *member
	// changed is closed and replaced when active changes.
	changed  chan struct{}
	stopping bool
	// rollout is the last replacement.
	rollout *protocol.ClusterRollout
	// trial is the binary that took over last and the one it replaced, until the time it counts as proven.
	trial struct {
		binary, previous string
		until            time.Time
	}
	// crashes are the times of the crashes within the last crashPeriod after which the same daemon was started again. Guarded by change.
	crashes []time.Time
	// ready is the binary that passed its readiness check last, so one that waits for a busy daemon does not repeat it every time. Guarded by change.
	ready string
	// lost delivers an active member that ended.
	lost  chan *member
	fatal chan error
	proxy tcpproxy.Proxy
}

// SocketDir returns the directory for the sockets of home: one inside it, or a short temporary one when that path is too long for a socket. cleanup removes the temporary one.
func SocketDir(home string) (dir string, cleanup func(), err error) {
	dir = filepath.Join(home, "cluster")
	if len(filepath.Join(dir, "4194304-9999.sock")) > maxSocketPath {
		if dir, err = os.MkdirTemp("/tmp", "kaji-cluster-"); err != nil {
			return "", nil, err
		}
		return dir, func() { _ = os.RemoveAll(dir) }, nil
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	// Whoever can reach a control socket can replace the daemon.
	if err = os.Chmod(dir, 0o700); err != nil {
		return "", nil, err
	}
	// Sockets of a balancer that was killed.
	for _, pattern := range []string{"*.sock", "*.ctl", "*.wrk"} {
		stale, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, path := range stale {
			_ = os.Remove(path)
		}
	}
	return dir, func() {}, nil
}

func New(opts Options) *Balancer {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	return &Balancer{opts: opts, pid: os.Getpid(), changed: make(chan struct{}), lost: make(chan *member, 1), fatal: make(chan error, 1)}
}

func (b *Balancer) controlBase() string {
	return filepath.Join(b.opts.Dir, strconv.Itoa(b.pid)+"-balancer")
}

// Run starts binary as the first member and serves until ctx ends, the daemon is shut down or it cannot be kept running. No member runs any more when it returns.
func (b *Balancer) Run(ctx context.Context, binary string) error {
	defer b.stopAll()
	control, err := net.Listen("unix", ControlSocket(b.controlBase()))
	if err != nil {
		_ = b.opts.Listener.Close()
		return err
	}
	srv := &http.Server{Handler: b.handler(), ReadHeaderTimeout: 5 * time.Second}
	defer srv.Close()
	go func() { _ = srv.Serve(control) }()

	b.proxy.ListenFunc = func(string, string) (net.Listener, error) { return b.opts.Listener, nil }
	b.proxy.AddRoute(b.opts.Listener.Addr().String(), &tcpproxy.DialProxy{
		DialTimeout:          holdTimeout,
		DialContext:          b.dial,
		ProxyProtocolVersion: 1,
		OnDialError: func(src net.Conn, err error) {
			b.opts.Log.Warn("no daemon took a connection", "err", err)
			_ = src.Close()
		},
	})
	if err := b.proxy.Start(); err != nil {
		return err
	}
	defer b.proxy.Close()

	b.change.Lock()
	err = b.launch(ctx, binary)
	b.change.Unlock()
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-b.fatal:
			if b.left() {
				return nil
			}
			return err
		case m := <-b.lost:
			if m.code == 0 || b.left() {
				// The daemon was shut down.
				return nil
			}
			if err := b.goOn(ctx, m); err != nil {
				return err
			}
		}
	}
}

// left reports whether the daemon is stopping for good.
func (b *Balancer) left() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stopping
}

// goOn restores service after the active member ended by itself.
func (b *Balancer) goOn(ctx context.Context, m *member) error {
	b.change.Lock()
	defer b.change.Unlock()
	b.mu.Lock()
	replaced := b.active != nil
	b.mu.Unlock()
	if replaced {
		// It ended while another member was already taking over.
		return nil
	}
	if m.code == ExitRestart {
		if b.opts.Moved != nil && b.opts.Moved() {
			return ErrRestart
		}
		return b.launch(ctx, m.binary)
	}
	crash := fmt.Errorf("the daemon (pid %d, %s) ended unexpectedly with code %d", m.proc.PID(), m.version, m.code)
	b.mu.Lock()
	previous := ""
	if m.binary == b.trial.binary && time.Now().Before(b.trial.until) {
		previous = b.trial.previous
	}
	b.trial.binary = ""
	b.mu.Unlock()
	if previous == "" {
		// Nothing else may be there to start it again, and the turns and terminals in the workers wait for a daemon.
		now := time.Now()
		b.crashes = slices.DeleteFunc(b.crashes, func(at time.Time) bool { return now.Sub(at) > crashPeriod })
		if len(b.crashes) >= maxCrashes {
			return crash
		}
		b.crashes = append(b.crashes, now)
		b.opts.Log.Error("the daemon crashed; starting it again", "err", crash)
		return b.launch(ctx, m.binary)
	}
	b.opts.Log.Error("the new daemon crashed; going back to the previous one", "err", crash, "binary", previous)
	if b.opts.RolledBack != nil {
		b.opts.RolledBack()
	}
	b.finishRollout(protocol.RolloutFailed, crash.Error())
	return b.launch(ctx, previous)
}

func (b *Balancer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathStatus, func(w http.ResponseWriter, _ *http.Request) { reply(w, b.Status(), nil) })
	mux.HandleFunc("POST "+pathLeaving, func(w http.ResponseWriter, _ *http.Request) {
		b.mu.Lock()
		b.stopping = true
		b.mu.Unlock()
		reply(w, struct{}{}, b.proxy.Close())
	})
	mux.HandleFunc("POST "+pathReplace, func(w http.ResponseWriter, r *http.Request) {
		var req replaceRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		if err == nil {
			// Not the request's context: the daemon that asks closes on the way.
			err = b.Replace(context.Background(), req.Action, req.Target)
		}
		reply(w, struct{}{}, err)
	})
	mux.HandleFunc("POST "+pathAction, func(w http.ResponseWriter, r *http.Request) {
		var req protocol.ClusterActionRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		if err == nil {
			err = b.Act(req)
		}
		reply(w, struct{}{}, err)
	})
	mux.HandleFunc("GET "+pathScripts, func(w http.ResponseWriter, r *http.Request) {
		list, err := b.drainingScripts(r.Context())
		reply(w, list, err)
	})
	return mux
}

// Status lists the members, oldest first.
func (b *Balancer) Status() protocol.ClusterStatus {
	type drainingRef struct {
		index int
		m     *member
	}
	b.mu.Lock()
	st := protocol.ClusterStatus{BalancerPID: b.pid, Members: make([]protocol.ClusterMember, len(b.members))}
	if b.rollout != nil {
		r := *b.rollout
		st.Rollout = &r
	}
	var draining []drainingRef
	for i, m := range b.members {
		st.Members[i] = protocol.ClusterMember{PID: m.proc.PID(), Version: m.version, State: m.state, StartedAt: m.started, Workers: m.workers.count()}
		if m.state == StateDraining {
			draining = append(draining, drainingRef{index: i, m: m})
		}
	}
	active := b.active
	b.mu.Unlock()
	if active != nil && b.opts.Previous != nil {
		st.Previous = b.opts.Previous(active.version)
	}
	// The active daemon counts its sessions, terminals and scripts (see server.Options.ClusterStatus).
	switch len(draining) {
	case 0:
	case 1:
		var ms memberStatus
		if draining[0].m.client.do(context.Background(), time.Second, http.MethodGet, pathStatus, nil, &ms) == nil {
			st.Members[draining[0].index].Scripts = ms.Scripts
		}
	default:
		var wg sync.WaitGroup
		for _, d := range draining {
			wg.Go(func() {
				var ms memberStatus
				if d.m.client.do(context.Background(), time.Second, http.MethodGet, pathStatus, nil, &ms) == nil {
					st.Members[d.index].Scripts = ms.Scripts
				}
			})
		}
		wg.Wait()
	}
	return st
}

// drainingScripts returns the scripts of the draining members, oldest member first, for the active one, which shows and controls them. One that does not answer is taken at its last word until it ends.
func (b *Balancer) drainingScripts(ctx context.Context) ([]scripts.Snapshot, error) {
	b.mu.Lock()
	var draining []*member
	for _, m := range b.members {
		if m.state == StateDraining {
			draining = append(draining, m)
		}
	}
	b.mu.Unlock()
	if len(draining) == 0 {
		return nil, nil
	}
	fetchOne := func(m *member) ([]scripts.Snapshot, error) {
		err := b.askScripts(ctx, m)
		b.mu.Lock()
		defer b.mu.Unlock()
		select {
		case <-m.exited:
			if err != nil {
				return nil, nil
			}
		default:
			if m.scripts == nil {
				return nil, err
			}
		}
		return m.scripts, nil
	}
	if len(draining) == 1 {
		return fetchOne(draining[0])
	}
	lists, errs := make([][]scripts.Snapshot, len(draining)), make([]error, len(draining))
	var wg sync.WaitGroup
	for i, m := range draining {
		wg.Go(func() {
			lists[i], errs[i] = fetchOne(m)
		})
	}
	wg.Wait()
	return slices.Concat(lists...), errors.Join(errs...)
}

// askScripts keeps the scripts m reports as its last word.
func (b *Balancer) askScripts(ctx context.Context, m *member) error {
	var list []scripts.Snapshot
	if err := m.client.do(ctx, scriptsTimeout, http.MethodGet, pathScripts, nil, &list); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m.scripts = list
	return nil
}

// Act starts an action on the members and returns once it is accepted; the rollout in Status has its outcome. Updates come from the daemon, which looks for releases and offers them with Replace.
func (b *Balancer) Act(req protocol.ClusterActionRequest) error {
	if req.Action == protocol.ClusterDrain {
		b.mu.Lock()
		var target *member
		draining := false
		for _, m := range b.members {
			if m.proc.PID() == req.PID {
				target, draining = m, m.state == StateDraining
			}
		}
		b.mu.Unlock()
		switch {
		case target == nil:
			return fmt.Errorf("no daemon with PID %d", req.PID)
		case draining:
			return target.client.do(context.Background(), endTimeout, http.MethodPost, pathEnd, nil, nil)
		}
	}
	if !b.change.TryLock() {
		return &BusyError{Reasons: []string{"another replacement"}}
	}
	target, undo, err := b.choose(req)
	if err != nil {
		b.change.Unlock()
		return err
	}
	go func() {
		defer b.change.Unlock()
		if err := b.roll(context.Background(), req.Action, target); err != nil {
			undo()
			b.opts.Log.Warn("replace the daemon", "action", req.Action, "err", err)
		}
	}()
	return nil
}

// choose picks the daemon that takes over for an action. undo takes back what the choice changed.
func (b *Balancer) choose(req protocol.ClusterActionRequest) (target devrelease.DaemonTarget, undo func(), err error) {
	b.mu.Lock()
	active := b.active
	b.mu.Unlock()
	switch {
	case active == nil:
		return target, nil, errors.New("no daemon is active")
	case req.Action == protocol.ClusterDrain && active.proc.PID() == req.PID:
		return devrelease.DaemonTarget{Binary: active.binary, Version: active.version}, func() {}, nil
	case req.Action == protocol.ClusterDrain:
		return target, nil, fmt.Errorf("the daemon with PID %d is not active", req.PID)
	case req.Action == protocol.ClusterRollBack && b.opts.RollBack != nil:
		return b.opts.RollBack(active.version)
	}
	return target, nil, fmt.Errorf("unknown cluster action %q", req.Action)
}

func (b *Balancer) startRollout(action, from, to string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollout = &protocol.ClusterRollout{Action: action, From: from, To: to, State: protocol.RolloutRunning, StartedAt: time.Now().UTC()}
}

func (b *Balancer) finishRollout(state, reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rollout != nil {
		now := time.Now().UTC()
		b.rollout.State, b.rollout.Error, b.rollout.FinishedAt = state, reason, &now
	}
}

// dial connects a client to the active member, waiting for one while a member takes over or restarts.
func (b *Balancer) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	var d net.Dialer
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		b.mu.Lock()
		m, changed := b.active, b.changed
		// A daemon that is asked to hand over gets no more connections: it could close before it answers them.
		open := m != nil && m.state == StateActive
		b.mu.Unlock()
		if open {
			if c, err := d.DialContext(ctx, "unix", PublicSocket(m.base)); err == nil {
				return c, nil
			}
		}
		if timer == nil {
			timer = time.NewTimer(100 * time.Millisecond)
		} else {
			timer.Reset(100 * time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		case <-timer.C:
		}
	}
}

// start starts binary as a member that stands by.
func (b *Balancer) start(ctx context.Context, binary string) (*member, error) {
	b.mu.Lock()
	if b.stopping {
		b.mu.Unlock()
		return nil, errors.New("the daemon is stopping")
	}
	b.next++
	spec := Spec{Binary: binary, Base: filepath.Join(b.opts.Dir, fmt.Sprintf("%d-%d", b.pid, b.next)), Balancer: ControlSocket(b.controlBase())}
	workers, err := newWorkerRoutes(spec.Base)
	if err != nil {
		b.mu.Unlock()
		return nil, err
	}
	proc, err := b.opts.Spawn(spec)
	if err != nil {
		b.mu.Unlock()
		workers.close()
		return nil, err
	}
	m := &member{workers: workers, proc: proc, client: NewClient(ControlSocket(spec.Base)), binary: binary, base: spec.Base, state: StateStandby, started: time.Now().UTC(), exited: make(chan struct{})}
	b.members = append(b.members, m)
	b.mu.Unlock()
	go b.wait(m)

	deadline := time.Now().Add(standbyTimeout)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var st memberStatus
		err := m.client.do(ctx, time.Second, http.MethodGet, pathStatus, nil, &st)
		if err == nil {
			b.mu.Lock()
			m.version = st.Version
			b.mu.Unlock()
			return m, nil
		}
		select {
		case <-m.exited:
			return nil, fmt.Errorf("the daemon ended while starting with code %d", m.code)
		case <-ctx.Done():
			b.end(m)
			return nil, ctx.Err()
		case <-tick.C:
		}
		if time.Now().After(deadline) {
			b.end(m)
			return nil, fmt.Errorf("the daemon did not answer within %s: %w", standbyTimeout, err)
		}
	}
}

// wait notices the end of a member.
func (b *Balancer) wait(m *member) {
	m.code = m.proc.Wait()
	m.workers.close()
	// A process that was killed leaves its sockets.
	_ = os.Remove(PublicSocket(m.base))
	_ = os.Remove(ControlSocket(m.base))
	b.mu.Lock()
	defer b.mu.Unlock()
	close(m.exited)
	for i, other := range b.members {
		if other == m {
			b.members = append(b.members[:i:i], b.members[i+1:]...)
			break
		}
	}
	if m.state == StateDraining {
		b.opts.Log.Info("a drained daemon left", "pid", m.proc.PID(), "version", m.version)
	}
	b.lostLocked(m)
}

// lostLocked reports m when it is the active member and ended.
func (b *Balancer) lostLocked(m *member) {
	select {
	case <-m.exited:
	default:
		return
	}
	if b.active == m && m.state == StateActive {
		b.setActiveLocked(nil)
		b.lost <- m
	}
}

func (b *Balancer) setActiveLocked(m *member) {
	b.active = m
	close(b.changed)
	b.changed = make(chan struct{})
}

// end stops a member that is not needed and waits until it is gone.
func (b *Balancer) end(m *member) {
	m.proc.Stop()
	timer := time.NewTimer(stopTimeout)
	defer timer.Stop()
	select {
	case <-m.exited:
		return
	case <-timer.C:
	}
	b.opts.Log.Warn("a daemon did not stop and is killed", "pid", m.proc.PID())
	m.proc.Kill()
	<-m.exited
}

// activate lets a member on standby open the home, where it takes up the workers, and checks that it answers the way clients reach it.
func (b *Balancer) activate(ctx context.Context, m *member) error {
	m.workers.allow(true)
	if err := m.client.do(ctx, activateTimeout, http.MethodPost, pathActivate, nil, nil); err != nil {
		return err
	}
	if err := b.healthy(ctx, m); err != nil {
		return fmt.Errorf("the daemon started but is not healthy: %w", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m.state = StateActive
	b.setActiveLocked(m)
	b.lostLocked(m)
	return nil
}

// healthy asks m for /health through its public socket, as a connection the balancer passes on.
func (b *Balancer) healthy(ctx context.Context, m *member) error {
	client := &http.Client{Timeout: healthTimeout, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			c, err := d.DialContext(ctx, "unix", PublicSocket(m.base))
			if err != nil {
				return nil, err
			}
			if _, err := c.Write(proxyProtoHeader); err != nil {
				_ = c.Close()
				return nil, err
			}
			return c, nil
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/health", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var body struct{ Status, Version string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || body.Status != "ok" || body.Version != m.version {
		return fmt.Errorf("/health answered %s, status %q, version %q", resp.Status, body.Status, body.Version)
	}
	return nil
}

// launch starts binary and makes it the active member. The home must be free, and the caller holds b.change.
func (b *Balancer) launch(ctx context.Context, binary string) error {
	m, err := b.start(ctx, binary)
	if err != nil {
		return err
	}
	if err := b.activate(ctx, m); err != nil {
		b.end(m)
		return err
	}
	return nil
}

// Replace lets target take over from the active member. The new daemon first starts beside the old one and proves that it is ready. Then the old one hands over the home, unless it is busy (*BusyError), and connections that arrive meanwhile wait. When the new daemon does not come up, the old version starts again and the error says why.
func (b *Balancer) Replace(ctx context.Context, action string, target devrelease.DaemonTarget) error {
	if !b.change.TryLock() {
		return &BusyError{Reasons: []string{"another replacement"}}
	}
	defer b.change.Unlock()
	return b.roll(ctx, action, target)
}

// roll is Replace for a caller that holds b.change.
func (b *Balancer) roll(ctx context.Context, action string, target devrelease.DaemonTarget) error {
	b.mu.Lock()
	old := b.active
	b.mu.Unlock()
	if old == nil {
		return errors.New("no daemon is active")
	}
	b.startRollout(action, old.version, target.Version)
	err := b.replace(ctx, action, old, target)
	var busy *BusyError
	switch {
	case err == nil:
		b.finishRollout(protocol.RolloutDone, "")
	case errors.As(err, &busy) && (action == protocol.ClusterUpdate || action == protocol.ClusterDeploy):
		// The updater or the rollout tries again.
		b.finishRollout(protocol.RolloutWaiting, err.Error())
	default:
		b.finishRollout(protocol.RolloutFailed, err.Error())
	}
	return err
}

func (b *Balancer) replace(ctx context.Context, action string, old *member, target devrelease.DaemonTarget) error {
	log := b.opts.Log.With("action", action, "from", old.version, "to", target.Version)
	next, err := b.start(ctx, target.Binary)
	if err != nil {
		return err
	}
	if target.Version != "" && next.version != target.Version {
		b.end(next)
		return fmt.Errorf("%s is version %s, not %s", target.Binary, next.version, target.Version)
	}
	if action == protocol.ClusterUpdate && b.opts.Newer != nil && !b.opts.Newer(next.version, old.version) {
		b.end(next)
		return fmt.Errorf("%s is not newer than %s, which is active", next.version, old.version)
	}
	if b.ready != target.Binary {
		if err := next.client.do(ctx, readyTimeout, http.MethodPost, pathReady, nil, nil); err != nil {
			b.end(next)
			return fmt.Errorf("the daemon %s is not ready to take over: %w", next.version, err)
		}
		b.ready = target.Binary
	}
	setOld := func(state string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		old.state = state
		b.lostLocked(old)
	}
	// A member without scripts leaves as soon as it has drained and answers no more a while before it is gone. Without a word of it the next daemon would learn of no scripts at all, not even of those the other draining members run.
	if err := b.askScripts(ctx, old); err != nil {
		log.Warn("the old daemon did not tell its scripts", "err", err)
	}
	// Its end is part of the plan from here on.
	setOld(StateDraining)
	if err := old.client.do(ctx, drainTimeout, http.MethodPost, pathDrain, nil, nil); err != nil {
		var busy *BusyError
		var st memberStatus
		if errors.As(err, &busy) || old.client.do(ctx, 5*time.Second, http.MethodGet, pathStatus, nil, &st) == nil && st.State == StateActive {
			setOld(StateActive)
			b.end(next)
			return err
		}
		log.Warn("the old daemon did not finish handing over and is stopped", "err", err)
		b.end(old)
	}
	// From here on no worker can have two daemons.
	old.workers.allow(false)
	b.mu.Lock()
	b.setActiveLocked(nil)
	leaving := b.stopping
	b.mu.Unlock()
	if leaving {
		b.end(next)
		return errors.New("the daemon is stopping")
	}
	b.ready = ""
	log.Info("the old daemon handed over; the new one takes its place")
	if err := b.activate(ctx, next); err != nil {
		b.end(next)
		log.Error("the new daemon did not come up; going back to the previous one", "err", err)
		if back := b.launch(ctx, old.binary); back != nil {
			back = fmt.Errorf("the daemon %s did not come up (%w), nor did %s again: %w", target.Version, err, old.version, back)
			b.fatal <- back
			return back
		}
		return fmt.Errorf("the daemon did not come up and %s is back: %w", old.version, err)
	}
	// A new process of the same binary changes neither what is installed nor what to go back to.
	if target.Binary != old.binary {
		b.mu.Lock()
		b.trial.binary, b.trial.previous, b.trial.until = target.Binary, old.binary, time.Now().Add(trialPeriod)
		b.mu.Unlock()
		if b.opts.Replaced != nil {
			b.opts.Replaced(devrelease.DaemonTarget{Binary: old.binary, Version: old.version}, target)
		}
	}
	log.Info("the new daemon is active")
	return nil
}

// stopAll ends every member.
func (b *Balancer) stopAll() {
	b.mu.Lock()
	b.stopping = true
	members := append([]*member(nil), b.members...)
	b.mu.Unlock()
	var wg sync.WaitGroup
	for _, m := range members {
		wg.Go(func() { b.end(m) })
	}
	wg.Wait()
}
