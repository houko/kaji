package state

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo-deployer/deployview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// deployReconnectWait is how long an apply waits for its connection to come back. The daemon goes on meanwhile.
	deployReconnectWait = 20 * time.Minute
	deployReconnectPoll = 100 * time.Millisecond
	// deployUnseenKept is how long the outcome of an apply nobody saw is kept, as its view goes on asking the platform for the state.
	deployUnseenKept = time.Hour
)

// DeployExample is a small project file, for one server with Docker.
const DeployExample = `app:
  name: web
  image: ghcr.io/acme/web:1.0.0
  port: 8080

targets:
  production:
    dockerhost:
      host: box.example.com
      user: deploy
      domains: [web.example.com]
`

// configureDeployPrompt asks a session to write the workspace's project file. It spells the format out, as the session may not know it.
const configureDeployPrompt = `Write ` + protocol.DeployFile + ` at the root of this workspace, so that I can deploy the project from Kaji's Deploy tab. The file has this form:

` + DeployExample + `
- Find out from the repository how the project is built into a container image, which port it listens on and which page says that it is up. Ask me for what you cannot find out, such as the image, the server and the domain. Do not invent them.
- app also takes healthPath, command, releaseCommand, env and secrets. command and releaseCommand are lists with one argument per element. releaseCommand runs once before each new version starts, such as to migrate a database, so it has to be safe to repeat. secrets lists only names: never write a value, a password or a token into the file. Tell me which ones to add under Secrets instead.
- Each target has exactly one of dockerhost (host, user, domains), fly (org, region, public), k8s (context, namespace), railway (project, environment) and argocd (repository, application). Use argocd if Argo CD deploys the app already: it changes only the image in the Git repository that Argo CD reads. Two targets need different names only if they are the same place: any two on Fly.io, the same Kubernetes context and namespace, the same Railway project and environment, or the same Docker server. Then set name on one of them. Otherwise leave name out, because a new name for an app that is deployed already makes a second one. With argocd, give each target its own application. https://nsgo.dev/deployer/docs/ lists every setting, and an unknown one is an error.

Do not deploy anything. I check the plan and apply it myself.`

// DeployPaneAvailable reports whether the open workspace has a Deploy tab (tracked): its daemon deploys, and lets this client change the workspace.
func (s *AppState) DeployPaneAvailable() bool {
	return s.SelectedWorkspaceID.Get() != "" && s.DeployAllowed()
}

// DeployAllowed is DeployPaneAvailable for any workspace of the host (tracked).
func (s *AppState) DeployAllowed() bool {
	info := s.ServerInfo.Get()
	return info.Features.Deploy && info.Access.Allows(protocol.PermWorkspaceWrite)
}

// ConfigureDeploy asks the session on screen, or a new one, to write the selected workspace's project file, and shows the conversation.
func (s *AppState) ConfigureDeploy() {
	s.ActivePane.Set(PaneChat)
	s.dispatchPrompt(configureDeployPrompt, nil, false, sendForeground)
}

// DeployState holds what the Deploy tabs show. A view's calls end with its scope, and that would stop an apply half way, so the views hang from the app and not from the tab: an apply goes on while its tab is closed, another workspace shows or the connection is away.
type DeployState struct {
	app *AppState
	// chosen are the targets the user picked since the app started. Nothing signs in at a platform before that, as the project file names the servers and may come from a stranger.
	chosen *core.Signal[map[DeployPlace]DeployChoice]
	views  *core.Signal[[]*DeployView]
	// offline is the text for a missing connection in the app's language, for the calls, which run off the graph's goroutine.
	offline atomic.Pointer[string]
}

// DeployPlace is a workspace on its host.
type DeployPlace struct{ HostID, WorkspaceID string }

// DeployChoice is a target as it was listed when the user picked it.
type DeployChoice struct {
	App string // what the app is called there
	protocol.DeployTarget
}

// DeployView is a target the app is connected to.
type DeployView struct {
	Model  *deployview.Model
	Choice DeployChoice

	deploys *DeployState
	place   DeployPlace
	scope   *core.Scope
	// unseen is set when an apply ended while the view was off screen.
	unseen *core.Signal[bool]
	// removed is set while the app does not know the host any more, so nothing waits for its connection.
	removed atomic.Bool
}

