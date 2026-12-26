package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo-deployer"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// deployCallLimit is longer than the daemon waits for a platform.
	deployCallLimit = 150 * time.Second
	// deployPlanLimit is that for a plan. With Argo CD the daemon has to fetch a repository first.
	deployPlanLimit = 17 * time.Minute
	// deployStopLimit is how long an apply that was stopped has to say what it did until then.
	deployStopLimit = 20 * time.Second
	// deployToldLimit is how long the daemon has to answer that it stops a run. Without an answer the connection may be dead, and nobody noticed yet.
	deployToldLimit = 5 * time.Second
	// deployReachLimit is how long a stop tries to reach the daemon.
	deployReachLimit = 20 * time.Minute
)

// ErrDeployNotStopped is how an apply ends that was to stop, if the daemon could not be told or did not say that it has stopped.
var ErrDeployNotStopped = errors.New("the daemon did not confirm that it stopped, so it may still make the changes")

// deploySentinels are the deployer's errors by the code they cross the wire as. A plan that expired is out of date as well, and the way on is the same.
var deploySentinels = map[string]error{
	protocol.DeployErrStale:       deployer.ErrStale,
	protocol.DeployErrPlanExpired: deployer.ErrStale,
	protocol.DeployErrNotOwned:    deployer.ErrNotOwned,
	protocol.DeployErrAdoptable:   deployer.ErrAdoptable,
	protocol.DeployErrUnhealthy:   deployer.ErrUnhealthy,
	protocol.DeployErrCommand:     deployer.ErrReleaseCommand,
	protocol.DeployErrPending:     deployer.ErrPending,
	protocol.DeployErrPlanUsed:    deployer.ErrPlanUsed,
	protocol.DeployErrNoRelease:   deployer.ErrNoRelease,
}

// deployFailure is a *protocol.DeployError that also is one of the deployer's errors.
type deployFailure struct {
	*protocol.DeployError
	sentinel error
}

func (e *deployFailure) Unwrap() []error { return []error{e.DeployError, e.sentinel} }

func deployError(e *protocol.DeployError) error {
	if sentinel := deploySentinels[e.Code]; sentinel != nil {
		return &deployFailure{e, sentinel}
	}
	return e
}

func deployCall[T any](ctx context.Context, limit time.Duration, c *Client, msgType string, req any) (out T, err error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err = c.Call(ctx, msgType, req, &out)
	return out, err
}

// DeployProject returns the deploy targets of a workspace.
func (c *Client) DeployProject(ctx context.Context, workspaceID string) (protocol.DeployProject, error) {
	return deployCall[protocol.DeployProject](ctx, deployCallLimit, c, protocol.MsgDeployProjectReq, protocol.DeployProjectRequest{WorkspaceID: workspaceID})
}

// DeployStatus returns what runs on a target.
func (c *Client) DeployStatus(ctx context.Context, req protocol.DeployTargetRequest) (protocol.DeployStatus, error) {
	return deployCall[protocol.DeployStatus](ctx, deployCallLimit, c, protocol.MsgDeployStatusReq, req)
}

// DeployReleases lists the releases of a target, newest first.
func (c *Client) DeployReleases(ctx context.Context, req protocol.DeployTargetRequest) ([]protocol.DeployRelease, error) {
	out, err := deployCall[protocol.DeployReleases](ctx, deployCallLimit, c, protocol.MsgDeployReleasesReq, req)
	return out.Releases, err
}

// DeployPlan makes a plan and changes nothing. The daemon keeps it for DeployApplyOver.
func (c *Client) DeployPlan(ctx context.Context, req protocol.DeployPlanRequest) (protocol.DeployPlan, error) {
	return deployCall[protocol.DeployPlan](ctx, deployPlanLimit, c, protocol.MsgDeployPlanReq, req)
}

// DeployApplies lists the applies under way in a workspace, whoever started them. NewDeployFollowPlan reads one.
func (c *Client) DeployApplies(ctx context.Context, workspaceID string) ([]protocol.DeployApply, error) {
	out, err := deployCall[protocol.DeployApplies](ctx, deployCallLimit, c, protocol.MsgDeployAppliesReq, protocol.DeployProjectRequest{WorkspaceID: workspaceID})
	return out.Applies, err
}

