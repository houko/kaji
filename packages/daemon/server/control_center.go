//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/repowatch"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	controlWatchTimeout = 15 * time.Second
	controlWatchRetry   = 5 * time.Second
	// controlDetailsTimeout bounds how long a digest or a status waits for the details of the hosts.
	controlDetailsTimeout = 5 * time.Second
	// controlProgressEvery is the least time between two session.progress of a session. A change of its phase and what it needs are sent at once.
	controlProgressEvery = 5 * time.Minute
	// controlTick is how often the center looks whether a digest is due and whether the config changed its role.
	controlTick = 5 * time.Second
	// controlSleepGap is the time without a tick after which the computer is taken to have slept. A long digest stays below it.
	controlSleepGap = time.Minute
	// controlRefreshTimeout bounds how long a digest or a status waits for the hosts of idle tasks.
	controlRefreshTimeout = 5 * time.Second
)

var (
	errNoControlCenter  = errors.New("this daemon is not a control center; set control_center.enabled to true in its config.yaml")
	errNoControlWebhook = errors.New("the control center has no webhook; set control_center.webhook_url in its config.yaml")
)

// controlCenter merges the events of this daemon and of its connected hosts, keeps the state they add up to and the register of tasks (control_tasks.go), and posts to the configured webhook. It only reads from the hosts, and changes nothing about where work goes. While the role is off it follows this daemon only, which costs nothing and sends nothing.
type controlCenter struct {
	d       *Daemon
	sender  *eventhooks.Sender
	local   *controlHost
	stopped context.Context
	stop    context.CancelFunc

	// mu is taken after the locks of eventHooks.
	mu     sync.Mutex
	closed bool
	// enabled is the role as the hosts were last followed with.
	enabled        bool
	hosts          map[string]*controlHost // by connected host ID
	hostByServerID map[string]*controlHost // reverse index: serverID -> *controlHost
	tasks          map[string]store.ControlTask
	taskBySession  map[[2]string]string // reverse index: [serverID, sessionID] -> task key
	taskOrder      []string             // cached task keys sorted by (RegisteredAt, Key)
	taskOrderValid bool
	taskOrderCount int
	// keys serializes what is done to one task; a lock is a full channel.
	keys map[string]chan struct{}
	// nextDigest is zero while no digest is due.
	nextDigest time.Time
	// lastDigest is what the last sent digest said (digestKeyLocked).
	lastDigest string
	// lastTick is when tick last ran, by the wall clock, which goes on while the computer sleeps.
	lastTick time.Time
	// branches holds what git said about the directories of this daemon's sessions.
	branches branchReads
	// merges are the merged pull requests that hosts reported and takeMerges has to pass on.
	merges []repowatch.Event
	// saved is what the last run knew of the hosts, until they are watched again (control_state.go).
	saved map[string]savedControlHost
	// resumeAt is when this daemon's own sessions are compared with resume, their states at the end of the last run, and atStart has those they had when this one began.
	resumeAt        time.Time
	resume, atStart map[string]protocol.ControlSession
	saveMu          sync.Mutex
	// written is the content of the state file.
	written []byte
	// rollouts follows the versions of the hosts, and following waits for its goroutine.
	rollouts  *controlRollouts
	following sync.WaitGroup
}

type sentProgress struct {
	at       time.Time
	progress *protocol.SessionProgress
}

// controlHost is the last known state of one daemon.
type controlHost struct {
	id, serverID, name, err string
	// version is the version of Kaji it runs, or ran when it was last online.
	version  string
	online   bool
	sessions map[string]protocol.ControlSession
	load     *protocol.HookHost
	gc       *protocol.GCSummary

	// cli is the link being watched, nil while the host is offline.
	cli   *client.Client
	epoch string
	seq   int64
	// ready is set once the watch was answered; events that overtake the answer wait in pending.
	ready   bool
	pending []protocol.ControlEvent
	// offline runs from the loss of the link until the host is reported offline.
	offline         *time.Timer
	reportedOffline bool

	// stopped holds since when a session is waiting_input that was in another state before, until that is reported.
	stopped map[string]time.Time
	// escalated holds, by session, the request that session.stuck was sent for.
	escalated map[string]time.Time
	// diskLow is the worst level that was sent for the disk during the shortage.
	diskLow string
	// reportsProgress says that the daemon tells of the progress of its sessions. stalled holds, by session, the last progress that session.stuck was sent for, and followedSince is from when on a lack of progress counts: the center may just have started, or the computer have slept.
	reportsProgress bool
	stalled         map[string]time.Time
	followedSince   time.Time
	// progressSent has the progress of a session that was last sent, and progressHeld the newest one since that waits for its turn.
	progressSent map[string]sentProgress
	progressHeld map[string]protocol.HookEvent
	// details is the last answer to control.host.request.
	details *protocol.HostDetails
	// underPressure is what host.pressure said last, and pressureChanged since when load says otherwise; zero while they agree.
	underPressure   bool
	pressureChanged time.Time
}

func (h *controlHost) setSessions(sessions []protocol.ControlSession) {
	last := h.sessions
	h.sessions = make(map[string]protocol.ControlSession, len(sessions))
	for _, s := range sessions {
		h.put(s, last[s.ID], time.Now())
	}
}

// put stores s, whose last known state is last. A host too old to say since when a session waits is taken to have asked when the center first heard of it.
func (h *controlHost) put(s, last protocol.ControlSession, heard time.Time) {
	switch {
	case s.State != protocol.HookStateNeedsInput:
		s.NeedsInputSince = nil
	case s.NeedsInputSince != nil:
	case last.State == s.State && last.NeedsInputSince != nil:
		s.NeedsInputSince = last.NeedsInputSince
	default:
		heard = heard.UTC()
		s.NeedsInputSince = &heard
	}
	h.sessions[s.ID] = s
}

// current says whether h's state is known to be up to date.
func (c *controlCenter) current(h *controlHost) bool { return h == c.local || h.online && h.ready }