func newDeployState(cx *core.Scope, app *AppState) *DeployState {
	d := &DeployState{
		app:    app,
		chosen: core.NewSignalFunc(cx, map[DeployPlace]DeployChoice(nil), nil),
		views:  core.NewSignalFunc(cx, []*DeployView(nil), nil),
	}
	cx.Effect(func() {
		text := locales.DaemonNotConnected(cx)
		d.offline.Store(&text)
	})
	cx.Effect(d.keep)
	// A view that lost its connection would show the error until it asks again by itself.
	cx.Effect(func() {
		app.ConnGen.Get()
		cx.Untrack(func() {
			for _, v := range d.views.Get() {
				if v.place.HostID == app.ActiveHostID.Get() {
					v.Model.Refresh()
				}
			}
		})
	})
	return d
}

// Place is the selected workspace (tracked).
func (d *DeployState) Place() DeployPlace {
	return DeployPlace{d.app.ActiveHostID.Get(), d.app.SelectedWorkspaceID.Get()}
}

// Choose connects the selected workspace's tab to target of the app named app.
func (d *DeployState) Choose(app string, target protocol.DeployTarget) {
	d.choose(core.Untracked(d.app.Scope, d.Place), DeployChoice{app, target})
}

// Leave lets the user pick a target again.
func (d *DeployState) Leave() {
	next := maps.Clone(d.chosen.GetUntracked())
	delete(next, core.Untracked(d.app.Scope, d.Place))
	d.chosen.Set(next)
}

func (d *DeployState) choose(place DeployPlace, choice DeployChoice) {
	next := maps.Clone(d.chosen.GetUntracked())
	if next == nil {
		next = map[DeployPlace]DeployChoice{}
	}
	next[place] = choice
	d.chosen.Set(next)
}

// Shown is the view of the target picked in the selected workspace, nil until there is one (tracked).
func (d *DeployState) Shown() *DeployView {
	choice, ok := d.chosen.Get()[d.Place()]
	if !ok {
		return nil
	}
	return d.view(d.Place(), choice)
}

// Connected is the view of a target of the selected workspace, nil if the app is not connected to it (tracked).
func (d *DeployState) Connected(app string, target protocol.DeployTarget) *DeployView {
	return d.view(d.Place(), DeployChoice{app, target})
}

func (d *DeployState) view(place DeployPlace, choice DeployChoice) *DeployView {
	views := d.views.Get()
	if i := slices.IndexFunc(views, func(v *DeployView) bool { return v.place == place && v.Choice == choice }); i >= 0 {
		return views[i]
	}
	return nil
}

// Project reads the project file of the workspace at place. It may run off the graph's goroutine.
func (d *DeployState) Project(ctx context.Context, place DeployPlace) (protocol.DeployProject, error) {
	cl := d.app.HostClient(place.HostID)
	if cl == nil || !cl.Connected() {
		return protocol.DeployProject{}, errors.New(*d.offline.Load())
	}
	return cl.DeployProject(ctx, place.WorkspaceID)
}

// tabOpen reports whether the selected workspace has a Deploy tab or shows one (tracked).
func (d *DeployState) tabOpen() bool {
	return d.app.ActivePane.Get() == PaneDeploy || d.app.SplitPane.Get() == PaneDeploy || slices.Contains(d.app.OpenToolPanes.Get(), PaneDeploy)
}

// wants reports whether v is what the selected workspace's open tab shows (tracked).
func (d *DeployState) wants(v *DeployView) bool {
	choice, ok := d.chosen.Get()[v.place]
	return ok && choice == v.Choice && v.place == d.Place() && d.tabOpen()
}

// showing reports whether v is on screen (tracked).
func (d *DeployState) showing(v *DeployView) bool {
	app := d.app
	return d.wants(v) && app.ActiveNav.Get() == NavWorkspace && (app.ActivePane.Get() == PaneDeploy || app.SplitPane.Get() == PaneDeploy && !app.CompactLayout.Get())
}