// deployRun reads a run of the daemon to its end, over as many connections as that takes.
type deployRun struct {
	cl      *Client
	connect GitHostConnect
	id      string
	// apply is the run that a stop ends: this one, or the one it follows.
	apply string
	// lost is set once there is no connection to be had.
	lost bool
	// ended is set once the daemon said how the run ended.
	ended bool
}

// next asks for a part until it has the answer. Asking again is safe, as the daemon neither starts a run twice nor forgets the last part.
func (r *deployRun) next(ctx context.Context, msgType string, req any) (protocol.DeployPart, error) {
	return r.ask(ctx, deployCallLimit, msgType, req)
}

// ask is next with a limit for one try.
func (r *deployRun) ask(ctx context.Context, limit time.Duration, msgType string, req any) (protocol.DeployPart, error) {
	for {
		part, err := deployCall[protocol.DeployPart](ctx, limit, r.cl, msgType, req)
		switch {
		case err == nil || ctx.Err() != nil:
			return part, err
		case errors.Is(err, context.DeadlineExceeded):
		case errors.Is(err, ErrConnectionLost):
			next, err := r.cl.reconnected(ctx, r.connect)
			if err != nil {
				r.lost = true
				return part, err
			}
			r.cl = next
		default:
			return part, err
		}
	}
}

// read hands every part to take, until that returns false, and returns the error the run ended with.
func (r *deployRun) read(ctx context.Context, part protocol.DeployPart, received int, take func(protocol.DeployPart) bool) (int, error) {
	for {
		if !take(part) {
			return received, nil
		}
		if part.Done {
			r.ended = true
			if part.Error != nil {
				return received, deployError(part.Error)
			}
			return received, nil
		}
		var err error
		if part, err = r.next(ctx, protocol.MsgDeployReadReq, protocol.DeployRunID{RunID: r.id, Part: received}); err != nil {
			return received, err
		}
		received++
	}
}

// stop ends the run although ctx, which it was read in, has ended. It tells the daemon until that answers, on the next connection if this one is lost.
func (r *deployRun) stop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deployReachLimit)
	defer cancel()
	_, err := r.ask(ctx, deployToldLimit, protocol.MsgDeployCancelReq, protocol.DeployRunID{RunID: r.apply})
	return err
}

// DeployApplyOver makes the changes of a plan and calls emit for each event, never concurrently. req.RunID is chosen here.
//
// The daemon goes on when the connection is lost, and the rest is read on the next one that connect finds. Once ctx ends, the daemon stops where it is, and what it did until then is still emitted. This returns once it has stopped, which takes as long as the daemon cannot be reached, or with ErrDeployNotStopped. If connect gives up before, the deploy goes on without a reader, and the error says so.
func DeployApplyOver(ctx context.Context, connect GitHostConnect, req protocol.DeployApplyRequest, emit func(protocol.DeployEvent)) error {
	req.RunID = uuid.NewString()
	return (&deployRun{connect: connect, id: req.RunID, apply: req.RunID}).events(ctx, protocol.MsgDeployApplyReq, req, emit)
}

// DeployFollowOver is DeployApplyOver for an apply that runs already, as DeployApplies listed it. It emits also what happened before, and ends the apply once ctx ends.
func DeployFollowOver(ctx context.Context, connect GitHostConnect, workspaceID, applyID string, emit func(protocol.DeployEvent)) error {
	req := protocol.DeployFollowRequest{WorkspaceID: workspaceID, ApplyID: applyID, RunID: uuid.NewString()}
	return (&deployRun{connect: connect, id: req.RunID, apply: applyID}).events(ctx, protocol.MsgDeployFollowReq, req, emit)
}

// events begins the run with req and emits the events until the apply has ended, which it does once ctx ends.
func (r *deployRun) events(ctx context.Context, msgType string, req any, emit func(protocol.DeployEvent)) error {
	var err error
	if r.cl, err = r.connect(ctx, nil); err != nil {
		return err
	}
	take := func(part protocol.DeployPart) bool {
		for _, e := range part.Events {
			emit(e)
		}
		return true
	}
	received := 0
	part, err := r.next(ctx, msgType, req)
	if err == nil {
		received, err = r.read(ctx, part, 1, take)
	}
	switch {
	case err == nil || r.ended || ctx.Err() == nil && !r.lost:
		return err
	case ctx.Err() == nil:
		return fmt.Errorf("lost the connection to the daemon, which finishes the deploy if it still runs; check the status before you deploy again: %w", err)
	}
	r.lost = false // as connect also gave up if ctx ended while it waited
	if err := r.stop(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrDeployNotStopped, err)
	}
	rest, cancel := context.WithTimeout(context.WithoutCancel(ctx), deployStopLimit)
	defer cancel()
	// The part after the last received one is asked for again, as its answer was cut off.
	part, err = r.next(rest, protocol.MsgDeployReadReq, protocol.DeployRunID{RunID: r.id, Part: received})
	if err == nil {
		_, err = r.read(rest, part, received+1, take)
	}
	switch {
	case r.ended:
		// It may have ended by itself just before.
		return err
	case rest.Err() != nil || r.lost:
		return ErrDeployNotStopped
	}
	// The daemon was told before the run began, and does not begin it any more.
	return ctx.Err()
}