func (h *controlHost) stopTimer() {
	if h.offline != nil {
		h.offline.Stop()
		h.offline = nil
	}
}

func newControlCenter(d *Daemon, sessions []protocol.ControlSession) *controlCenter {
	name, _ := os.Hostname()
	serverID := d.cfgMgr.ServerID()
	c := &controlCenter{
		d:              d,
		sender:         eventhooks.New(serverID, filepath.Join(d.cfgMgr.HomeDir(), "control-webhook-queue.json"), func() protocol.EventWebhookConfig { return d.cfgMgr.Config().ControlCenter.Webhook() }, d.logger()),
		local:          &controlHost{serverID: serverID, version: Version, name: cmp.Or(name, "this daemon"), online: true, load: &protocol.HookHost{Level: protocol.PressureNone}, gc: d.gc.lastFreed(), reportsProgress: true, followedSince: time.Now()},
		hosts:          map[string]*controlHost{},
		hostByServerID: map[string]*controlHost{},
		tasks:          map[string]store.ControlTask{},
		taskBySession:  map[[2]string]string{},
		keys:           map[string]chan struct{}{},
	}
	c.stopped, c.stop = context.WithCancel(context.Background())
	c.rollouts = newControlRollouts(c)
	tasks, err := d.store.ListControlTasks()
	if err != nil {
		d.logger().Error("control center: read tasks", "error", err)
	}
	for _, t := range tasks {
		c.setTaskLocked(t)
	}
	c.local.setSessions(sessions)
	c.syncTasksLocked(c.local)
	c.loadState(time.Now())
	return c
}

// start follows the hosts and sends the digests until close.
func (c *controlCenter) start() {
	c.hostsChanged()
	c.following.Go(func() { c.rollouts.run(c.stopped) })
	go func() {
		t := time.NewTicker(controlTick)
		defer t.Stop()
		for {
			select {
			case <-c.stopped.Done():
				return
			case now := <-t.C:
				c.d.pages.sync()
				c.tick(now)
				c.saveState()
			}
		}
	}()
}

func (c *controlCenter) close() {
	c.stop()
	c.following.Wait()
	c.mu.Lock()
	c.closed = true
	for _, h := range c.hosts {
		h.stopTimer()
	}
	c.mu.Unlock()
	c.saveState()
	c.sender.Close(eventHookCloseGrace)
}

func (c *controlCenter) config() protocol.ControlCenterConfig {
	return c.d.cfgMgr.Config().ControlCenter
}

// tick takes up a changed role, reports what has lasted too long, and sends the digest when it is due and says something. The first one goes out a whole interval after the center started or got its webhook.
func (c *controlCenter) tick(now time.Time) {
	cfg := c.config()
	c.mu.Lock()
	changed := cfg.Enabled != c.enabled
	c.mu.Unlock()
	if changed {
		c.hostsChanged()
	}
	// The config was validated when it was read.
	interval, _ := cfg.Digest()
	c.mu.Lock()
	if wall := now.Round(0); !c.lastTick.IsZero() && wall.Sub(c.lastTick) > controlSleepGap {
		c.local.followedSince = now
	}
	c.lastTick = now.Round(0)
	c.resumeLocalLocked(now)
	for _, h := range c.hostsLocked() {
		c.stoppedLocked(h, now)
		c.escalateLocked(h, cfg, now)
		c.stallLocked(h, cfg, now)
		c.progressDueLocked(h, now)
		c.pressureLocked(h, cfg, now)
	}
	due := false
	switch latest := now.Add(interval); {
	case interval == 0 || cfg.Webhook().URL == "":
		c.nextDigest = time.Time{}
	case c.nextDigest.IsZero() || c.nextDigest.After(latest):
		c.nextDigest = latest
	case !now.Before(c.nextDigest):
		due, c.nextDigest = true, latest
	}
	c.mu.Unlock()
	if due {
		digest := c.digest(c.stopped)
		c.mu.Lock()
		news := cfg.DigestUnchanged || len(digest.NeedsInput) > 0 || len(digest.PullRequests) > 0 || c.digestKeyLocked(digest) != c.lastDigest
		c.mu.Unlock()
		if news {
			c.emitDigest(digest)
		}
		if n := len(digest.PullRequests); n > 0 {
			// The next periodic digest has only newer ones.
			c.d.pulls.watcher.Forget(digest.PullRequests[n-1].ID)
		}
	}
}

// stoppedLocked sends session.question for the sessions of h that came to a stop and go on only when somebody says so. It waits for a moment, as a session looks like that too until its daemon has taken it up again after a restart.
func (c *controlCenter) stoppedLocked(h *controlHost, now time.Time) {
	if !c.current(h) {
		return
	}
	for id, since := range h.stopped {
		if now.Sub(since) < controlResumeAfter {
			continue
		}
		delete(h.stopped, id)
		if s, ok := h.sessions[id]; ok {
			c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: now.UTC(), Type: protocol.HookSessionQuestion, Session: &s.HookSession, State: s.State})
		}
	}
}

// escalateLocked sends session.stuck, once per request, for the sessions of h that have waited for an answer too long. A host that is away is left out: whether its sessions still wait is not known until it is back.
func (c *controlCenter) escalateLocked(h *controlHost, cfg protocol.ControlCenterConfig, now time.Time) {
	for id, since := range h.escalated {
		if at := h.sessions[id].WaitingSince(); at == nil || !at.Equal(since) {
			delete(h.escalated, id)
		}
	}
	after, _ := cfg.StuckAfter()
	if after == 0 || !c.current(h) || !c.sender.Wants(protocol.HookSessionStuck) {
		return
	}
	for _, s := range waitingSessions(h) {
		since := s.WaitingSince()
		stuck := protocol.NoAnswer(*since, now, after)
		if _, sent := h.escalated[s.ID]; sent || stuck == nil {
			continue
		}
		if h.escalated == nil {
			h.escalated = map[string]time.Time{}
		}
		h.escalated[s.ID] = *since
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionStuck, Session: &s.HookSession, State: s.State, NeedsInputSince: since, Needs: s.AllNeeds(), Progress: s.Progress, Stuck: stuck})
	}
}

