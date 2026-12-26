//go:build !js

// Package deploy plans and makes deploys of a workspace with github.com/nsgo-dev/nsgo-deployer. It serves the deploy.* requests, and is the only package of Kaji that links the platforms. The project file in the workspace names the servers and may come from a stranger, so credentials come from Kaji's secrets, the daemon's environment and the logins of the platforms' own tools, never from the workspace; see credentials.go. What leaves the package is masked; see mask.go.
package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo-deployer/login"
	"github.com/nsgo-dev/nsgo-deployer/project"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// requestLimit bounds what a request waits for a platform.
	requestLimit = 2 * time.Minute
	// argoPlanLimit is that for a plan with Argo CD, which has to fetch a repository first. The library gives that alone 10 minutes. The client waits a little longer.
	argoPlanLimit = 14 * time.Minute
	// maxFileBytes bounds a project file.
	maxFileBytes = 1 << 20
	// maxPlans is how many plans are kept, as each holds secret values. The oldest goes first.
	maxPlans = 64
	// maxLogs is how many logs are read at once.
	maxLogs = 32
	// keepApply and keepLogs are how long the end of a run waits for a client that lost its connection.
	keepApply, keepLogs = 12 * time.Hour, 5 * time.Minute
	// keepCancelled is how long a run that was cancelled before it began may not begin, as requests are served side by side.
	keepCancelled = 10 * time.Minute
	// closeWait is how long the runs get to stop as the daemon closes, such as to give back a lease.
	closeWait = 12 * time.Second
)

var (
	errNoFile  = errors.New("this workspace has no " + protocol.DeployFile + " at its root")
	errClosed  = errors.New("the daemon is closing")
	errSlow    = errors.New("the platform did not answer in time")
	errExpired = &protocol.DeployError{Code: protocol.DeployErrPlanExpired, Message: "the plan has expired: plan again"}
)

// Options connect a Service to the daemon.
type Options struct {
	// Workspace returns the directory of a workspace that can be worked in.
	Workspace func(id string) (string, error)
	// Secrets returns the values of the secrets a workspace has in Kaji.
	Secrets func(workspaceID string) (map[string]string, error)
	// Redactor masks those secrets except ServerNames.
	Redactor func(workspaceID string) *secrets.Redactor
	// Refuse, unless nil, says why no apply may begin now, such as before a restart. One that is under way goes on.
	Refuse func() error
	// Changed, unless nil, is called after ActiveWork changed.
	Changed func()
	// Target, unless nil, replaces the platforms (tests).
	Target func(workspaceID, target string) deployer.Target
}

// Service serves every client; New makes one.
type Service struct {
	Options
	// ctx ends the runs, which outlive the connections that started them, as the daemon closes.
	ctx     context.Context
	cancel  context.CancelFunc
	running sync.WaitGroup
	// planTTL is protocol.DeployPlanTTL, except in tests.
	planTTL time.Duration

	mu     sync.Mutex
	closed bool
	plans  map[string]*plan
	// runs are the applies and logs by the ID their client chose, also for a while after their end.
	runs      map[string]*run
	cancelled map[string]time.Time
	// applying are the applies under way, of which a target has one at a time.
	applying map[place]*run
	logs     int
	// railwayToken worked at railwayChecked.
	railwayToken   string
	railwayChecked time.Time
}

// place is a target of a workspace.
type place struct{ workspaceID, target string }

// plan is a plan somebody may apply.
type plan struct {
	id    string
	place place
	title string
	mask  *mask
	// shown is what a client that follows the apply is told about it.
	shown protocol.DeployApply
	// plan is nil once it was applied, since it holds secret values.
	plan    *deployer.Plan
	expires time.Time
	expiry  *time.Timer
}

// New makes a Service. It extends the PATH of the process by the folders that command line tools are installed in, as a daemon that was not started from a shell does not find the sign-in programs of a kubeconfig otherwise.
func New(options Options) *Service {
	_ = login.ExtendPath() // fails only for a PATH the system refuses, and then the tools are missing as before
	s := &Service{
		Options:   options,
		planTTL:   protocol.DeployPlanTTL,
		plans:     map[string]*plan{},
		runs:      map[string]*run{},
		cancelled: map[string]time.Time{},
		applying:  map[place]*run{},
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s
}

// Close stops the runs and the plans being made, and waits a moment for them.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for id, p := range s.plans {
		p.expiry.Stop()
		delete(s.plans, id)
	}
	s.mu.Unlock()
	s.cancel()
	stopped := make(chan struct{})
	go func() {
		s.running.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(closeWait):
	}
}

