//go:build !js

package agentworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
)

const (
	// attachTimeout is generous: giving up on a live worker loses its turn.
	attachTimeout = 30 * time.Second
	startTimeout  = 20 * time.Second
	callTimeout   = 30 * time.Second
	exitTimeout   = 5 * time.Second
	// maxSocketPath keeps socket paths within the limit of the platform with the shortest one (104 bytes on macOS).
	maxSocketPath = 92
)

// HostOptions configures a Host.
type HostOptions struct {
	// Command starts a worker: the kaji executable and the arguments before the worker's own flags.
	Command []string
	// Dir holds the workers' sockets, metadata and logs.
	Dir string
	// Version is the Kaji version; it identifies the build together with the executable.
	Version string
	// AttachTimeout overrides how long Restore waits for a worker to answer; zero keeps the default.
	AttachTimeout time.Duration
	// Link connects to the workers.
	Link workerlink.Dialer
}

// Host starts, tracks and reattaches the workers of one daemon. It implements providers.SessionHost.
type Host struct {
	opts  HostOptions
	build string
	// generation counts how often the environment of new workers changed (see Outdate).
	generation atomic.Int64

	mu       sync.Mutex
	clients  map[string]*client
	starting map[string]*sync.Mutex
	detached bool
	// onHeld hears that a worker took a turn.
	onHeld func()
	// onChange hears that the status of an agent's worker changed (see OnChange).
	onChange func(sessionID string)
}

var _ providers.SessionHost = (*Host)(nil)