// stallLocked sends session.stuck for the unfinished sessions of h that have shown no progress for too long, once until they do again.
func (c *controlCenter) stallLocked(h *controlHost, cfg protocol.ControlCenterConfig, now time.Time) {
	after, _ := cfg.ProgressAfter()
	if after == 0 || !h.reportsProgress || !c.current(h) || !c.sender.Wants(protocol.HookSessionStuck) {
		return
	}
	for id := range h.stalled {
		if _, ok := h.sessions[id]; !ok {
			delete(h.stalled, id)
		}
	}
	ids := slices.Sorted(maps.Keys(h.sessions))
	for _, id := range ids {
		s := h.sessions[id]
		at := h.progressAt(s)
		if at == nil {
			continue
		}
		counted := *at
		if h.followedSince.After(counted) {
			counted = h.followedSince
		}
		if sent, ok := h.stalled[id]; ok && sent.Equal(*at) || protocol.NoProgress(s.State, phaseOf(s.Progress), s.WaitingSince() != nil, &counted, now, after) == nil {
			continue
		}
		if h.stalled == nil {
			h.stalled = map[string]time.Time{}
		}
		h.stalled[id] = *at
		stuck := protocol.NoProgress(s.State, phaseOf(s.Progress), false, at, now, after)
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionStuck, Session: &s.HookSession, State: s.State, Progress: s.Progress, Stuck: stuck})
	}
}

func phaseOf(p *protocol.SessionProgress) string {
	if p == nil {
		return ""
	}
	return p.Phase
}

// progressAt is the last sign of progress that counts for s. A session that waits for the ones it started gets on when they do.
func (h *controlHost) progressAt(s protocol.ControlSession) *time.Time {
	at := s.ProgressAt
	if s.State != protocol.HookStateWaiting || at == nil {
		return at
	}
	for _, child := range h.sessions {
		if child.ParentSessionID == s.ID && child.ProgressAt != nil && child.ProgressAt.After(*at) {
			at = child.ProgressAt
		}
	}
	return at
}