// keep connects the target picked in the selected workspace while its tab is open, and ends the other views: at once, or once their apply is over and its outcome was seen.
func (d *DeployState) keep() {
	app := d.app
	place := d.Place()
	choice, picked := d.chosen.Get()[place]
	views := d.views.Get()
	next := make([]*DeployView, 0, len(views)+1)
	var over []*DeployView
	found := false
	for _, v := range views {
		v.removed.Store(v.place.HostID != place.HostID && !slices.ContainsFunc(app.Hosts.Get(), func(h HostEntry) bool { return h.ID == v.place.HostID }))
		if d.showing(v) {
			v.unseen.Set(false)
		}
		if !d.wants(v) && !v.Model.Applying() && !v.unseen.Get() {
			over = append(over, v)
			continue
		}
		next = append(next, v)
		found = found || v.place == place && v.Choice == choice
	}
	bind := picked && !found && d.tabOpen()
	if !bind && len(over) == 0 {
		return
	}
	app.Scope.Untrack(func() {
		if bind {
			next = append(next, d.bind(place, choice))
		}
		d.views.Set(next)
		for _, v := range over {
			v.scope.Dispose()
		}
	})
}

// Follow connects the workspace at place to the applies under way there that this app does not show yet, such as one from before it was started again. project is what the project file says now: an apply to a target that is another one by now is left out, as the view asks that target for its state.
func (d *DeployState) Follow(place DeployPlace, project protocol.DeployProject) {
	cl := d.app.HostClient(place.HostID)
	if cl == nil {
		return
	}
	ctx := d.app.Scope.Context()
	go func() {
		// Without an answer the tab is as it would be without an apply, and the next connection asks again.
		applies, err := cl.DeployApplies(ctx, place.WorkspaceID)
		if err != nil {
			return
		}
		applies = slices.DeleteFunc(applies, func(a protocol.DeployApply) bool {
			return a.Plan.App != project.AppName(a.Target) || !slices.Contains(project.Targets, a.Target)
		})
		d.app.Scope.Post(func() { d.app.Scope.Untrack(func() { d.follow(place, applies) }) })
	}()
}

func (d *DeployState) follow(place DeployPlace, applies []protocol.DeployApply) {
	views := slices.Clone(d.views.Get())
	bound := 0
	for _, a := range applies {
		choice := DeployChoice{a.Plan.App, a.Target}
		v := d.view(place, choice)
		if v == nil {
			v = d.bind(place, choice)
			views = append(views, v)
			bound++
		}
		if v.Model.Applying() {
			continue
		}
		kind := deployview.Deploy
		switch a.Plan.Kind {
		case protocol.DeployPlanRollback:
			kind = deployview.Rollback
		case protocol.DeployPlanDestroy:
			kind = deployview.Destroy
		}
		v.Model.Resume(kind, a.Release, v.watched(client.NewDeployFollowPlan(v.connect, place.WorkspaceID, a)))
	}
	if bound == 0 {
		return
	}
	d.views.Set(views)
	// Nobody has picked a target since the app started, and there is only one they can mean.
	if _, picked := d.chosen.Get()[place]; !picked && len(applies) == 1 {
		d.choose(place, DeployChoice{applies[0].Plan.App, applies[0].Target})
	}
}

// applying counts the applies this app shows on a host.
func (d *DeployState) applying(hostID string) (n int) {
	d.app.Scope.Untrack(func() {
		for _, v := range d.views.Get() {
			if v.place.HostID == hostID && v.Model.Applying() {
				n++
			}
		}
	})
	return n
}

func (d *DeployState) bind(place DeployPlace, choice DeployChoice) *DeployView {
	v := &DeployView{Choice: choice, deploys: d, place: place}
	// The effect that keeps the views runs again and again, so the scope hangs from the app's.
	d.app.Scope.Run(func() { v.scope = d.app.Scope.Child() })
	v.scope.Run(func() { v.unseen = core.NewSignal(v.scope, false) })
	v.Model = deployview.Bind(v.scope, &deployTarget{client.NewDeployTarget(v.connect, place.WorkspaceID, choice.DeployTarget), v}, deployer.App{Name: choice.App})
	v.Model.Destination = choice.Destination
	v.Model.TakeOver = func(context.Context) (deployer.Target, error) {
		return &deployTarget{client.NewDeployTakeOver(v.connect, place.WorkspaceID, choice.DeployTarget), v}, nil
	}
	return v
}