// ActiveWork lists the applies, which a restart of the daemon would stop half way.
func (s *Service) ActiveWork() []protocol.DaemonBusyWork {
	s.mu.Lock()
	defer s.mu.Unlock()
	work := make([]protocol.DaemonBusyWork, 0, len(s.applying))
	for _, r := range s.applying {
		work = append(work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkDeploy, ID: r.id, Title: r.title})
	}
	return work
}

func (s *Service) changed() {
	if s.Changed != nil {
		s.Changed()
	}
}

// file reads the project file at the root of a workspace. It follows no link that leads out of it.
func (s *Service) file(workspaceID string) (*project.File, error) {
	dir, err := s.Workspace(workspaceID)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(protocol.DeployFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNoFile
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileBytes {
		return nil, fmt.Errorf("%s is not a file of a usual size", protocol.DeployFile)
	}
	file, err := root.Open(protocol.DeployFile)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes))
	if err != nil {
		return nil, err
	}
	f, err := project.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", protocol.DeployFile, err)
	}
	for name := range f.Targets {
		// A client asks for a target by its name, so that is never shown as anything else.
		if printable(name, "") != name {
			return nil, fmt.Errorf("%s: the target name %q has characters that cannot be shown", protocol.DeployFile, name)
		}
	}
	return f, nil
}

// answerInTime says so if err comes from the limit of a request, which the platforms' clients word in many ways.
func answerInTime(ctx context.Context, err error) error {
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errSlow
	}
	return err
}

// Project returns the targets of a workspace.
func (s *Service) Project(workspaceID string) (protocol.DeployProject, error) {
	m := s.newMask(workspaceID)
	f, err := s.file(workspaceID)
	if errors.Is(err, errNoFile) {
		return protocol.DeployProject{}, nil
	}
	if err != nil {
		return protocol.DeployProject{}, m.error(err)
	}
	out := protocol.DeployProject{Found: true, App: f.App.Name, Image: m.line(f.App.Image)}
	for _, name := range f.TargetNames() {
		t := f.Targets[name]
		var opened deployer.Target
		if (t.K8s != nil || t.ArgoCD != nil) && s.Target == nil {
			// The file may leave the cluster to the kubeconfig. Opening the target reads that and contacts nobody.
			if target, _, err := f.Open(name, project.Credentials{}); err == nil {
				opened = target
			}
		}
		out.Targets = append(out.Targets, protocol.DeployTarget{Name: name, Platform: t.Platform(), App: appName(f, t), Destination: printable(t.Destination(opened), "")})
	}
	return out, nil
}

// Status reports what is running on a target.
func (s *Service) Status(ctx context.Context, req protocol.DeployTargetRequest) (protocol.DeployStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	o, err := s.open(ctx, req, "")
	if err != nil {
		return protocol.DeployStatus{}, err
	}
	st, err := o.target.Status(ctx, o.app.Name)
	if err != nil {
		return protocol.DeployStatus{}, o.mask.error(answerInTime(ctx, err))
	}
	return protocol.DeployStatus{
		State: protocol.DeployState(st.State), Release: printable(st.Release, ""), Image: o.mask.line(st.Image), Ready: st.Ready, Wanted: st.Wanted,
		URLs: o.mask.lines(st.URLs), Problems: o.mask.lines(st.Problems), NewerFailed: st.NewerFailed,
	}, nil
}

// Releases lists the releases of a target.
func (s *Service) Releases(ctx context.Context, req protocol.DeployTargetRequest) (protocol.DeployReleases, error) {
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	o, err := s.open(ctx, req, "")
	if err != nil {
		return protocol.DeployReleases{}, err
	}
	releases, err := o.target.Releases(ctx, o.app.Name)
	if err != nil {
		return protocol.DeployReleases{}, o.mask.error(answerInTime(ctx, err))
	}
	out := protocol.DeployReleases{Releases: make([]protocol.DeployRelease, 0, len(releases))}
	for _, r := range releases {
		out.Releases = append(out.Releases, protocol.DeployRelease{
			ID: printable(r.ID, ""), Image: o.mask.line(r.Image), Time: r.Time, Current: r.Current, Healthy: r.Healthy, NoRollback: o.mask.line(r.NoRollback),
		})
	}
	return out, nil
}