// waitingSessions lists the sessions of h that wait for an answer, or need something while they work on, the longest wait first.
func waitingSessions(h *controlHost) []protocol.ControlSession {
	var out []protocol.ControlSession
	for _, s := range h.sessions {
		if s.WaitingSince() != nil {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b protocol.ControlSession) int {
		return cmp.Or(a.WaitingSince().Compare(*b.WaitingSince()), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// diskLevel is the level of load when the machine is short of disk, else empty.
func diskLevel(load *protocol.HookHost) string {
	if load.Pressure == nil || load.Pressure.Kind != protocol.PressureDisk {
		return ""
	}
	return load.Level
}

// pressureLocked sends host.pressure once h has been at a level to report for long enough, and again once it has been below it for as long. What happens in between is noise. A full disk is not: it does not pass by itself, so a low one is sent at once, and once more when it gets severe.
func (c *controlCenter) pressureLocked(h *controlHost, cfg protocol.ControlCenterConfig, now time.Time) {
	if !c.current(h) || !c.sender.Wants(protocol.HookHostPressure) {
		return
	}
	load := h.load
	if load == nil {
		load = &protocol.HookHost{Level: protocol.PressureNone}
	}
	disk := diskLevel(load)
	if disk != "" && disk != h.diskLow && h.diskLow != protocol.PressureSevere {
		h.diskLow, h.underPressure, h.pressureChanged = disk, true, time.Time{}
		c.sendLocked(h, protocol.HookEvent{Type: protocol.HookHostPressure, Host: load})
		return
	}
	under := disk != "" || cfg.ReportsPressure(load.Level)
	if under == h.underPressure {
		h.pressureChanged = time.Time{}
		return
	}
	if h.pressureChanged.IsZero() {
		h.pressureChanged = now
	}
	if after, _ := cfg.PressureSustain(); now.Sub(h.pressureChanged) >= after {
		h.underPressure, h.pressureChanged = under, time.Time{}
		if !under {
			h.diskLow = ""
		}
		c.sendLocked(h, protocol.HookEvent{Type: protocol.HookHostPressure, Host: load})
	}
}

// sendDigest builds the digest and queues it for the webhook.
func (c *controlCenter) sendDigest(ctx context.Context) protocol.ControlDigest {
	digest := c.digest(ctx)
	c.emitDigest(digest)
	return digest
}

func (c *controlCenter) emitDigest(digest protocol.ControlDigest) {
	c.mu.Lock()
	c.lastDigest = c.digestKeyLocked(digest)
	c.mu.Unlock()
	c.sender.Emit(protocol.HookEvent{Type: protocol.HookControlDigest, HostName: c.local.name, Digest: &digest})
}

// digestKeyLocked is what a digest says apart from pull requests, which are news each time, and from what changes all the time: the load, of which only a reported pressure counts, freed disk space, the wording of a connection error, how long a session has waited and what it does at the moment. How far a session is counts.
func (c *controlCenter) digestKeyLocked(digest protocol.ControlDigest) string {
	digest.NeedsInput, digest.PullRequests, digest.FinishedEarlier = nil, nil, 0
	digest.Sessions = sessionsNews(digest.Sessions)
	if r := digest.Rollout; r != nil {
		// Whether a host is away at the moment is no news about a rollout.
		key := protocol.HookRollout{Version: r.Version, Commit: r.Commit}
		for _, h := range r.Hosts {
			key.Hosts = append(key.Hosts, protocol.RolloutHost{ServerID: h.ServerID, Name: h.Name, Version: h.Version})
		}
		digest.Rollout = &key
	}
	digest.Hosts = slices.Clone(digest.Hosts)
	for i := range digest.Hosts {
		d := &digest.Hosts[i]
		// What changes in the details is an event of its own.
		d.Load, d.GC, d.Details = nil, nil, nil
		if !d.Online {
			d.Error = ""
		}
		if h := c.hostOfLocked(d.ServerID); h != nil && h.underPressure {
			d.Load = &protocol.HookHost{Level: protocol.PressureSevere}
		}
	}
	key, _ := json.Marshal(digest)
	return string(key)
}

// emitLocked records what ev says about h and sends it on if it is news to whoever manages the work.
func (c *controlCenter) emitLocked(h *controlHost, ev protocol.HookEvent) {
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	asked, archived := false, false
	switch ev.Type {
	case protocol.HookSessionStarted:
		if s, ok := h.sessions[ev.Session.ID]; ok && h.reportsProgress {
			s.ProgressAt = &ev.Time
			h.sessions[s.ID] = s
		}
	case protocol.HookSessionProgress:
		last, known := h.sessions[ev.Session.ID]
		if !known {
			return
		}
		next := last
		next.HookSession, next.Progress, next.ProgressAt = *ev.Session, ev.Progress, &ev.Time
		h.sessions[last.ID] = next
		if !c.phaseLocked(h, last, ev) {
			c.progressLocked(h, ev, time.Now())
		}
		// A session can say what it needs and work on with the rest. When it has stopped, the change of its state asks.
		if last.State != protocol.HookStateNeedsInput && next.WaitingSince() != nil && newNeed(last.Progress, next.Progress) {
			ev.Type, ev.ID, ev.State, ev.NeedsInputSince = protocol.HookSessionQuestion, uuid.NewString(), last.State, next.WaitingSince()
			ev.Needs = next.AllNeeds()
			c.sendLocked(h, ev)
		}
		return
	case protocol.HookSessionState:
		last, known := h.sessions[ev.Session.ID]
		asked = ev.NeedsInputSince != nil && sameTime(last.WaitingSince(), ev.NeedsInputSince) && !newNeed(last.Progress, ev.Progress)
		if ev.State == protocol.HookStateArchived {
			archived = known
			delete(h.sessions, ev.Session.ID)
		} else {
			next := protocol.ControlSession{HookSession: *ev.Session, State: ev.State, NeedsInputSince: ev.NeedsInputSince, Progress: ev.Progress}
			if ev.State != protocol.HookStateRunning {
				next.Cut = last.Cut
			}
			for _, n := range ev.Needs {
				if n.RequestID != "" {
					next.Requests = append(next.Requests, n)
				}
			}
			if h.reportsProgress {
				next.ProgressAt = &ev.Time
			}
			h.put(next, last, ev.Time)
			ev.NeedsInputSince = h.sessions[ev.Session.ID].NeedsInputSince
		}
		if key := c.taskOfLocked(h.serverID, ev.Session.ID); key != "" {
			c.setTaskStateLocked(key, ev.State)
		}
		if !known && ev.State != protocol.HookStateArchived {
			c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: ev.Time, Type: protocol.HookSessionCreated, Session: ev.Session, State: ev.State})
		}
		if known && ev.State != protocol.HookStateArchived {
			c.phaseLocked(h, last, ev)
		}
		if known && last.State == ev.State {
			return
		}
		if h == c.local {
			// It has now been told of, so resumeLocalLocked leaves it out.
			delete(c.resume, ev.Session.ID)
		}
		if protocol.SessionStateFinished(ev.State) || ev.State == protocol.HookStateFailed {
			// The end says more than the progress before it.
			delete(h.progressHeld, ev.Session.ID)
		}
		delete(h.stopped, ev.Session.ID)
		if known && ev.State == protocol.HookStateWaitingInput {
			if h.stopped == nil {
				h.stopped = map[string]time.Time{}
			}
			h.stopped[ev.Session.ID] = time.Now()
		}
	case protocol.HookSessionFinished, protocol.HookSessionIdle:
		c.readSoon(ev)
	case protocol.HookSessionFailed:
		c.readSoon(ev)
		// The session goes on by itself, and how that ends is reported.
		if ev.Turn != nil && ev.Turn.Continues {
			return
		}
	case protocol.HookHostPressure:
		h.load = ev.Host
		c.pressureLocked(h, c.config(), time.Now())
		return
	case protocol.HookHostGC:
		h.gc = ev.GC
	}
	c.sendLocked(h, ev)
	if archived {
		delete(h.progressSent, ev.Session.ID)
		ev.Type, ev.ID = protocol.HookSessionArchived, uuid.NewString()
		c.sendLocked(h, ev)
		return
	}
	if ev.Type == protocol.HookSessionState && ev.State == protocol.HookStateNeedsInput && !asked && !c.asksPermission(ev) {
		ev.Type, ev.ID = protocol.HookSessionQuestion, uuid.NewString()
		c.sendLocked(h, ev)
	}
}

// phaseLocked sends session.phase when ev, whose progress is newer than that of last, names another phase, and reports whether it did. It has all of the progress, so session.progress is left out then.
func (c *controlCenter) phaseLocked(h *controlHost, last protocol.ControlSession, ev protocol.HookEvent) bool {
	before, now := phaseOf(last.Progress), phaseOf(ev.Progress)
	if now == "" || now == before || !c.sender.Wants(protocol.HookSessionPhase) {
		return false
	}
	ev.ID, ev.Type, ev.PreviousState, ev.PreviousPhase = uuid.NewString(), protocol.HookSessionPhase, "", before
	c.sendLocked(h, ev)
	h.noteProgress(ev, time.Now())
	return true
}

func (h *controlHost) noteProgress(ev protocol.HookEvent, now time.Time) {
	if h.progressSent == nil {
		h.progressSent, h.progressHeld = map[string]sentProgress{}, map[string]protocol.HookEvent{}
	}
	h.progressSent[ev.Session.ID] = sentProgress{now, ev.Progress}
	delete(h.progressHeld, ev.Session.ID)
}

// progressLocked sends the progress of a session, at most every controlProgressEvery. What comes sooner waits, and only the newest of it is sent.
func (c *controlCenter) progressLocked(h *controlHost, ev protocol.HookEvent, now time.Time) {
	if !c.sender.Wants(protocol.HookSessionProgress) {
		return
	}
	id := ev.Session.ID
	sent, ok := h.progressSent[id]
	switch {
	case ok && ev.Progress.Equal(sent.progress):
		delete(h.progressHeld, id)
		return
	case ok && now.Sub(sent.at) < controlProgressEvery:
		h.progressHeld[id] = ev
		return
	}
	h.noteProgress(ev, now)
	c.sendLocked(h, ev)
}

// progressDueLocked sends the progress that waited long enough.
func (c *controlCenter) progressDueLocked(h *controlHost, now time.Time) {
	for id, ev := range h.progressHeld {
		if _, ok := h.sessions[id]; !ok {
			delete(h.progressHeld, id)
			continue
		}
		c.progressLocked(h, ev, now)
	}
}

// asksPermission reports whether everything that ev waits for is told by session.permission_requested, so that session.question would only repeat it.
func (c *controlCenter) asksPermission(ev protocol.HookEvent) bool {
	return len(ev.Needs) > 0 && c.sender.Wants(protocol.HookSessionPermission) && !slices.ContainsFunc(ev.Needs, func(n protocol.ControlNeed) bool {
		return n.RequestID == "" || n.Kind != protocol.NeedApproval
	})
}

// readSoon has the pull requests of the session's repository read now. The end of a turn is when a session has most likely opened or merged one.
func (c *controlCenter) readSoon(ev protocol.HookEvent) {
	if ev.Session != nil && ev.Session.Repository != "" {
		c.d.pulls.watcher.Soon(ev.Session.Repository)
	}
}

// newNeed reports whether next has a need that last had not.
func newNeed(last, next *protocol.SessionProgress) bool {
	if next == nil {
		return false
	}
	return slices.ContainsFunc(next.Needs, func(n protocol.SessionNeed) bool { return last == nil || !slices.Contains(last.Needs, n) })
}

// sendLocked passes ev to the webhook as an event of h.
func (c *controlCenter) sendLocked(h *controlHost, ev protocol.HookEvent) {
	// The link pinned the host's identity; what the event itself says about it does not count.
	ev.ServerID, ev.HostName, ev.TaskKey = h.serverID, h.name, ""
	if ev.Session == nil {
		ev.Session = c.sessionOfLocked(h, ev)
	}
	if ev.Session != nil {
		ev.TaskKey = c.taskOfLocked(h.serverID, ev.Session.ID)
	}
	ev.Needs = protocol.WithAges(ev.Needs, time.Now())
	c.sender.Emit(ev)
}

// sessionOfLocked is the session behind an event of a swarm or a placement: the worker, or else the one that leads the swarm.
func (c *controlCenter) sessionOfLocked(h *controlHost, ev protocol.HookEvent) *protocol.HookSession {
	var ids []string
	if s := ev.Swarm; s != nil {
		ids = append(ids, s.WorkerSessionID, s.LeadSessionID)
	}
	if p := ev.Placement; p != nil {
		ids = append(ids, p.SessionID)
	}
	for _, id := range ids {
		if s, ok := h.sessions[id]; ok {
			return &s.HookSession
		}
	}
	return nil
}

func (c *controlCenter) localEvent(ev protocol.HookEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.closed:
	case slices.Contains(protocol.RolloutEventTypes, ev.Type):
		c.rollouts.hear(c.local.serverID, ev)
	default:
		c.emitLocked(c.local, ev)
	}
}

// hostsChanged follows the host links: it watches a host whose link came up and starts the clock on one whose link is down. Without the role it lets go of all of them.
func (c *controlCenter) hostsChanged() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.enabled = c.config().Enabled
	var list []protocol.ConnectedHost
	if c.enabled {
		var err error
		if list, err = c.d.listHosts(); err != nil {
			c.d.logger().Warn("control center: list hosts", "error", err)
			return
		}
	}
	// The same daemon may be saved under several addresses; the one that is connected counts.
	slices.SortStableFunc(list, func(a, b protocol.ConnectedHost) int {
		return cmp.Compare(offlineRank(a), offlineRank(b))
	})
	seen := map[string]bool{c.local.serverID: true}
	followed := make(map[string]bool, len(list))
	for _, ch := range list {
		if ch.Disabled || ch.ServerID != "" && seen[ch.ServerID] {
			continue
		}
		seen[ch.ServerID], followed[ch.ID] = true, true
		h := c.hosts[ch.ID]
		if h == nil {
			h = &controlHost{id: ch.ID, sessions: map[string]protocol.ControlSession{}}
			c.restoreLocked(h, ch.ServerID)
			c.hosts[ch.ID] = h
		}
		h.name, h.serverID, h.version = cmp.Or(ch.Name, ch.ID), ch.ServerID, cmp.Or(ch.Version, h.version)
		cli, _, err := c.d.conn.links.Client(ch.ID)
		switch {
		case err != nil:
			h.cli, h.online = nil, false
			if ch.Error != "" {
				h.err = ch.Error
			}
			if h.offline == nil && !h.reportedOffline {
				grace, _ := c.config().OfflineGrace()
				h.offline = time.AfterFunc(grace, func() { c.reportOffline(h) })
			}
		case cli != h.cli:
			h.stopTimer()
			h.cli, h.online, h.err, h.ready, h.pending = cli, true, "", false, nil
			if h.reportedOffline {
				h.reportedOffline = false
				c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostOnline})
			}
			go c.watch(h, cli)
		}
	}
	for id, h := range c.hosts {
		if !followed[id] {
			h.stopTimer()
			h.cli = nil
			delete(c.hosts, id)
		}
	}
	if c.enabled {
		// What is left is of hosts that were removed.
		c.saved = nil
	}
	c.rebuildHostServerIndexLocked()
}