// connect finds the connection to the view's host, never one to another host the app turned to. One that was lost during an apply or logs is waited for.
func (v *DeployView) connect(ctx context.Context, lost *client.Client) (*client.Client, error) {
	app := v.deploys.app
	usable := func() *client.Client {
		if cl := app.HostClient(v.place.HostID); cl != nil && cl != lost && cl.Connected() {
			return cl
		}
		return nil
	}
	if cl := usable(); cl != nil {
		return cl, nil
	}
	if lost != nil {
		ctx, cancel := context.WithTimeout(ctx, deployReconnectWait)
		defer cancel()
		tick := time.NewTicker(deployReconnectPoll)
		defer tick.Stop()
		for ctx.Err() == nil && !v.removed.Load() && !app.Scope.Disposed() {
			select {
			case <-tick.C:
				if cl := usable(); cl != nil {
					return cl, nil
				}
			case <-ctx.Done():
			}
		}
	}
	return nil, errors.New(*v.deploys.offline.Load())
}

// ended tells the user how an apply ended that they are not looking at.
func (v *DeployView) ended(err error) {
	d, app := v.deploys, v.deploys.app
	notStopped := errors.Is(err, client.ErrDeployNotStopped)
	if showing := core.Untracked(app.Scope, func() bool { return d.showing(v) }); !showing {
		v.unseen.Set(true)
		v.scope.AfterFunc(deployUnseenKept, func() { v.unseen.Set(false) })
	} else if !notStopped { // the panel's headline says that it was stopped
		return
	}
	toast := ui.ToastContent{Title: locales.DeployApplied(app.Scope), Description: v.Choice.App + " · " + v.Choice.Name}
	if notStopped {
		toast.Type, toast.Title = ui.ToastError, locales.DeployNotStopped(app.Scope)
		toast.Description += "\n" + locales.DeployNotStoppedDetail(app.Scope)
	} else if errors.Is(err, deployer.ErrPending) {
		toast.Title = locales.DeployPending(app.Scope)
		// Apply puts the changes it made around the reason.
		if made, ok := errors.AsType[*deployer.ApplyError](err); ok {
			err = made.Err
		}
		toast.Description += "\n" + strings.TrimSuffix(err.Error(), ": "+deployer.ErrPending.Error())
	} else if err != nil {
		toast.Type, toast.Title = ui.ToastError, locales.DeployNotApplied(app.Scope)
		// Stopped by the user, who knows why.
		if !errors.Is(err, context.Canceled) {
			toast.Description += "\n" + err.Error()
		}
	}
	toast.OnPress = func() {
		if v.place.HostID == app.ActiveHostID.GetUntracked() {
			d.choose(v.place, v.Choice)
			app.OpenWorkspacePane(v.place.WorkspaceID, PaneDeploy)
		}
	}
	app.Toasts.Show(toast)
}

// deployTarget is a target whose applies end only when the user stops them.
type deployTarget struct {
	deployer.Target
	view *DeployView
}

func (t *deployTarget) Plan(ctx context.Context, app deployer.App) (*deployer.Plan, error) {
	return t.watched(t.Target.Plan(ctx, app))
}

func (t *deployTarget) PlanRollback(ctx context.Context, app, release string) (*deployer.Plan, error) {
	return t.watched(t.Target.PlanRollback(ctx, app, release))
}

func (t *deployTarget) PlanDestroy(ctx context.Context, app string) (*deployer.Plan, error) {
	return t.watched(t.Target.PlanDestroy(ctx, app))
}

func (t *deployTarget) watched(p *deployer.Plan, err error) (*deployer.Plan, error) {
	if err != nil {
		return nil, err
	}
	return t.view.watched(p), nil
}

// watched is a plan whose apply ends only when the user stops it, and whose end the user hears of.
func (v *DeployView) watched(p *deployer.Plan) *deployer.Plan {
	out := deployer.NewPlan(p.Changes, p.Warnings, func(ctx context.Context, emit func(deployer.Event)) error {
		run, stop := context.WithCancel(context.WithoutCancel(ctx))
		defer stop()
		// ctx ends when the user presses Stop and also when the app quits, which leaves the deploy to a daemon that goes on. By then the view's scope takes no more work. The daemon that ends with the app stops the deploy, so the user is asked before (DeploysStoppedByQuit).
		defer context.AfterFunc(ctx, func() { v.scope.Post(stop) })()
		err := p.Apply(run, emit)
		// Ahead of the model's own end, which lets go of a view nobody looks at.
		v.scope.Post(func() { v.ended(err) })
		// The plan around this one says itself what was done until then.
		if failed, ok := errors.AsType[*deployer.ApplyError](err); ok {
			return failed.Err
		}
		return err
	})
	out.NotRunning = p.NotRunning
	return out
}