// DeployLogsOver yields the output of the app on a target. req.RunID is chosen here. A lost connection is continued on the next one that connect finds.
func DeployLogsOver(ctx context.Context, connect GitHostConnect, req protocol.DeployLogsRequest) iter.Seq2[protocol.DeployLogLine, error] {
	return func(yield func(protocol.DeployLogLine, error) bool) {
		cl, err := connect(ctx, nil)
		if err != nil {
			yield(protocol.DeployLogLine{}, err)
			return
		}
		req.RunID = uuid.NewString()
		r := &deployRun{cl: cl, connect: connect, id: req.RunID}
		ended, wanted := false, true
		part, err := r.next(ctx, protocol.MsgDeployLogsReq, req)
		if err == nil {
			_, err = r.read(ctx, part, 1, func(part protocol.DeployPart) bool {
				ended = part.Done
				for _, line := range part.Lines {
					if wanted = yield(line, nil); !wanted {
						return false
					}
				}
				return true
			})
		}
		if !ended && !r.lost {
			// Logs that nobody reads end by themselves, so telling the daemon once is enough.
			_, _ = deployCall[struct{}](context.WithoutCancel(ctx), deployToldLimit, r.cl, protocol.MsgDeployCancelReq, protocol.DeployRunID{RunID: r.id})
		}
		if err != nil && wanted {
			yield(protocol.DeployLogLine{}, err)
		}
	}
}

// deployTarget is a target of a workspace that the daemon deploys to.
type deployTarget struct {
	connect     GitHostConnect
	workspaceID string
	target      protocol.DeployTarget
	adopt       bool // a deploy may take over an app that something else created
}

// NewDeployTarget returns a target of a workspace as DeployProject listed it, for code that works with the deployer's interface. connect finds the connection for every call, and the next one if it is lost during an apply or logs.
//
// The project file on the daemon's machine decides everything but the image, so of an App only Name and Image are taken; an empty Image is that of the file. Plans for another destination than the one listed are refused, since that is what a person was shown.
func NewDeployTarget(connect GitHostConnect, workspaceID string, target protocol.DeployTarget) deployer.Target {
	return &deployTarget{connect: connect, workspaceID: workspaceID, target: target}
}

// NewDeployTakeOver is NewDeployTarget for one that a deploy may take over although something else created it, which is what [deployer.ErrAdoptable] asks for. Use it for that plan only.
func NewDeployTakeOver(connect GitHostConnect, workspaceID string, target protocol.DeployTarget) deployer.Target {
	return &deployTarget{connect: connect, workspaceID: workspaceID, target: target, adopt: true}
}

// DeployTarget is NewDeployTarget on this connection alone.
func (c *Client) DeployTarget(workspaceID string, target protocol.DeployTarget) deployer.Target {
	return NewDeployTarget(func(_ context.Context, lost *Client) (*Client, error) {
		if lost != nil {
			return nil, ErrConnectionLost
		}
		return c, nil
	}, workspaceID, target)
}

func (t *deployTarget) request(app string) protocol.DeployTargetRequest {
	return protocol.DeployTargetRequest{WorkspaceID: t.workspaceID, Target: t.target.Name, App: app}
}

func (t *deployTarget) Plan(ctx context.Context, app deployer.App) (*deployer.Plan, error) {
	if app.Env != nil || app.Secrets != nil || app.Command != nil || app.ReleaseCommand != nil || app.Port != 0 || app.HealthPath != "" || app.Replicas != nil {
		return nil, errors.New("only the image can be chosen here; everything else is in " + protocol.DeployFile)
	}
	req := protocol.DeployPlanRequest{DeployTargetRequest: t.request(app.Name), Kind: protocol.DeployPlanDeploy, Image: app.Image}
	if t.adopt {
		req.Adopt = app.Name
	}
	return t.plan(ctx, req)
}