func offlineRank(h protocol.ConnectedHost) int {
	if h.Status == "online" {
		return 0
	}
	return 1
}

func (c *controlCenter) reportOffline(h *controlHost) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || h.online || h.reportedOffline || c.hosts[h.id] != h {
		return
	}
	h.offline, h.reportedOffline = nil, true
	c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostOffline, Error: h.err})
}

// watch asks the daemon behind cli for its events and brings h up to date with it.
func (c *controlCenter) watch(h *controlHost, cli *client.Client) {
	for {
		c.mu.Lock()
		if c.closed || h.cli != cli {
			c.mu.Unlock()
			return
		}
		req := protocol.ControlWatchRequest{Epoch: h.epoch, After: h.seq}
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(c.stopped, controlWatchTimeout)
		var res protocol.ControlWatchResponse
		err := cli.Call(ctx, protocol.MsgControlWatchReq, req, &res)
		cancel()
		if err == nil {
			c.watching(h, cli, res)
			return
		}
		old := protocol.IsUnsupportedRPCError(err)
		c.mu.Lock()
		if h.cli == cli {
			h.err = "its events cannot be read: " + err.Error()
			if old {
				h.err = "runs an older Kaji that reports no events; update it"
			}
		}
		c.mu.Unlock()
		if old {
			return
		}
		select {
		case <-c.stopped.Done():
			return
		case <-time.After(controlWatchRetry):
		}
	}
}

