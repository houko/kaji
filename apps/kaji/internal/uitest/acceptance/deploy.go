//go:build !js

package acceptance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/deploy/deploytest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const deployFile = `app: {name: storefront, image: "ghcr.io/acme/storefront:2.4.0", port: 8080}
targets:
  production: {dockerhost: {host: shop.example.com, user: deploy, domains: [shop.example.com]}}
  staging: {k8s: {context: staging, namespace: storefront}}
`

// deployApp is the app on two workspaces with a project file, on a daemon whose targets are all target.
type deployApp struct {
	*nsgotest.App
	st     *state.AppState
	daemon *server.Daemon
	target *deploytest.Target
	// opened counts what the daemon asked of a target.
	opened atomic.Int64
	dirs   []string
	ids    []string
}

func newDeployTarget() *deploytest.Target {
	at := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	return &deploytest.Target{
		Current: deployer.Status{State: deployer.Running, Release: "v7", Image: "ghcr.io/acme/storefront:2.3.1", Ready: 2, Wanted: 2, URLs: []string{"https://shop.example.com"}},
		Known: []deployer.Release{
			{ID: "v7", Image: "ghcr.io/acme/storefront:2.3.1", Time: at, Current: true, Healthy: true},
			{ID: "v6", Image: "ghcr.io/acme/storefront:2.3.0", Time: at.Add(-48 * time.Hour), Healthy: true},
		},
		Changes: []deployer.Change{
			{Action: deployer.Update, Resource: "container/storefront", Fields: []deployer.FieldChange{
				{Path: "image", Old: "ghcr.io/acme/storefront:2.3.1", New: "ghcr.io/acme/storefront:2.4.0"},
				{Path: "env.LOG_LEVEL", Old: "debug", New: "info", Drift: true},
			}},
			{Action: deployer.Create, Resource: "route/shop.example.com"},
		},
		Warnings: []string{"The old container stops only once the new one is healthy."},
	}
}

func startDeployApp(t *testing.T, target *deploytest.Target, files []string, opts ...nsgotest.Option) *deployApp {
	t.Helper()
	t.Setenv("PATH", os.Getenv("PATH")) // the daemon extends it
	a := &deployApp{target: target}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", DeployTarget: func(string, string) deployer.Target {
		a.opened.Add(1)
		return target
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	a.daemon = d
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i, file := range files {
		title := []string{"storefront", "billing"}[i]
		dir := filepath.Join(t.TempDir(), title)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		fixture.RunGitT(t, dir, "init", "-q", "-b", "main")
		if file != "" {
			if err := os.WriteFile(filepath.Join(dir, protocol.DeployFile), []byte(file), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		a.dirs, a.ids = append(a.dirs, dir), append(a.ids, created.Workspace.ID)
	}
	a.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto}) // as shell.RootWithOptions does
		a.st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: a.st}
	}, append([]nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil)}, opts...)...)
	a.WaitFor("id:kaji-root", 8*time.Second)
	fixture.WaitState(t, a.App, 15*time.Second, func() bool {
		return a.st.ConnStatus.GetUntracked() == "connected" && len(a.st.Workspaces.GetUntracked()) >= len(files) && a.st.ServerInfo.GetUntracked().Features.Deploy
	})
	a.open(a.ids[0])
	return a
}

// open selects a workspace.
func (a *deployApp) open(id string) {
	a.Post(func() { a.st.OpenWorkspacePane(id, state.PaneChat) })
	a.WaitFor("id:workspace-surface", 5*time.Second)
}

func (a *deployApp) plan() {
	a.WaitFor("id:deploy-target-production", 10*time.Second)
	a.Press("id:deploy-target-production")
	a.WaitFor("id:pane-deploy >> id:deployview", 5*time.Second)
	a.WaitFor("id:deployview >> id:facts", 10*time.Second)
	a.Press("id:review-changes")
	a.WaitFor("id:apply", 10*time.Second)
	a.Settle()
}

// heldApply is an apply that ends when the test says so or when it is stopped.
type heldApply struct {
	started, finish, stopped chan struct{}
}