func (t *deployTarget) PlanRollback(ctx context.Context, app, release string) (*deployer.Plan, error) {
	return t.plan(ctx, protocol.DeployPlanRequest{DeployTargetRequest: t.request(app), Kind: protocol.DeployPlanRollback, Release: release})
}

func (t *deployTarget) PlanDestroy(ctx context.Context, app string) (*deployer.Plan, error) {
	return t.plan(ctx, protocol.DeployPlanRequest{DeployTargetRequest: t.request(app), Kind: protocol.DeployPlanDestroy})
}

func (t *deployTarget) plan(ctx context.Context, req protocol.DeployPlanRequest) (*deployer.Plan, error) {
	cl, err := t.connect(ctx, nil)
	if err != nil {
		return nil, err
	}
	p, err := cl.DeployPlan(ctx, req)
	if err != nil {
		return nil, err
	}
	if t.target.Destination != "" && p.Destination != t.target.Destination {
		return nil, fmt.Errorf("%s now deploys to %s and not to %s: open it again", t.target.Name, p.Destination, t.target.Destination)
	}
	apply := protocol.DeployApplyRequest{WorkspaceID: req.WorkspaceID, Target: req.Target, PlanID: p.ID}
	return deployPlan(p, func(ctx context.Context, emit func(protocol.DeployEvent)) error {
		return DeployApplyOver(ctx, t.connect, apply, emit)
	}), nil
}

// NewDeployFollowPlan returns the plan of an apply that DeployApplies listed. Applying it starts nothing: it follows the apply from its beginning, and stops it once its context ends.
func NewDeployFollowPlan(connect GitHostConnect, workspaceID string, a protocol.DeployApply) *deployer.Plan {
	return deployPlan(a.Plan, func(ctx context.Context, emit func(protocol.DeployEvent)) error {
		return DeployFollowOver(ctx, connect, workspaceID, a.RunID, emit)
	})
}

func deployPlan(p protocol.DeployPlan, apply func(context.Context, func(protocol.DeployEvent)) error) *deployer.Plan {
	changes := make([]deployer.Change, 0, len(p.Changes))
	for _, c := range p.Changes {
		change := deployer.Change{Action: deployer.Action(c.Action), Resource: c.Resource, Native: json.RawMessage(c.Native)}
		for _, f := range c.Fields {
			change.Fields = append(change.Fields, deployer.FieldChange{Path: f.Path, Old: f.Old, New: f.New, Drift: f.Drift})
		}
		changes = append(changes, change)
	}
	plan := deployer.NewPlan(changes, p.Warnings, func(ctx context.Context, emit func(deployer.Event)) error {
		return apply(ctx, func(e protocol.DeployEvent) {
			emit(deployer.Event{Time: e.Time, Change: e.Change, Done: e.Done, Undone: e.Undone, Message: e.Message})
		})
	})
	plan.NotRunning = p.NotRunning
	return plan
}

func (t *deployTarget) Status(ctx context.Context, app string) (deployer.Status, error) {
	cl, err := t.connect(ctx, nil)
	if err != nil {
		return deployer.Status{}, err
	}
	s, err := cl.DeployStatus(ctx, t.request(app))
	return deployer.Status{
		State: deployer.State(s.State), Release: s.Release, Image: s.Image, Ready: s.Ready, Wanted: s.Wanted,
		URLs: s.URLs, Problems: s.Problems, NewerFailed: s.NewerFailed,
	}, err
}

func (t *deployTarget) Releases(ctx context.Context, app string) ([]deployer.Release, error) {
	cl, err := t.connect(ctx, nil)
	if err != nil {
		return nil, err
	}
	releases, err := cl.DeployReleases(ctx, t.request(app))
	out := make([]deployer.Release, 0, len(releases))
	for _, r := range releases {
		out = append(out, deployer.Release(r))
	}
	return out, err
}

func (t *deployTarget) Logs(ctx context.Context, app string, opts deployer.LogOptions) iter.Seq2[deployer.LogLine, error] {
	return func(yield func(deployer.LogLine, error) bool) {
		req := protocol.DeployLogsRequest{DeployTargetRequest: t.request(app), Follow: opts.Follow, Since: opts.Since}
		for line, err := range DeployLogsOver(ctx, t.connect, req) {
			if !yield(deployer.LogLine(line), err) {
				return
			}
		}
	}
}