// watching applies the answer to a watch: the missed events when the daemon still has them all, otherwise what its state differs in. The first contact only takes the state over, as nothing is known to have changed.
func (c *controlCenter) watching(h *controlHost, cli *client.Client, res protocol.ControlWatchResponse) {
	defer c.takeMerges()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || h.cli != cli {
		return
	}
	switch {
	case h.epoch == "":
	case res.Resumed:
		for _, ce := range res.Missed {
			c.applyLocked(h, ce)
		}
	default:
		c.reconcileLocked(h, res)
	}
	for _, ev := range res.Rollouts {
		c.rollouts.hear(h.serverID, ev)
	}
	h.setSessions(res.Sessions)
	h.reportsProgress, h.followedSince = res.Progress, time.Now()
	c.syncTasksLocked(h)
	// A daemon reports its pressure once it has some.
	if res.Load == nil {
		res.Load = &protocol.HookHost{Level: protocol.PressureNone}
	}
	h.load, h.gc, h.epoch, h.seq, h.err, h.ready = res.Load, res.GC, res.Epoch, res.Sequence, "", true
	c.pressureLocked(h, c.config(), time.Now())
	pending := h.pending
	h.pending = nil
	for _, ce := range pending {
		c.applyLocked(h, ce)
	}
}

func (c *controlCenter) reconcileLocked(h *controlHost, res protocol.ControlWatchResponse) {
	gone := maps.Clone(h.sessions)
	for _, s := range res.Sessions {
		last, known := gone[s.ID]
		delete(gone, s.ID)
		if known && s.State == last.State {
			if s.Progress != nil && !s.Progress.Equal(last.Progress) {
				c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionProgress, Session: &s.HookSession, State: s.State, Progress: s.Progress})
			}
			c.requestsLocked(h, s, last)
			h.put(s, last, time.Now())
			c.cutLocked(h, s, last)
			continue
		}
		c.changedLocked(h, s, last, known)
	}
	for _, s := range gone {
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: protocol.HookStateArchived, PreviousState: s.State})
	}
}

// changedLocked reports that a session is in another state than the last known one, whose events are lost.
func (c *controlCenter) changedLocked(h *controlHost, s, last protocol.ControlSession, known bool) {
	ev := protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: s.State, PreviousState: last.State, NeedsInputSince: s.NeedsInputSince, Progress: s.Progress}
	if s.State == protocol.HookStateNeedsInput {
		ev.Needs = s.AllNeeds()
	}
	c.emitLocked(h, ev)
	c.requestsLocked(h, s, last)
	if c.cutLocked(h, s, last) {
		// That says why it stopped, so it is not reported as done or as a question as well.
		delete(h.stopped, s.ID)
		return
	}
	if s.State == protocol.HookStateFailed {
		ev.Type = protocol.HookSessionFailed
		c.emitLocked(h, ev)
	}
	if known && s.State == protocol.HookStateDone {
		ev.Type = protocol.HookSessionIdle
		c.emitLocked(h, ev)
	}
}

// requestsLocked reports the permissions that a session asked for since last, whose events are lost.
func (c *controlCenter) requestsLocked(h *controlHost, s, last protocol.ControlSession) {
	for _, n := range newRequests(last.Requests, s.Requests) {
		c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionPermission, Session: &s.HookSession, State: s.State, NeedsInputSince: &n.Since, Needs: []protocol.ControlNeed{n}})
	}
}

// cutLocked reports that a restart of the daemon of h cut the prompt of a session off, and whether it did.
func (c *controlCenter) cutLocked(h *controlHost, s, last protocol.ControlSession) bool {
	if s.Cut == nil || last.Cut != nil && last.Cut.At.Equal(s.Cut.At) || !c.sender.Wants(protocol.HookSessionPromptCut) {
		return false
	}
	if now, ok := h.sessions[s.ID]; ok {
		now.Cut = s.Cut
		h.sessions[s.ID] = now
	}
	c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionPromptCut, Session: &s.HookSession, State: s.State, Cut: s.Cut})
	return true
}