func holdApply(target *deploytest.Target) *heldApply {
	h := &heldApply{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	target.Apply = func(ctx context.Context, emit func(deployer.Event)) error {
		emit(deployer.Event{Change: 0, Done: true, Message: "started the new container"})
		close(h.started)
		select {
		case <-h.finish:
			emit(deployer.Event{Change: 1, Done: true, Message: "traffic goes to the new container"})
			return nil
		case <-ctx.Done():
			close(h.stopped)
			return ctx.Err()
		}
	}
	return h
}

// arrives waits for c while the app goes on, as a stop reaches the daemon only through the app's own goroutine.
func (a *deployApp) arrives(t *testing.T, what string, c <-chan struct{}) {
	t.Helper()
	if !fixture.Poll(15*time.Second, func() bool {
		a.Settle()
		select {
		case <-c:
			return true
		default:
			return false
		}
	}) {
		t.Fatalf("%s did not happen", what)
	}
}

// AcceptDeploy opens the Deploy tab, which asks nothing of a platform until a target is picked, reads a plan and applies it, and leaves one target for another.
func AcceptDeploy(t *testing.T) {
	target := newDeployTarget()
	held := holdApply(target)
	a := startDeployApp(t, target, []string{deployFile})
	fixture.ShowDocument(a.App, "deploy")
	a.WaitFor("id:deploy-target-production", 10*time.Second)
	a.WaitFor("id:deploy-target-staging", time.Second)
	a.Advance(time.Minute)
	if n := a.opened.Load(); n != 0 {
		t.Fatalf("the daemon asked a target %d times before the user picked one", n)
	}
	a.Screenshot("deploy/01-targets")

	a.plan()
	a.WaitFor("id:changes >> text:/2.4.0/", time.Second)
	if got := a.Find("id:destination").Text; got != "Docker on deploy@shop.example.com:22" {
		t.Errorf("beside Apply stands %q", got)
	}
	a.Screenshot("deploy/02-plan")
	a.Press("id:apply")
	a.arrives(t, "the apply", held.started)
	a.WaitFor("text:started the new container", 10*time.Second)
	a.Screenshot("deploy/03-applying")
	close(held.finish)
	a.WaitFor("text:Deployed and healthy", 10*time.Second)
	a.Screenshot("deploy/04-applied")
	if planned := target.Planned(); len(planned) != 1 || planned[0].App.Image != "ghcr.io/acme/storefront:2.4.0" {
		t.Errorf("the target planned %+v", planned)
	}

	a.Press("id:deploy-change-target")
	a.WaitFor("id:deploy-targets", 3*time.Second)
	a.Press("id:deploy-target-staging")
	a.WaitFor("id:deploy-change-target >> text:/^staging$/", 3*time.Second)
	a.WaitFor("id:review-changes", 5*time.Second)
}

// AcceptDeployGoesOn closes the tab during an apply, turns to another workspace and loses the connection. The apply goes on, its end is told in a toast, and that leads back to its outcome.
func AcceptDeployGoesOn(t *testing.T) {
	target := newDeployTarget()
	held := holdApply(target)
	a := startDeployApp(t, target, []string{deployFile, deployFile})
	fixture.ShowDocument(a.App, "deploy")
	a.plan()
	a.Press("id:apply")
	a.arrives(t, "the apply", held.started)
	a.Press("id:tab-close-deploy")
	a.WaitForGone("id:tab-deploy", 3*time.Second)
	a.open(a.ids[1])
	a.Post(func() { a.st.OpenPane(state.PaneDeploy) })
	// The other workspace has a target of the same name, which nobody picked.
	a.WaitFor("id:deploy-target-production", 10*time.Second)
	if a.Exists("id:deployview") {
		t.Fatal("the other workspace shows the first one's deploy")
	}

	lost := a.st.Client()
	a.Post(a.st.Reconnect)
	a.WaitUntil(20*time.Second, func() bool {
		cl := a.st.Client()
		return cl != nil && cl != lost && !lost.Connected()
	})
	select {
	case <-held.stopped:
		t.Fatal("the apply was stopped")
	case <-time.After(300 * time.Millisecond):
	}
	close(held.finish)
	a.WaitFor("text:Changes applied", 15*time.Second)
	a.Press("text:Changes applied")
	a.WaitFor("id:pane-deploy >> text:Deployed and healthy", 5*time.Second)
	if got := fixture.ReadState(a.App, a.st.SelectedWorkspaceID.GetUntracked); got != a.ids[0] {
		t.Fatalf("the toast leads to workspace %s, want %s", got, a.ids[0])
	}
	a.WaitFor("text:traffic goes to the new container", 3*time.Second)
}

// AcceptDeployFound opens the Deploy tab while a deploy runs that this app did not start, as after a restart of the app. The tab shows how far it is, to its end or to a stop.
func AcceptDeployFound(t *testing.T) {
	found := func(t *testing.T) (*deployApp, *heldApply) {
		t.Helper()
		target := newDeployTarget()
		held := holdApply(target)
		a := startDeployApp(t, target, []string{deployFile})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cl := fixture.DialTestDaemon(t, a.daemon)
		p, err := cl.DeployPlan(ctx, protocol.DeployPlanRequest{DeployTargetRequest: protocol.DeployTargetRequest{WorkspaceID: a.ids[0], Target: "production"}, Kind: protocol.DeployPlanDeploy})
		if err != nil {
			t.Fatal(err)
		}
		if err := cl.Call(ctx, protocol.MsgDeployApplyReq, protocol.DeployApplyRequest{WorkspaceID: a.ids[0], Target: "production", PlanID: p.ID, RunID: "elsewhere"}, nil); err != nil {
			t.Fatal(err)
		}
		a.arrives(t, "the apply", held.started)
		fixture.ShowDocument(a.App, "deploy")
		a.WaitFor("id:deployview >> id:stop", 15*time.Second)
		a.WaitFor("text:started the new container", 5*time.Second)
		a.WaitFor("id:deploy-change-target >> text:/^production$/", 3*time.Second)
		return a, held
	}
	t.Run("end", func(t *testing.T) {
		a, held := found(t)
		a.Settle()
		a.Screenshot("deploy/08-found")
		// The list of targets stays reachable during it.
		a.Press("id:deploy-change-target")
		a.WaitFor("id:deploy-targets", 3*time.Second)
		// Reading the project file again asks for running deploys again.
		if err := os.WriteFile(filepath.Join(a.dirs[0], protocol.DeployFile), []byte(deployFile+"  preview: {k8s: {context: preview, namespace: storefront}}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		a.WaitFor("id:deploy-target-preview", 20*time.Second)
		a.Settle()
		if a.Exists("id:deployview") {
			t.Fatal("the running deploy took the list of targets away")
		}
		a.Press("id:deploy-target-production")
		a.WaitFor("id:deployview >> id:stop", 5*time.Second)
		close(held.finish)
		a.WaitFor("text:Deployed and healthy", 10*time.Second)
		a.WaitFor("text:traffic goes to the new container", 3*time.Second)
	})
	t.Run("stop", func(t *testing.T) {
		a, held := found(t)
		a.Press("id:stop")
		a.arrives(t, "the stop", held.stopped)
		a.WaitFor("id:plan-again", 10*time.Second)
	})
}

// AcceptDeployStops stops an apply, which ends it on the daemon as well. The app quitting does not, and it asks first if the daemon would end with it.
func AcceptDeployStops(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		target := newDeployTarget()
		held := holdApply(target)
		a := startDeployApp(t, target, []string{deployFile})
		fixture.ShowDocument(a.App, "deploy")
		a.plan()
		a.Press("id:apply")
		a.arrives(t, "the apply", held.started)
		a.WaitFor("id:stop", 5*time.Second)
		a.Press("id:stop")
		a.arrives(t, "the stop", held.stopped)
		a.WaitFor("id:plan-again", 10*time.Second)
	})
	t.Run("quit asks", func(t *testing.T) {
		if !fixture.Headless() {
			t.Skip("the test cannot quit the app it runs in")
		}
		target := newDeployTarget()
		held := holdApply(target)
		a := startDeployApp(t, target, []string{deployFile})
		a.Post(func() { a.st.Lifecycle.Mode.Set(string(localdaemon.ModeManaged)) })
		a.RequestQuit(false)
		if a.Quits != 1 {
			t.Fatalf("a quit with nothing running was held (%d quits)", a.Quits)
		}
		fixture.ShowDocument(a.App, "deploy")
		a.plan()
		a.Press("id:apply")
		a.arrives(t, "the apply", held.started)
		a.RequestQuit(false)
		a.WaitFor("id:quit-guard >> text:1 deploy running", 3*time.Second)
		if a.Quits != 1 {
			t.Fatal("the app quit during a deploy without asking")
		}
		a.Settle()
		a.Screenshot("deploy/07-quit-asks")
		close(held.finish)
	})
	t.Run("quit", func(t *testing.T) {
		if !fixture.Headless() {
			t.Skip("the test cannot quit the app it runs in")
		}
		target := newDeployTarget()
		held := holdApply(target)
		var root *core.Scope
		a := startDeployApp(t, target, []string{deployFile})
		root = a.st.Scope
		fixture.ShowDocument(a.App, "deploy")
		a.plan()
		a.Press("id:apply")
		a.arrives(t, "the apply", held.started)
		root.Dispose()
		select {
		case <-held.stopped:
			t.Fatal("quitting the app stopped the deploy")
		case <-time.After(time.Second):
		}
		close(held.finish)
	})
}

// AcceptDeployTakeOver deploys to a target that calls the app something else and where something else created it, and the new version waits for somebody. The panel offers to take the app over, and a tab that is closed meanwhile says in a toast what it waits for.
func AcceptDeployTakeOver(t *testing.T) {
	target := newDeployTarget()
	target.Foreign = true
	started, finish := make(chan struct{}), make(chan struct{})
	target.Apply = func(_ context.Context, emit func(deployer.Event)) error {
		emit(deployer.Event{Change: 0, Done: true, Message: "opened a pull request"})
		close(started)
		<-finish
		return fmt.Errorf("the pull request waits to be merged: %w", deployer.ErrPending)
	}
	a := startDeployApp(t, target, []string{deployFile + "  preview: {name: storefront-preview, argocd: {repository: \"https://git.example.com/acme/deploy.git\", pullRequest: true}}\n"})
	fixture.ShowDocument(a.App, "deploy")
	a.WaitFor("id:deploy-target-preview >> text:/storefront-preview · /", 10*time.Second)
	a.Settle()
	a.Screenshot("deploy/09-named-target")
	a.Press("id:deploy-target-preview")
	a.WaitFor("id:deployview >> id:facts", 10*time.Second)
	a.Press("id:review-changes")
	a.WaitFor("id:take-over", 10*time.Second)
	a.Settle()
	a.Screenshot("deploy/10-somebody-elses")
	a.Press("id:take-over")
	a.WaitFor("id:apply", 10*time.Second)
	a.Settle()
	a.Screenshot("deploy/11-take-over")
	a.Press("id:apply")
	a.arrives(t, "the apply", started)
	if planned := target.Planned(); len(planned) != 2 || planned[0].Adopt || !planned[1].Adopt || planned[1].App.Name != "storefront-preview" {
		t.Errorf("the target planned %+v", planned)
	}
	a.Press("id:tab-close-deploy")
	a.WaitForGone("id:tab-deploy", 3*time.Second)
	close(finish)
	a.WaitFor("text:Not deployed yet", 15*time.Second)
	a.WaitFor("text:/the pull request waits to be merged$/", time.Second)
	a.Settle()
	a.Screenshot("deploy/12-waits-toast")
	a.Press("text:Not deployed yet")
	a.WaitFor("id:pane-deploy >> id:plan-again", 5*time.Second)
	a.Settle()
	a.Screenshot("deploy/13-waits")
}

// AcceptDeployFile shows a workspace without a project file, with the example as its file, with a broken one and with one whose target moved.
func AcceptDeployFile(t *testing.T) {
	a := startDeployApp(t, newDeployTarget(), []string{""})
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(a.dirs[0], protocol.DeployFile), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture.ShowDocument(a.App, "deploy")
	a.WaitFor("id:deploy-empty", 10*time.Second)
	a.Settle()
	a.Screenshot("deploy/05-empty")
	a.Press("id:deploy-copy-example")
	if fixture.Headless() && a.Clipboard != state.DeployExample {
		t.Errorf("copied %q", a.Clipboard)
	}

	write(state.DeployExample)
	a.WaitFor("id:deploy-target-production", 20*time.Second)
	a.Press("id:deploy-target-production")
	a.WaitFor("id:deployview", 5*time.Second)
	// Another server under the same name is another target. The checkout's state is the same as before.
	write(strings.Replace(state.DeployExample, "box.example.com", "web.example.com", 1))
	a.WaitFor("id:deploy-target-production >> text:/web.example.com/", 20*time.Second)
	write(deployFile)
	a.WaitFor("id:deploy-target-staging", 20*time.Second)
	write("app: {name: web}\ntargts: {}\n")
	a.WaitFor("id:deploy-file-failed >> text:/targts/", 20*time.Second)
	a.Settle()
	a.Screenshot("deploy/06-broken-file")
	if err := os.Remove(filepath.Join(a.dirs[0], protocol.DeployFile)); err != nil {
		t.Fatal(err)
	}
	a.Press("id:deploy-reload")
	a.WaitFor("id:deploy-configure", 10*time.Second)

	// The press sends a prompt, which must not reach the agent of whoever runs the test.
	demo := fixture.ReadState(a.App, func() bool {
		id := a.st.SelectedSessionID.GetUntracked()
		return slices.ContainsFunc(a.st.Sessions.GetUntracked(), func(s protocol.SessionSnapshot) bool { return s.ID == id && s.Provider == "demo" })
	})
	if !demo {
		t.Fatal("no demo session is selected")
	}
	a.Press("id:deploy-configure")
	a.WaitFor("id:pane-chat >> text:/Write nsgo-deployer.yaml at the root/ >> nth=0", 10*time.Second)
}

// AcceptDeployPhone reads and applies a plan on the narrowest phone, in each language with large text.
func AcceptDeployPhone(t *testing.T) {
	const w = 320
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, FontScale: 1.3, SafeArea: core.Edges{Top: 20}}
			a := startDeployApp(t, newDeployTarget(), []string{deployFile}, nsgotest.Size(w, 640), nsgotest.Environment(env), fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"` + lang + `"}`}))
			check := func(step string) {
				t.Helper()
				a.Settle()
				a.Screenshot("deploy/phone-" + lang + "-" + step)
				if of := overflowing(a.App, w); len(of) > 0 {
					t.Errorf("%s: texts overflow %d points: %q", step, w, of)
				}
				// NSGo's own touch sizes: a tab is 40 high, and an icon button without a face stays 28.
				if small := smallTargets(a.App, "id:phone-pane-deploy", "tab-releases", "tab-logs", "refresh"); len(small) > 0 {
					t.Errorf("%s has small targets: %q", step, small)
				}
			}
			a.Key("mod+alt+0")
			a.WaitFor("id:phone-pane-deploy >> id:deploy-target-staging", 10*time.Second)
			check("targets")
			a.Press("id:deploy-target-production")
			a.WaitFor("id:deployview >> id:facts", 10*time.Second)
			check("panel")
			a.Press("id:review-changes")
			a.WaitFor("id:apply", 10*time.Second)
			check("plan")
			a.Press("id:apply")
			a.WaitFor("id:banner", 10*time.Second)
			a.WaitFor("id:leave", 10*time.Second)
			check("applied")
			a.Back()
			a.WaitFor("id:session-composer", 5*time.Second)
		})
	}
}