// Plan makes a plan and keeps it for an Apply.
func (s *Service) Plan(ctx context.Context, req protocol.DeployPlanRequest) (protocol.DeployPlan, error) {
	var none protocol.DeployPlan
	asked := ctx
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	if req.Image != "" && req.Kind != protocol.DeployPlanDeploy {
		return none, errors.New("only a deploy takes an image")
	}
	if (req.Release != "") != (req.Kind == protocol.DeployPlanRollback) {
		return none, errors.New("a rollback names a release, and nothing else does")
	}
	if req.Adopt != "" && req.Kind != protocol.DeployPlanDeploy {
		// A destroy would delete what others made.
		return none, errors.New("only a deploy takes an app over")
	}
	// A target can have started a program and written files for the plan, so the daemon waits for it before it ends, like for an apply.
	if err := s.begin(); err != nil {
		return none, err
	}
	defer s.running.Done()
	defer context.AfterFunc(s.ctx, cancel)()
	o, err := s.open(ctx, req.DeployTargetRequest, req.Adopt)
	if err != nil {
		return none, err
	}
	if o.platform == "argocd" {
		ctx, cancel = context.WithTimeout(asked, argoPlanLimit)
		defer cancel()
		defer context.AfterFunc(s.ctx, cancel)()
	}
	var made *deployer.Plan
	verb := "deploy"
	switch req.Kind {
	case protocol.DeployPlanDeploy:
		if req.Image != "" {
			o.app.Image = req.Image
		}
		made, err = o.target.Plan(ctx, o.app)
	case protocol.DeployPlanRollback:
		verb = "roll back"
		made, err = o.target.PlanRollback(ctx, o.app.Name, req.Release)
	case protocol.DeployPlanDestroy:
		verb = "destroy"
		made, err = o.target.PlanDestroy(ctx, o.app.Name)
	default:
		err = fmt.Errorf("unknown kind of plan %q", req.Kind)
	}
	if err != nil {
		return none, o.mask.error(answerInTime(ctx, err))
	}
	p := &plan{
		id: uuid.NewString(), place: place{req.WorkspaceID, req.Target}, plan: made, mask: o.mask,
		title: verb + " " + o.app.Name + " → " + req.Target, expires: time.Now().Add(s.planTTL),
	}
	out := protocol.DeployPlan{ID: p.id, Kind: req.Kind, App: o.app.Name, Destination: printable(o.destination, ""), NotRunning: made.NotRunning, ExpiresAt: p.expires}
	if req.Kind == protocol.DeployPlanDeploy {
		out.Warnings = o.mask.lines(o.warnings)
	}
	out.Warnings = append(out.Warnings, o.mask.lines(made.Warnings)...)
	for _, c := range made.Changes {
		change := protocol.DeployChange{Action: string(c.Action), Resource: o.mask.line(c.Resource), Native: o.mask.json(c.Native)}
		for _, f := range c.Fields {
			change.Fields = append(change.Fields, protocol.DeployFieldChange{Path: o.mask.line(f.Path), Old: o.mask.line(f.Old), New: o.mask.line(f.New), Drift: f.Drift})
		}
		out.Changes = append(out.Changes, change)
	}
	p.shown = protocol.DeployApply{Target: protocol.DeployTarget{Name: req.Target, Platform: o.platform, App: o.app.Name, Destination: out.Destination}, Release: req.Release, Plan: out}
	return out, s.keep(p)
}

// begin counts something that Close waits for; the caller calls running.Done.
func (s *Service) begin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	s.running.Add(1)
	return nil
}

func (s *Service) keep(p *plan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	if len(s.plans) >= maxPlans {
		var oldest *plan
		for _, other := range s.plans {
			if oldest == nil || other.expires.Before(oldest.expires) {
				oldest = other
			}
		}
		oldest.expiry.Stop()
		delete(s.plans, oldest.id)
	}
	s.plans[p.id] = p
	p.expiry = time.AfterFunc(s.planTTL, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.plans, p.id)
	})
	return nil
}