// linkEvent takes one event a connected host sent over its link.
func (c *controlCenter) linkEvent(hostID string, data json.RawMessage) {
	var ce protocol.ControlEvent
	if json.Unmarshal(data, &ce) != nil {
		return
	}
	defer c.takeMerges()
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.hosts[hostID]
	switch {
	case c.closed || h == nil:
	case h.ready:
		c.applyLocked(h, ce)
	case len(h.pending) < eventLogSize:
		h.pending = append(h.pending, ce)
	}
}

func (c *controlCenter) applyLocked(h *controlHost, ce protocol.ControlEvent) {
	if ce.Epoch != h.epoch || ce.Sequence <= h.seq {
		return
	}
	h.seq = ce.Sequence
	ev := ce.Event
	// A host reports on its sessions and its machine only; whether it is online, and what waits for an answer, is for the center to say.
	if !slices.Contains(protocol.EventWebhookTypes, ev.Type) {
		return
	}
	switch {
	case ev.Type == protocol.HookHostPressure:
		if ev.Host == nil {
			return
		}
	case ev.Type == protocol.HookHostGC:
		if ev.GC == nil {
			return
		}
	case slices.Contains(protocol.FleetEventTypes, ev.Type):
		if !ev.HasPayload() {
			return
		}
	case ev.Type == protocol.HookSessionCreated, ev.Type == protocol.HookSessionPhase, ev.Type == protocol.HookSessionPromptCut, ev.Type == protocol.HookSessionArchived:
		// The center derives these from the state.
		return
	case slices.Contains(protocol.RolloutEventTypes, ev.Type):
		if ev.Rollout != nil {
			c.rollouts.hear(h.serverID, ev)
		}
		return
	case ev.Session == nil:
		return
	case slices.Contains(protocol.PullRequestEventTypes, ev.Type):
		// The center watches the repositories itself. A merge may be known to the host first, or be on another forge.
		if ev.Type == protocol.HookPRMerged && ev.PullRequest != nil {
			c.merges = append(c.merges, repowatch.Event{PullRequest: *ev.PullRequest, Owner: &repowatch.Owner{ServerID: h.serverID, Session: *ev.Session}})
		}
		return
	}
	c.emitLocked(h, ev)
}

// takeMerges hands the merges that hosts reported to the watcher, which takes its lock before c.mu.
func (c *controlCenter) takeMerges() {
	c.mu.Lock()
	merges := c.merges
	c.merges = nil
	c.mu.Unlock()
	for _, m := range merges {
		c.d.pulls.watcher.Merged(m.PullRequest.ChangeRequestRef, *m.Owner)
	}
}

// hostsLocked lists this daemon first and then the others by name.
func (c *controlCenter) hostsLocked() []*controlHost {
	hosts := slices.SortedFunc(maps.Values(c.hosts), func(a, b *controlHost) int { return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id)) })
	return append([]*controlHost{c.local}, hosts...)
}

// placements is what each host has room for, by server ID and by the ID of the connected host.
func (c *controlCenter) placements(ctx context.Context) func(*controlHost) *protocol.PlacementHost {
	hosts := c.d.conn.placer.Status(ctx).Hosts
	return func(h *controlHost) *protocol.PlacementHost {
		i := slices.IndexFunc(hosts, func(p protocol.PlacementHost) bool {
			return p.ID == h.id || p.ServerID != "" && p.ServerID == h.serverID
		})
		if i < 0 {
			return nil
		}
		return &hosts[i]
	}
}

// details asks the hosts for what goes on there besides the sessions, by host ID. One that does not answer keeps the last answer.
func (c *controlCenter) details(ctx context.Context) map[string]*protocol.HostDetails {
	ctx, cancel := context.WithTimeout(ctx, controlDetailsTimeout)
	defer cancel()
	c.mu.Lock()
	hosts := c.hostsLocked()
	links := make([]*client.Client, len(hosts))
	for i, h := range hosts {
		if h.online {
			links[i] = h.cli
		}
	}
	c.mu.Unlock()
	answers := make([]*protocol.HostDetails, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Go(func() {
			var res protocol.HostDetails
			switch {
			case h == c.local:
				res = c.d.hostEvents.details(ctx)
			case links[i] == nil || links[i].Call(ctx, protocol.MsgControlHostReq, nil, &res) != nil:
				return
			}
			answers[i] = &res
		})
	}
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]*protocol.HostDetails, len(hosts))
	for i, h := range hosts {
		if answers[i] != nil {
			h.details = answers[i]
		}
		out[h.id] = h.details
	}
	return out
}