// NewHost returns a host, or an error where detached workers are not available.
func NewHost(opts HostOptions) (*Host, error) {
	if !detachSupported {
		return nil, errors.New("detached agent workers are not supported on this platform")
	}
	if len(opts.Command) == 0 {
		return nil, errors.New("no kaji executable to run agent workers with")
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	// Whoever can reach a worker's socket can run commands as this user.
	if err := os.Chmod(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	if opts.AttachTimeout <= 0 {
		opts.AttachTimeout = attachTimeout
	}
	return &Host{opts: opts, build: buildID(opts.Version, opts.Command[0]), clients: make(map[string]*client), starting: make(map[string]*sync.Mutex)}, nil
}

// buildID tells two builds apart, including development builds that carry the same version.
func buildID(version, exe string) string {
	info, err := os.Stat(exe)
	if err != nil {
		return version
	}
	return fmt.Sprintf("%s+%x.%x", version, info.ModTime().UnixNano(), info.Size())
}

// Restore reattaches the workers a previous daemon left running. Call it before the session manager loads its sessions.
func (h *Host) Restore() {
	entries, err := os.ReadDir(h.opts.Dir)
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(h.opts.Dir, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var meta workerMeta
		if json.Unmarshal(b, &meta) != nil || meta.SessionID == "" || meta.SocketPath == "" {
			_ = os.Remove(path)
			continue
		}
		wg.Go(func() {
			c, err := h.reattach(meta)
			if err != nil && h.opts.Link.Down() {
				log.Printf("agent %s: its worker (pid %d) is left to the next daemon: %v", meta.SessionID, meta.PID, err)
				return
			}
			if err != nil {
				if noAnswer(err) && endWorker(meta) {
					log.Printf("session %s: ended its worker (pid %d), which did not answer: %v", meta.SessionID, meta.PID, err)
				} else {
					log.Printf("session %s: its worker (pid %d) did not survive: %v", meta.SessionID, meta.PID, err)
				}
				removeFiles(meta.SocketPath, path)
				return
			}
			h.mu.Lock()
			h.clients[meta.SessionID] = c
			h.mu.Unlock()
		})
	}
	wg.Wait()
}

// reattach connects to a worker a previous daemon left running. On an overloaded machine it may take a while to accept, so timeouts are tried again until AttachTimeout is over.
func (h *Host) reattach(meta workerMeta) (*client, error) {
	deadline := time.Now().Add(h.opts.AttachTimeout)
	for {
		c, err := h.dial(meta.SessionID, meta.SocketPath)
		if err == nil || !noAnswer(err) || time.Now().After(deadline) {
			return c, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// noAnswer reports a worker that neither answered nor is known to be gone.
func noAnswer(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// endWorker ends a worker the daemon cannot reach and reports whether it was still running. Left alone it would go on changing files with nobody to see it or stop it.
func endWorker(meta workerMeta) bool {
	p, err := process.NewProcess(int32(meta.PID))
	if err != nil {
		return false
	}
	// The PID may belong to another process by now; a worker names its own socket on its command line.
	running := func() bool {
		args, err := p.CmdlineSlice()
		return err == nil && slices.Contains(args, meta.SocketPath)
	}
	if !running() {
		return false
	}
	_ = p.Terminate()
	for deadline := time.Now().Add(exitTimeout); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !running() {
			return true
		}
	}
	killGroup(meta.PID)
	return true
}

// Detach lets go of every worker without ending its work; running RunTurn calls return providers.ErrTurnDetached. Call it when the daemon closes.
func (h *Host) Detach() {
	h.mu.Lock()
	h.detached = true
	clients := make([]*client, 0, len(h.clients))
	for _, c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()
	for _, c := range clients {
		c.detach()
	}
}

func (h *Host) client(sessionID string) *client {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clients[sessionID]
}

func (h *Host) forget(c *client) {
	h.mu.Lock()
	if h.clients[c.sessionID] == c {
		delete(h.clients, c.sessionID)
	}
	h.mu.Unlock()
	h.changed(c.sessionID)
}

// acquire returns the agent's worker, starting one when there is none. An idle worker of another build is replaced; one that still has work keeps it.
func (h *Host) acquire(ctx context.Context, sessionID string) (*client, error) {
	h.mu.Lock()
	lock := h.starting[sessionID]
	if lock == nil {
		lock = &sync.Mutex{}
		h.starting[sessionID] = lock
	}
	h.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()

	if c := h.client(sessionID); c != nil {
		if c.state.Build == h.build && c.generation == h.generation.Load() || c.busy() {
			return c, nil
		}
		c.exit()
	}
	h.mu.Lock()
	detached := h.detached
	h.mu.Unlock()
	if detached {
		return nil, errors.New("the daemon is closing")
	}
	generation := h.generation.Load()
	c, err := h.spawn(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	c.generation = generation
	h.mu.Lock()
	h.clients[sessionID] = c
	detached = h.detached
	h.mu.Unlock()
	if detached {
		c.detach()
	}
	h.changed(sessionID)
	return c, nil
}

// Outdate has every worker replaced before its next work, once it is idle: a worker, and the agent it holds, keep the environment they started with.
func (h *Host) Outdate() { h.generation.Add(1) }

func (h *Host) spawn(ctx context.Context, sessionID string) (*client, error) {
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, sessionID)
	// Each worker has files of its own: the previous one may still be removing its files while this one starts.
	instance := name + "-" + uuid.NewString()[:8]
	socket := filepath.Join(h.opts.Dir, instance+".sock")
	if len(socket) > maxSocketPath {
		dir, err := os.MkdirTemp("/tmp", "kaji-agent-")
		if err != nil {
			return nil, err
		}
		socket = filepath.Join(dir, "s")
	}
	meta := filepath.Join(h.opts.Dir, instance+".json")
	logPath := filepath.Join(h.opts.Dir, name+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	args := append(append([]string(nil), h.opts.Command[1:]...), "--session", sessionID, "--socket", socket, "--meta", meta, "--build", h.build)
	cmd := lowPriority(h.opts.Command[0], args)
	cmd.Dir = h.opts.Dir
	cmd.Stdout, cmd.Stderr = logFile, logFile
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start agent worker: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	// The worker writes its metadata once it listens.
	for {
		if _, err := os.Stat(meta); err == nil {
			if c, err := h.dial(sessionID, socket); err == nil {
				return c, nil
			}
		}
		select {
		case err := <-exited:
			out, _ := os.ReadFile(logPath)
			return nil, fmt.Errorf("agent worker exited while starting (%v): %s", err, strings.TrimSpace(string(out)))
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			removeFiles(socket, meta)
			return nil, fmt.Errorf("agent worker did not start: %w", ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// removeFiles removes a worker's socket and metadata, and the directory of a socket that did not fit next to the metadata.
func removeFiles(socket, meta string) {
	_ = os.Remove(meta)
	_ = os.Remove(socket)
	if dir := filepath.Dir(socket); dir != filepath.Dir(meta) {
		_ = os.Remove(dir)
	}
}

func (h *Host) dial(sessionID, socket string) (*client, error) {
	conn, err := h.opts.Link.Dial(socket)
	if err != nil {
		return nil, err
	}
	c := newClient(h, sessionID, conn)
	ctx, cancel := context.WithTimeout(context.Background(), h.opts.AttachTimeout)
	defer cancel()
	raw, err := c.conn.Call(ctx, methodAttach, struct{}{})
	if err == nil {
		c.state, err = decode[attachState](raw)
	}
	if err == nil && (c.state.Wire != wireVersion) {
		_, _ = c.conn.Call(ctx, methodExit, struct{}{})
		err = fmt.Errorf("it speaks version %d of the worker protocol", c.state.Wire)
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	c.begin()
	return c, nil
}

// LiveTurns implements providers.SessionHost.
func (h *Host) LiveTurns(sessionID string) ([]providers.LiveTurn, bool) {
	c := h.client(sessionID)
	if c == nil {
		return nil, false
	}
	turns := make([]providers.LiveTurn, 0, len(c.state.Turns))
	for _, t := range c.state.Turns {
		turns = append(turns, providers.LiveTurn{ID: t.ID, Autonomous: t.Autonomous})
	}
	return turns, true
}

// HoldsTurn implements providers.SessionHost.
func (h *Host) HoldsTurn(sessionID, turnID string) bool {
	c := h.client(sessionID)
	return c != nil && c.holds(turnID)
}

// Count is how many workers are attached.
func (h *Host) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// OnTurnHeld sets the callback that hears each turn a worker took, from when on HoldsTurn reports it.
func (h *Host) OnTurnHeld(fn func()) {
	h.mu.Lock()
	h.onHeld = fn
	h.mu.Unlock()
}

// ResumeSession implements providers.SessionHost.
func (h *Host) ResumeSession(req providers.TurnRequest, drained func()) {
	c := h.client(req.SessionID)
	if c == nil {
		drained()
		return
	}
	c.resume(req, drained)
}

// ResumeTurn implements providers.SessionHost.
func (h *Host) ResumeTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	c := h.client(req.SessionID)
	if c == nil {
		return providers.TurnResult{}, errWorkerGone
	}
	profile := ""
	for _, t := range c.state.Turns {
		if t.ID == req.TurnID {
			profile = t.ProfileID
		}
	}
	turn := c.registerResumed(ctx, req, sink)
	c.hold(turn)
	res, err := c.wait(ctx, turn)
	if res.Persistence != nil && profile != "" {
		// A turn started through its profile reports the profile as the session's provider.
		res.Persistence.Provider = profile
	}
	return res, err
}

// DiscardTurn implements providers.SessionHost.
func (h *Host) DiscardTurn(sessionID, turnID string) {
	if c := h.client(sessionID); c != nil {
		c.discard(turnID)
	}
}

// Prune implements providers.SessionHost.
func (h *Host) Prune(keep func(sessionID string) bool) {
	h.mu.Lock()
	var drop []*client
	for id, c := range h.clients {
		if !keep(id) {
			drop = append(drop, c)
		}
	}
	h.mu.Unlock()
	for _, c := range drop {
		c.exit()
	}
}

// Wrap implements providers.SessionHost.
func (h *Host) Wrap(p providers.Provider, adapter providers.Adapter) providers.Provider {
	return &hosted{Provider: p, host: h, adapter: adapter}
}

// hosted is a provider with its interactive sessions running in workers. Turns without a caller that can take them up again, such as title generation, stay in the daemon.
type hosted struct {
	providers.Provider
	host    *Host
	adapter providers.Adapter
}

func (p *hosted) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, ran, err := p.run(ctx, startParams{Adapter: p.adapter, Request: requestToWire(req)}, req, sink)
	if !ran {
		return p.Provider.RunTurn(ctx, req, sink)
	}
	return res, err
}

// Compact implements providers.Compactor.
func (p *hosted) Compact(ctx context.Context, req providers.CompactRequest, sink providers.EventSink) (providers.TurnResult, error) {
	compactor, ok := p.Provider.(providers.Compactor)
	if !ok {
		return providers.TurnResult{}, providers.ErrCompactionUnsupported
	}
	res, ran, err := p.run(ctx, startParams{Adapter: p.adapter, Request: requestToWire(req.TurnRequest), Compact: true, Instructions: req.Instructions}, req.TurnRequest, sink)
	if !ran {
		return compactor.Compact(ctx, req, sink)
	}
	return res, err
}

// run runs a turn in the agent's worker. ran is false when the turn belongs in the daemon, or when no worker could be started; the latter only costs the turn its independence from the daemon.
func (p *hosted) run(ctx context.Context, params startParams, req providers.TurnRequest, sink providers.EventSink) (res providers.TurnResult, ran bool, err error) {
	if !req.Detachable || req.SessionID == "" || req.TurnID == "" {
		return providers.TurnResult{}, false, nil
	}
	for attempt := 0; ; attempt++ {
		c, err := p.host.acquire(ctx, req.SessionID)
		if err != nil {
			if ctx.Err() != nil {
				return providers.TurnResult{}, true, ctx.Err()
			}
			log.Printf("session %s: %v; running the turn in the daemon", req.SessionID, err)
			return providers.TurnResult{}, false, nil
		}
		keeper, _ := p.Provider.(providers.CommandsKeeper)
		c.keepCommands(keeper)
		turn := c.register(ctx, req, sink)
		// A stop waits until the worker took the turn, and then stops it there: a start given up on would run on without anyone.
		if err := c.call(context.WithoutCancel(ctx), methodStart, params); err != nil {
			c.unregister(turn)
			if c.isDetached() || p.host.opts.Link.Down() {
				// The worker may have taken the turn, so it must not run a second time.
				return providers.TurnResult{}, true, providers.ErrTurnDetached
			}
			if (isShuttingDown(err) || c.isGone()) && attempt == 0 {
				// It went idle between the lookup and the start; its session ends before another one resumes the conversation.
				c.exit()
				p.host.forget(c)
				continue
			}
			return providers.TurnResult{}, true, err
		}
		c.hold(turn)
		res, err := c.wait(ctx, turn)
		return res, true, err
	}
}

// CloseSession ends the session, wherever it runs.
func (p *hosted) CloseSession(sessionID string) {
	closeSession(p.Provider, sessionID)
	if c := p.host.client(sessionID); c != nil {
		_ = c.call(context.Background(), methodClose, struct{}{})
	}
}

func (p *hosted) StopBackgroundWork(ctx context.Context, sessionID, itemID string) error {
	if c := p.host.client(sessionID); c != nil {
		return c.call(ctx, methodStop, stopParams{ItemID: itemID})
	}
	if st, ok := p.Provider.(providers.BackgroundWorkStopper); ok {
		return st.StopBackgroundWork(ctx, sessionID, itemID)
	}
	return errors.New("background work is no longer available")
}

// SupportsLaunchWrap implements providers.LaunchWrapper.
func (p *hosted) SupportsLaunchWrap() bool { return providers.SupportsLaunchWrap(p.Provider) }
