//go:build !js

// Package deploytest has a deploy target for tests, which exists only in memory. Give it to a daemon with server.Options.DeployTarget.
package deploytest

import (
	"context"
	"fmt"
	"iter"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-deployer"
)

// Target answers with what its fields hold. Set them before the target is used.
type Target struct {
	// Err, unless nil, fails every request.
	Err error

	Current  deployer.Status
	Known    []deployer.Release
	Lines    []deployer.LogLine // with Follow, Logs then waits for the end of its context
	Changes  []deployer.Change
	Warnings []string
	// NotRunning is what a plan says about that.
	NotRunning bool
	// Foreign says that something else created the app, so that only the target of Adopt plans a deploy.
	Foreign bool
	// Planning, unless nil, runs before a plan is returned.
	Planning func(ctx context.Context)
	// Apply is what applying a plan does. nil makes the Changes one after another.
	Apply func(ctx context.Context, emit func(deployer.Event)) error

	mu      sync.Mutex
	planned []Plan
}

// Plan is a plan the target was asked for.
type Plan struct {
	App      deployer.App // only its Name for a rollback or a destroy
	Rollback string       // the release to go back to
	Destroy  bool
	Adopt    bool // the app may be taken over
}

var _ deployer.Target = (*Target)(nil)

// Planned returns the plans the target was asked for.
func (t *Target) Planned() []Plan {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.planned)
}

// Adopt returns the target as the daemon opens it for a plan that may take the app over.
func (t *Target) Adopt() deployer.Target { return adopting{t} }

type adopting struct{ *Target }

func (t adopting) Plan(ctx context.Context, app deployer.App) (*deployer.Plan, error) {
	return t.plan(ctx, Plan{App: app, Adopt: true})
}

func (t *Target) plan(ctx context.Context, p Plan) (*deployer.Plan, error) {
	t.mu.Lock()
	t.planned = append(t.planned, p)
	t.mu.Unlock()
	if t.Err != nil {
		return nil, t.Err
	}
	if t.Planning != nil {
		t.Planning(ctx)
	}
	if t.Foreign && !p.Adopt {
		return nil, fmt.Errorf("Deployment/%s: %w", p.App.Name, deployer.ErrAdoptable)
	}
	apply := t.Apply
	if apply == nil {
		apply = func(_ context.Context, emit func(deployer.Event)) error {
			for i, c := range t.Changes {
				emit(deployer.Event{Change: i, Done: true, Message: string(c.Action) + " " + c.Resource})
			}
			return nil
		}
	}
	made := deployer.NewPlan(t.Changes, t.Warnings, apply)
	made.NotRunning = t.NotRunning
	return made, nil
}

func (t *Target) Plan(ctx context.Context, app deployer.App) (*deployer.Plan, error) {
	return t.plan(ctx, Plan{App: app})
}

func (t *Target) PlanRollback(ctx context.Context, app, release string) (*deployer.Plan, error) {
	return t.plan(ctx, Plan{App: deployer.App{Name: app}, Rollback: release})
}

func (t *Target) PlanDestroy(ctx context.Context, app string) (*deployer.Plan, error) {
	return t.plan(ctx, Plan{App: deployer.App{Name: app}, Destroy: true})
}

func (t *Target) Status(context.Context, string) (deployer.Status, error) { return t.Current, t.Err }

func (t *Target) Releases(context.Context, string) ([]deployer.Release, error) {
	return t.Known, t.Err
}

func (t *Target) Logs(ctx context.Context, _ string, opts deployer.LogOptions) iter.Seq2[deployer.LogLine, error] {
	return func(yield func(deployer.LogLine, error) bool) {
		if t.Err != nil {
			yield(deployer.LogLine{}, t.Err)
			return
		}
		for _, line := range t.Lines {
			if !line.Time.Before(opts.Since) && !yield(line, nil) {
				return
			}
		}
		if opts.Follow {
			<-ctx.Done()
			yield(deployer.LogLine{}, ctx.Err())
		}
	}
}