// Apply starts to make a plan's changes and returns the first part of what happens. ctx is only for that answer.
func (s *Service) Apply(ctx context.Context, req protocol.DeployApplyRequest) (protocol.DeployPart, error) {
	var none protocol.DeployPart
	if r, err := s.begun(req.RunID, req); r != nil || err != nil {
		if err != nil {
			return none, err
		}
		return r.next(ctx, 0)
	}
	if _, err := s.Workspace(req.WorkspaceID); err != nil {
		return none, err
	}
	r, p, made, err := s.beginApply(req)
	if err != nil {
		return none, err
	}
	if made != nil {
		s.changed()
		go s.apply(r, p, made)
	}
	return r.next(ctx, 0)
}

// begun returns the run a request started before, or nil.
func (s *Service) begun(id string, request any) (*run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.begunLocked(id, request)
}

func (s *Service) begunLocked(id string, request any) (*run, error) {
	if id == "" || len(id) > 100 {
		return nil, errors.New("the run needs an ID of its own")
	}
	if s.closed {
		return nil, errClosed
	}
	r := s.runs[id]
	if r != nil && r.request != request {
		return nil, errors.New("the ID of the run is in use")
	}
	if _, cancelled := s.cancelled[id]; r == nil && cancelled {
		return nil, errStopped
	}
	return r, nil
}

// beginApply takes the plan and makes its run. If the same request came twice at once, it returns the run of the other one, without a plan to start.
func (s *Service) beginApply(req protocol.DeployApplyRequest) (*run, *plan, *deployer.Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err := s.begunLocked(req.RunID, req); r != nil || err != nil {
		return r, nil, nil, err
	}
	at := place{req.WorkspaceID, req.Target}
	p := s.plans[req.PlanID]
	switch {
	case p == nil || p.place != at:
		return nil, nil, nil, errExpired
	case p.plan == nil:
		return nil, nil, nil, p.mask.error(deployer.ErrPlanUsed)
	case s.applying[at] != nil:
		return nil, nil, nil, errors.New("this target is being changed already: wait until that has ended, and plan again")
	}
	if s.Refuse != nil {
		if err := s.Refuse(); err != nil {
			return nil, nil, nil, err
		}
	}
	made := p.plan
	p.plan = nil
	r := s.newRun(req.RunID, p.title, req)
	r.place, r.apply = at, p.shown
	r.apply.RunID = r.id
	s.runs[r.id], s.applying[at] = r, r
	s.running.Add(1)
	return r, p, made, nil
}

func (s *Service) apply(r *run, p *plan, made *deployer.Plan) {
	defer s.running.Done()
	err := made.Apply(r.ctx, func(e deployer.Event) {
		r.event(protocol.DeployEvent{Time: e.Time, Change: e.Change, Done: e.Done, Undone: e.Undone, Message: p.mask.line(e.Message)})
	})
	// The client knows from the events what was done, and its own plan says so.
	if failed, ok := errors.AsType[*deployer.ApplyError](err); ok {
		err = failed.Err
	}
	var end *protocol.DeployError
	switch {
	case errors.Is(err, deployer.ErrPending): // also if it was stopped just then, as everything is done
		end = p.mask.wire(err)
	case err != nil && r.ctx.Err() != nil && errors.Is(err, context.Canceled):
		end = errStopped
	// Anything else can matter to who stopped it, such as a release command that may still run.
	case err != nil:
		end = p.mask.wire(err)
	}
	s.mu.Lock()
	delete(s.applying, p.place)
	s.mu.Unlock()
	// The target is free by the time the client hears of the end.
	r.end(end)
	s.changed()
	s.forget(r, keepApply)
}

// Applies lists the applies under way in a workspace.
func (s *Service) Applies(workspaceID string) protocol.DeployApplies {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := protocol.DeployApplies{Applies: []protocol.DeployApply{}}
	for at, r := range s.applying {
		if at.workspaceID == workspaceID {
			out.Applies = append(out.Applies, r.apply)
		}
	}
	slices.SortFunc(out.Applies, func(a, b protocol.DeployApply) int { return strings.Compare(a.Target.Name, b.Target.Name) })
	return out
}