func (c *controlCenter) status(ctx context.Context) protocol.ControlStatus {
	c.refreshTasks(ctx)
	repos, hook := c.d.pulls.watcher.Repositories(), c.d.pulls.hook.status()
	placement := c.placements(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	st := protocol.ControlStatus{Sequence: c.sender.Sequence(), Webhook: c.config().Webhook().URL != "", Tasks: c.taskListLocked(), NeedsInput: c.needsInputLocked(time.Now()), Repositories: repos, Rollout: c.rollouts.current(), GitHubHook: hook}
	if st.Webhook {
		st.Delivery = new(c.sender.Delivery())
	}
	if next := c.nextDigest; !next.IsZero() {
		next = next.UTC()
		st.NextDigest = &next
	}
	for _, h := range c.hostsLocked() {
		out := protocol.ControlHost{HostID: h.id, ServerID: h.serverID, Name: h.name, Online: h.online, Version: h.version, Error: h.err, Load: h.load, GC: h.gc}
		out.Sessions = slices.AppendSeq(make([]protocol.ControlSession, 0, len(h.sessions)), maps.Values(h.sessions))
		slices.SortFunc(out.Sessions, func(a, b protocol.ControlSession) int { return cmp.Compare(a.ID, b.ID) })
		out.Placement = placement(h)
		st.Hosts = append(st.Hosts, out)
	}
	return st
}

// needsInputLocked lists the sessions of all hosts that wait for an answer, the longest wait first.
func (c *controlCenter) needsInputLocked(now time.Time) []protocol.ControlNeedsInput {
	after, _ := c.config().StuckAfter()
	out := []protocol.ControlNeedsInput{}
	for _, h := range c.hostsLocked() {
		for _, s := range waitingSessions(h) {
			// The clock of a host can be ahead.
			since := *s.WaitingSince()
			age := max(0, now.Sub(since))
			out = append(out, protocol.ControlNeedsInput{
				Session: s.HookSession, HostID: h.id, ServerID: h.serverID, HostName: h.name, HostOffline: !h.online,
				TaskKey: c.taskOfLocked(h.serverID, s.ID), Since: since, AgeSeconds: int64(age / time.Second), Needs: protocol.WithAges(s.AllNeeds(), now), Stuck: after > 0 && age >= after,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.ControlNeedsInput) int { return a.Since.Compare(b.Since) })
	return out
}

func (c *controlCenter) digest(ctx context.Context) protocol.ControlDigest {
	c.refreshTasks(ctx)
	// The watcher takes its lock before c.mu.
	pulls := c.d.pulls.watcher.Recent()
	placement := c.placements(ctx)
	details := c.details(ctx)
	sessions, earlier := digestSessions(c.sessions(ctx, protocol.ControlSessionsRequest{}).Sessions, time.Now())
	c.mu.Lock()
	defer c.mu.Unlock()
	out := protocol.ControlDigest{Tasks: c.taskListLocked(), NeedsInput: c.needsInputLocked(time.Now()), Sessions: sessions, FinishedEarlier: earlier, Rollout: c.rollouts.current()}
	for _, h := range c.hostsLocked() {
		sum := protocol.ControlDigestHost{HostID: h.id, ServerID: h.serverID, Name: h.name, Online: h.online, Version: h.version, Error: h.err, Load: h.load, Placement: placement(h), GC: h.gc, Details: details[h.id], Sessions: map[string]int{}}
		for _, s := range h.sessions {
			if !protocol.SessionStateFinished(s.State) {
				sum.Sessions[s.State]++
			}
		}
		out.Hosts = append(out.Hosts, sum)
	}
	for _, ev := range pulls {
		h, s := c.pullOwnerLocked(ev)
		e := protocol.ControlPullRequestEvent{ID: ev.ID, Type: ev.Type, Time: ev.Time, PullRequest: ev.PullRequest, ServerID: h.serverID, HostName: h.name, Session: s}
		if s != nil {
			e.TaskKey = c.taskOfLocked(h.serverID, s.ID)
		}
		out.PullRequests = append(out.PullRequests, e)
	}
	return out
}

// handleControlRPC serves control.*. Every daemon can be watched, has pages and reports on its own sessions; the rest needs the role.
func (d *Daemon) handleControlRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	center := func() error {
		if !d.control.config().Enabled {
			return errNoControlCenter
		}
		return nil
	}
	switch sm.Type {
	case protocol.MsgControlWatchReq:
		var req protocol.ControlWatchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, nil, err)
			return true
		}
		res := d.eventHooks.watch(client, req)
		// Read after the client is registered, so that nothing falls in between.
		res.Rollouts = d.rolloutEvents()
		d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, res, nil)
	case protocol.MsgControlStatusReq:
		var res protocol.ControlStatus
		err := center()
		if err == nil {
			res = d.control.status(ctx)
			details := d.control.details(ctx)
			for i := range res.Hosts {
				res.Hosts[i].Details = details[res.Hosts[i].HostID]
			}
		}
		d.sendSessionReply(client, protocol.MsgControlStatusResp, sm.RequestID, res, err)
	case protocol.MsgControlHostReq:
		d.sendSessionReply(client, protocol.MsgControlHostResp, sm.RequestID, d.hostEvents.details(ctx), nil)
	case protocol.MsgControlSessionsReq:
		var req protocol.ControlSessionsRequest
		var res protocol.ControlSessionsResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res = d.control.sessions(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgControlSessionsResp, sm.RequestID, res, err)
	case protocol.MsgControlTaskRegisterReq:
		var req protocol.ControlTaskRegisterRequest
		var res protocol.ControlTaskRegisterResponse
		err := cmp.Or(center(), json.Unmarshal(sm.Data, &req))
		if err == nil {
			res, err = d.control.register(ctx, client, req)
		}
		d.sendSessionReply(client, protocol.MsgControlTaskRegisterResp, sm.RequestID, res, err)
	case protocol.MsgControlDigestReq:
		var req protocol.ControlDigestRequest
		var res protocol.ControlDigest
		err := cmp.Or(center(), json.Unmarshal(sm.Data, &req))
		switch {
		case err != nil:
		case !req.Send:
			res = d.control.digest(ctx)
		case !client.permissions().has(protocol.PermDaemonManage):
			err = errors.New("sending the digest needs the daemon.manage permission")
		case d.control.config().Webhook().URL == "":
			err = errNoControlWebhook
		default:
			res = d.control.sendDigest(ctx)
		}
		d.sendSessionReply(client, protocol.MsgControlDigestResp, sm.RequestID, res, err)
	case protocol.MsgControlTestReq:
		var req protocol.ControlTestRequest
		var res protocol.ControlTestResponse
		err := cmp.Or(center(), json.Unmarshal(sm.Data, &req))
		if err == nil {
			res, err = d.control.test(ctx, req.Type)
		}
		d.sendSessionReply(client, protocol.MsgControlTestResp, sm.RequestID, res, err)
	case protocol.MsgControlPagesReq:
		d.sendSessionReply(client, protocol.MsgControlPagesResp, sm.RequestID, d.controlPages(ctx), nil)
	case protocol.MsgControlLinkCreateReq:
		var req protocol.CreateControlLinkRequest
		var res protocol.CreateControlLinkResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			client.mu.Lock()
			issuer := client.principalID
			client.mu.Unlock()
			res, err = d.createControlLink(ctx, client.permissions(), issuer, req)
		}
		d.sendSessionReply(client, protocol.MsgControlLinkCreateResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}