// Follow starts to read an apply from its beginning and returns the first part of it. ctx is only for that answer.
func (s *Service) Follow(ctx context.Context, req protocol.DeployFollowRequest) (protocol.DeployPart, error) {
	r, err := s.beginFollow(req)
	if err != nil {
		return protocol.DeployPart{}, err
	}
	return r.next(ctx, 0)
}

func (s *Service) beginFollow(req protocol.DeployFollowRequest) (*run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err := s.begunLocked(req.RunID, req); r != nil || err != nil {
		return r, err
	}
	apply := s.runs[req.ApplyID]
	if apply == nil || apply.place.workspaceID != req.WorkspaceID {
		return nil, errNotRunning
	}
	r := s.newRun(req.RunID, apply.title, req)
	s.runs[r.id] = r
	context.AfterFunc(r.ctx, func() {
		apply.unfollow(r)
		r.end(errStopped) // unless the apply ended before
		s.forget(r, keepApply)
	})
	apply.follow(r)
	return r, nil
}

// forget drops a run that ended after a while.
func (s *Service) forget(r *run, after time.Duration) {
	r.cancel(nil)
	time.AfterFunc(after, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.runs[r.id] == r {
			delete(s.runs, r.id)
		}
	})
}

// Logs starts to read an app's output and returns the first part of it. ctx is only for that answer.
func (s *Service) Logs(ctx context.Context, req protocol.DeployLogsRequest) (protocol.DeployPart, error) {
	var none protocol.DeployPart
	req.Since = req.Since.UTC() // so that the same request compares equal
	if r, err := s.begun(req.RunID, req); r != nil || err != nil {
		if err != nil {
			return none, err
		}
		return r.next(ctx, 0)
	}
	openCtx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	o, err := s.open(openCtx, req.DeployTargetRequest, "")
	if err != nil {
		return none, err
	}
	r, started, err := s.beginLogs(req)
	if err != nil {
		return none, err
	}
	if started {
		go s.readLogs(r, o, deployer.LogOptions{Follow: req.Follow, Since: req.Since})
	}
	return r.next(ctx, 0)
}

func (s *Service) beginLogs(req protocol.DeployLogsRequest) (r *run, started bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err := s.begunLocked(req.RunID, req); r != nil || err != nil {
		return r, false, err
	}
	if s.logs >= maxLogs {
		return nil, false, errors.New("too many logs are open")
	}
	r = s.newRun(req.RunID, "", req)
	s.runs[r.id] = r
	s.logs++
	s.running.Add(1)
	return r, true, nil
}

func (s *Service) readLogs(r *run, o *opened, options deployer.LogOptions) {
	defer s.running.Done()
	var failure error
	for line, err := range o.target.Logs(r.ctx, o.app.Name, options) {
		if err != nil {
			failure = err
			break
		}
		if !r.line(protocol.DeployLogLine{Time: line.Time, Instance: o.mask.line(line.Instance), Text: o.mask.output(line.Text)}) {
			break
		}
	}
	if r.ctx.Err() != nil {
		failure = context.Cause(r.ctx)
	}
	var end *protocol.DeployError
	if failure != nil {
		end = o.mask.wire(failure)
	}
	r.end(end)
	s.mu.Lock()
	s.logs--
	s.mu.Unlock()
	s.forget(r, keepLogs)
}

// Read returns the part of a run with that number, on whichever connection asks for it.
func (s *Service) Read(ctx context.Context, req protocol.DeployRunID) (protocol.DeployPart, error) {
	s.mu.Lock()
	r := s.runs[req.RunID]
	s.mu.Unlock()
	if r == nil {
		return protocol.DeployPart{}, errNotRunning
	}
	return r.next(ctx, req.Part)
}

// Cancel stops a run, whose end can still be read, or keeps it from starting.
func (s *Service) Cancel(runID string) {
	s.mu.Lock()
	r := s.runs[runID]
	if r == nil {
		for id, at := range s.cancelled {
			if time.Since(at) > keepCancelled {
				delete(s.cancelled, id)
			}
		}
		s.cancelled[runID] = time.Now()
	}
	s.mu.Unlock()
	if r != nil {
		r.cancel(errStopped)
	}
}
