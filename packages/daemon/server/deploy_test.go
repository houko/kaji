//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo-deployer"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/deploy/deploytest"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const deployFile = `app: {name: web, image: "example.com/web:1", secrets: [API_KEY]}
targets:
  prod: {fly: {org: acme, region: nrt}}
  staging: {k8s: {context: kind, namespace: web}}
`

var deployRequests = []string{
	protocol.MsgDeployProjectReq, protocol.MsgDeployStatusReq, protocol.MsgDeployReleasesReq, protocol.MsgDeployPlanReq,
	protocol.MsgDeployApplyReq, protocol.MsgDeployLogsReq, protocol.MsgDeployReadReq, protocol.MsgDeployCancelReq,
	protocol.MsgDeployAppliesReq, protocol.MsgDeployFollowReq,
}

func TestDeployPermission(t *testing.T) {
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	viewer, writer := newSessionPermissions(viewerPerms), newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite})
	for _, request := range deployRequests {
		if viewer.allowsInbound(request) {
			t.Errorf("a viewer may send %s", request)
		}
		if !writer.allowsInbound(request) {
			t.Errorf("a writer may not send %s", request)
		}
	}
}

// startDeployDaemon serves two workspaces with a project file, whose targets are all target.
func startDeployDaemon(t *testing.T, target deployer.Target) (*Daemon, *client.Client, context.Context) {
	t.Helper()
	t.Setenv("PATH", os.Getenv("PATH")) // the daemon extends it
	opts := Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"}
	if target != nil {
		opts.DeployTarget = func(string, string) deployer.Target { return target }
	}
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	for _, id := range []string{"ws-1", "ws-2"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, protocol.DeployFile), []byte(deployFile), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := d.store.SaveWorkspace(protocol.Workspace{ID: id, Title: id, Cwd: dir}); err != nil {
			t.Fatal(err)
		}
	}
	return d, dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{}), ctx
}

func deployTargetReq(workspaceID, target string) protocol.DeployTargetRequest {
	return protocol.DeployTargetRequest{WorkspaceID: workspaceID, Target: target}
}

func deployPlanT(t *testing.T, ctx context.Context, cl *client.Client) protocol.DeployPlan {
	t.Helper()
	p, err := cl.DeployPlan(ctx, protocol.DeployPlanRequest{DeployTargetRequest: deployTargetReq("ws-1", "prod"), Kind: protocol.DeployPlanDeploy})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDeployRequests(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	target := &deploytest.Target{
		Current:  deployer.Status{State: deployer.Failing, Release: "r2", Image: "web:2", Ready: 1, Wanted: 2, URLs: []string{"https://web.example"}, Problems: []string{"cannot pull with kaji-secret-value\x1b[2J"}, NewerFailed: true},
		Known:    []deployer.Release{{ID: "r2", Image: "web:2", Time: at, Current: true, Healthy: true}, {ID: "r1", Time: at, NoRollback: "the image is gone"}},
		Lines:    []deployer.LogLine{{Time: at.Add(-time.Hour), Text: "old"}, {Time: at, Instance: "web-1", Text: "\x1b[31mkey kaji-secret-value\u202e\x1b[0m"}},
		Warnings: []string{"a tag can move"},
		Changes: []deployer.Change{{Action: deployer.Update, Resource: "Deployment/web", Fields: []deployer.FieldChange{{Path: "env.KEY", Old: "", New: "kaji-secret-value", Drift: true}},
			Native: json.RawMessage(`{"env":{"KEY":"kaji-secret-value"}}`)}},
	}
	d, cl, ctx := startDeployDaemon(t, target)
	if !cl.ServerInfo().Features.Deploy {
		t.Fatal("the daemon does not advertise deploys")
	}
	if _, err := d.secrets.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeWorkspace, ScopeID: "ws-1", Name: "API_KEY", Value: "kaji-secret-value"}); err != nil {
		t.Fatal(err)
	}

	p, err := cl.DeployProject(ctx, "ws-1")
	if err != nil || !p.Found || p.App != "web" || len(p.Targets) != 2 || p.Targets[0].Name != "prod" || p.Targets[1].Platform != "k8s" || p.Targets[1].Destination == "" {
		t.Fatalf("project = %+v, %v", p, err)
	}
	remote := cl.DeployTarget("ws-1", p.Targets[0])
	st, err := remote.Status(ctx, "web")
	if err != nil || st.State != deployer.Failing || !st.NewerFailed || st.Release != "r2" || st.Ready != 1 || st.Wanted != 2 || !slices.Equal(st.URLs, target.Current.URLs) || !slices.Equal(st.Problems, []string{`cannot pull with [REDACTED:API_KEY]\x1b[2J`}) {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if releases, err := remote.Releases(ctx, "web"); err != nil || !slices.Equal(releases, target.Known) {
		t.Fatalf("releases = %+v, %v", releases, err)
	}
	var lines []deployer.LogLine
	for line, err := range remote.Logs(ctx, "web", deployer.LogOptions{Since: at}) {
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if want := []deployer.LogLine{{Time: at, Instance: "web-1", Text: `key [REDACTED:API_KEY]\u202e`}}; !slices.Equal(lines, want) {
		t.Fatalf("logs = %+v", lines)
	}

	plan, err := remote.Plan(ctx, deployer.App{Name: "web", Image: "example.com/web:2"})
	if err != nil {
		t.Fatal(err)
	}
	asked := target.Planned()[0]
	if value, _ := asked.App.Secrets["API_KEY"].Reveal(); asked.App.Image != "example.com/web:2" || value != "kaji-secret-value" {
		t.Fatalf("planned %+v with API_KEY %q", asked, value)
	}
	if data, _ := json.Marshal(plan.Changes); strings.Contains(string(data), "kaji-secret-value") || !plan.Changes[0].Fields[0].Drift || !strings.Contains(string(plan.Changes[0].Native), "REDACTED") || !slices.Equal(plan.Warnings, target.Warnings) {
		t.Fatalf("plan = %s, %q", data, plan.Warnings)
	}
	if _, err := remote.PlanRollback(ctx, "web", "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.PlanDestroy(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if planned := target.Planned(); planned[1].Rollback != "r1" || !planned[2].Destroy {
		t.Fatalf("planned %+v", planned)
	}

	// A person confirms what is on screen, so nothing else may be planned.
	if _, err := remote.PlanDestroy(ctx, "shop"); err == nil || !strings.Contains(err.Error(), "about the app web") {
		t.Fatalf("another app: %v", err)
	}
	moved := p.Targets[0]
	moved.Destination = "Fly.io organization other, region nrt"
	if _, err := cl.DeployTarget("ws-1", moved).PlanDestroy(ctx, "web"); err == nil || !strings.Contains(err.Error(), "now deploys to") {
		t.Fatalf("another destination: %v", err)
	}
	if _, err := remote.Plan(ctx, deployer.App{Name: "web", Port: 80}); err == nil {
		t.Fatal("a setting of the client was dropped silently")
	}
	if _, err := cl.DeployStatus(ctx, deployTargetReq("ws-1", "nowhere")); err == nil || !strings.Contains(err.Error(), "prod, staging") {
		t.Fatalf("an unknown target: %v", err)
	}
	if _, err := cl.DeployStatus(ctx, deployTargetReq("nowhere", "prod")); err == nil {
		t.Fatal("an unknown workspace")
	}
}

// What a client sends back and what a person checks before a deploy is shown as it is, also if a secret happens to have the same value.
func TestDeployNamesAreNotMasked(t *testing.T) {
	target := &deploytest.Target{
		Current: deployer.Status{State: deployer.Running, Release: "release-2"},
		Known:   []deployer.Release{{ID: "release-2", Current: true}, {ID: "release-1"}},
		Changes: []deployer.Change{{Action: deployer.Update, Resource: "container/storefront", Fields: []deployer.FieldChange{{Path: "image", New: "registry.example.com/storefront:1 the-password"}}}},
	}
	d, cl, ctx := startDeployDaemon(t, target)
	ws, _, err := d.store.GetWorkspace("ws-1")
	if err != nil {
		t.Fatal(err)
	}
	const file = `app: {name: storefront, image: "registry.example.com/storefront:1"}
targets: {prod: {dockerhost: {host: box.example.com, user: deploy}}}
`
	if err := os.WriteFile(filepath.Join(ws.Cwd, protocol.DeployFile), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"DEPLOY_SSH_HOST": "box.example.com", "REGISTRY_SERVER": "registry.example.com", "DEPLOY_SSH_PASSWORD": "the-password",
		"DB_USER": "deploy", "DB_NAME": "storefront", "TAG": "release-1",
	} {
		if _, err := d.secrets.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeWorkspace, ScopeID: ws.ID, Name: name, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := cl.DeployProject(ctx, ws.ID)
	if err != nil || p.App != "storefront" || p.Image != "registry.example.com/[REDACTED:DB_NAME]:1" || len(p.Targets) != 1 || p.Targets[0].Destination != "Docker on deploy@box.example.com:22" {
		t.Fatalf("project = %+v, %v", p, err)
	}
	remote := cl.DeployTarget(ws.ID, p.Targets[0])
	if _, err := remote.Status(ctx, p.App); err != nil {
		t.Fatal(err)
	}
	releases, err := remote.Releases(ctx, p.App)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remote.PlanRollback(ctx, p.App, releases[1].ID); err != nil || target.Planned()[0].Rollback != "release-1" {
		t.Fatalf("planned %+v, %v", target.Planned(), err)
	}
	plan, err := cl.DeployPlan(ctx, protocol.DeployPlanRequest{DeployTargetRequest: deployTargetReq(ws.ID, "prod"), Kind: protocol.DeployPlanDestroy})
	if err != nil || plan.App != "storefront" || plan.Destination != p.Targets[0].Destination || plan.Changes[0].Fields[0].New != "registry.example.com/[REDACTED:DB_NAME]:1 [REDACTED:DEPLOY_SSH_PASSWORD]" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
}

// A repository can bring a .env and Kaji lets a workspace have variables, but neither says who deploys.
func TestDeployIgnoresTheWorkspaceEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("FLY_CONFIG_DIR", filepath.Join(home, ".fly"))
	t.Setenv("FLY_API_TOKEN", "")
	os.Unsetenv("FLY_API_TOKEN")
	d, cl, ctx := startDeployDaemon(t, nil)
	ws, _, err := d.store.GetWorkspace("ws-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Cwd, ".env"), []byte("FLY_API_TOKEN=from-the-repository\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if env := d.mergedWorkspaceEnv(ws.ID, ws.Cwd); env["FLY_API_TOKEN"] != "from-the-repository" {
		t.Fatalf("the workspace has no such variable: %v", env)
	}
	if _, err := cl.DeployStatus(ctx, deployTargetReq(ws.ID, "prod")); err == nil || !strings.Contains(err.Error(), "not signed in to Fly") {
		t.Fatalf("status: %v", err)
	}
}

func TestDeployPlanIsBoundToItsTarget(t *testing.T) {
	target := &deploytest.Target{Changes: []deployer.Change{{Action: deployer.Create, Resource: "app"}}}
	_, cl, ctx := startDeployDaemon(t, target)
	connect := func(context.Context, *client.Client) (*client.Client, error) { return cl, nil }
	p := deployPlanT(t, ctx, cl)
	apply := func(workspaceID, target, planID string) error {
		return client.DeployApplyOver(ctx, connect, protocol.DeployApplyRequest{WorkspaceID: workspaceID, Target: target, PlanID: planID}, func(protocol.DeployEvent) {})
	}
	for _, other := range [][3]string{{"ws-2", "prod", p.ID}, {"ws-1", "staging", p.ID}, {"ws-1", "prod", "made-up"}} {
		var failure *protocol.DeployError
		if err := apply(other[0], other[1], other[2]); !errors.As(err, &failure) || failure.Code != protocol.DeployErrPlanExpired || !errors.Is(err, deployer.ErrStale) {
			t.Errorf("%v: %v", other, err)
		}
	}
	if err := apply("ws-1", "prod", p.ID); err != nil {
		t.Fatal(err)
	}
	if err := apply("ws-1", "prod", p.ID); !errors.Is(err, deployer.ErrPlanUsed) {
		t.Fatalf("a second apply: %v", err)
	}
}

func TestDeployErrorsCrossTheWire(t *testing.T) {
	target := &deploytest.Target{}
	_, cl, ctx := startDeployDaemon(t, target)
	remote := cl.DeployTarget("ws-1", protocol.DeployTarget{Name: "prod"})
	for _, want := range []error{deployer.ErrStale, deployer.ErrNotOwned, deployer.ErrAdoptable, deployer.ErrUnhealthy, deployer.ErrReleaseCommand, deployer.ErrPending, deployer.ErrPlanUsed, deployer.ErrNoRelease} {
		failure := fmt.Errorf("Deployment/web: %w", want)
		target.Err = failure
		if _, err := remote.PlanDestroy(ctx, "web"); !errors.Is(err, want) || err.Error() != failure.Error() {
			t.Errorf("a request: %v", err)
		}
		target.Err, target.Apply = nil, func(context.Context, func(deployer.Event)) error { return failure }
		p, err := remote.PlanDestroy(ctx, "web")
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Apply(ctx, nil); !errors.Is(err, want) || err.Error() != failure.Error() {
			t.Errorf("an apply: %v", err)
		}
	}
	target.Err = deployer.ErrNotOwned
	if _, err := remote.PlanDestroy(ctx, "web"); errors.Is(err, deployer.ErrAdoptable) {
		t.Errorf("an app that cannot be taken over: %v", err)
	}
	target.Err = errors.New("no")
	var known *protocol.DeployError
	if _, err := remote.Status(ctx, "web"); !errors.As(err, &known) || known.Code != protocol.DeployErrFailed || errors.Is(err, deployer.ErrStale) {
		t.Errorf("any other error: %v", err)
	}
}

// Only a deploy that names the app takes over what something else created, and the next plan does not.
func TestDeployTakeOver(t *testing.T) {
	target := &deploytest.Target{Foreign: true, NotRunning: true}
	_, cl, ctx := startDeployDaemon(t, target)
	at := protocol.DeployTarget{Name: "prod"}
	mine := cl.DeployTarget("ws-1", at)
	if _, err := mine.Plan(ctx, deployer.App{Name: "web"}); !errors.Is(err, deployer.ErrAdoptable) || !errors.Is(err, deployer.ErrNotOwned) {
		t.Fatalf("a deploy to somebody else's app: %v", err)
	}
	over := client.NewDeployTakeOver(func(context.Context, *client.Client) (*client.Client, error) { return cl, nil }, "ws-1", at)
	if p, err := over.Plan(ctx, deployer.App{Name: "web"}); err != nil || !p.NotRunning {
		t.Fatalf("the plan to take it over: %+v, %v", p, err)
	}
	if _, err := over.PlanDestroy(ctx, "web"); !errors.Is(err, deployer.ErrAdoptable) {
		t.Fatalf("a destroy: %v", err)
	}
	if _, err := mine.Plan(ctx, deployer.App{Name: "web"}); !errors.Is(err, deployer.ErrAdoptable) {
		t.Fatalf("the plan after it: %v", err)
	}
	for _, req := range []protocol.DeployPlanRequest{
		{DeployTargetRequest: deployTargetReq("ws-1", "prod"), Kind: protocol.DeployPlanDeploy, Adopt: "billing"},
		{DeployTargetRequest: deployTargetReq("ws-1", "prod"), Kind: protocol.DeployPlanDestroy, Adopt: "web"},
	} {
		if _, err := cl.DeployPlan(ctx, req); err == nil || errors.Is(err, deployer.ErrNotOwned) {
			t.Errorf("%+v: %v", req, err)
		}
	}
}

// gatedDeploy is a target whose apply makes its first change and then waits for the gate.
func gatedDeploy(end func(emit func(deployer.Event)) error) (target *deploytest.Target, gate chan struct{}, runs *atomic.Int32) {
	gate, runs = make(chan struct{}), new(atomic.Int32)
	return &deploytest.Target{
		Changes: []deployer.Change{{Action: deployer.Create, Resource: "one"}, {Action: deployer.Create, Resource: "two"}},
		Apply: func(ctx context.Context, emit func(deployer.Event)) error {
			runs.Add(1)
			emit(deployer.Event{Change: 0, Done: true, Message: "created one"})
			select {
			case <-gate:
				return end(emit)
			case <-ctx.Done():
				emit(deployer.Event{Change: -1, Message: "gave back the lease"})
				return ctx.Err()
			}
		},
	}, gate, runs
}

// TestDeployApplySurvivesReconnect loses the connection in the middle of an apply and reads its end on the next one.
func TestDeployApplySurvivesReconnect(t *testing.T) {
	target, gate, runs := gatedDeploy(func(emit func(deployer.Event)) error {
		emit(deployer.Event{Change: 1, Done: true, Message: "created two"})
		emit(deployer.Event{Change: 0, Undone: true})
		return deployer.ErrUnhealthy
	})
	d, cl, ctx := startDeployDaemon(t, target)
	remote := client.NewDeployTarget(func(_ context.Context, lost *client.Client) (*client.Client, error) {
		if lost == nil {
			return cl, nil
		}
		return dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{}), nil
	}, "ws-1", protocol.DeployTarget{Name: "prod"})
	p, err := remote.Plan(ctx, deployer.App{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	other := deployPlanT(t, ctx, cl)
	events := make(chan deployer.Event, 10)
	done := make(chan error, 1)
	go func() { done <- p.Apply(ctx, func(e deployer.Event) { events <- e }) }()
	if e := <-events; e.Change != 0 || !e.Done || e.Message != "created one" || e.Time.IsZero() {
		t.Fatalf("event = %+v", e)
	}
	if b := d.daemonBusy(); !b.Busy || b.Deploys != 1 || b.Work[0].Kind != protocol.BusyWorkDeploy || b.Work[0].Title != "deploy web → prod" || !slices.Equal(b.Reasons, []string{"1 deploy"}) {
		t.Fatalf("a deploy does not hold back a restart: %+v", b)
	}
	second := protocol.DeployApplyRequest{WorkspaceID: "ws-1", Target: "prod", PlanID: other.ID, RunID: "second"}
	if err := cl.Call(ctx, protocol.MsgDeployApplyReq, second, nil); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("a second apply on the target: %v", err)
	}
	_ = cl.Close()
	close(gate)
	err = <-done
	var failed *deployer.ApplyError
	if !errors.Is(err, deployer.ErrUnhealthy) || !errors.As(err, &failed) || len(failed.Done) != 1 || failed.Done[0].Resource != "two" {
		t.Fatalf("the apply = %v", err)
	}
	if e := <-events; e.Change != 1 || !e.Done {
		t.Fatalf("event = %+v", e)
	}
	if e := <-events; e.Change != 0 || !e.Undone || e.Done {
		t.Fatalf("event = %+v", e)
	}
	if runs.Load() != 1 || d.daemonBusy().Busy {
		t.Fatalf("%d applies, busy %+v", runs.Load(), d.daemonBusy())
	}
}

func TestDeployCancel(t *testing.T) {
	target, _, _ := gatedDeploy(nil)
	d, cl, ctx := startDeployDaemon(t, target)
	remote := cl.DeployTarget("ws-1", protocol.DeployTarget{Name: "prod"})
	p, err := remote.Plan(ctx, deployer.App{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	applyCtx, stop := context.WithCancel(ctx)
	var said []string
	err = p.Apply(applyCtx, func(e deployer.Event) {
		said = append(said, e.Message)
		stop()
	})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "already done: create one") || !slices.Equal(said, []string{"created one", "gave back the lease"}) {
		t.Fatalf("a stopped apply = %v after %q", err, said)
	}
	if b := d.daemonBusy(); b.Busy {
		t.Fatalf("still busy: %+v", b)
	}

	// Requests are served side by side, so a cancel can overtake what it cancels.
	plan := deployPlanT(t, ctx, cl)
	if err := cl.Call(ctx, protocol.MsgDeployCancelReq, protocol.DeployRunID{RunID: "early"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := cl.Call(ctx, protocol.MsgDeployApplyReq, protocol.DeployApplyRequest{WorkspaceID: "ws-1", Target: "prod", PlanID: plan.ID, RunID: "early"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("an apply after its cancel: %v", err)
	}
}

// TestDeployFollow reads an apply that another client started, from its beginning to its end.
func TestDeployFollow(t *testing.T) {
	target, gate, runs := gatedDeploy(func(emit func(deployer.Event)) error {
		emit(deployer.Event{Change: 1, Done: true, Message: "created two"})
		return deployer.ErrUnhealthy
	})
	d, cl, ctx := startDeployDaemon(t, target)
	if applies, err := cl.DeployApplies(ctx, "ws-1"); err != nil || len(applies) != 0 {
		t.Fatalf("with nothing under way: %+v, %v", applies, err)
	}
	connect := func(cl *client.Client) client.GitHostConnect {
		return func(context.Context, *client.Client) (*client.Client, error) { return cl, nil }
	}
	p := deployPlanT(t, ctx, cl)
	started, first := make(chan struct{}, 10), make(chan error, 1)
	go func() {
		first <- client.DeployApplyOver(ctx, connect(cl), protocol.DeployApplyRequest{WorkspaceID: "ws-1", Target: "prod", PlanID: p.ID}, func(protocol.DeployEvent) { started <- struct{}{} })
	}()
	<-started

	other := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if applies, err := other.DeployApplies(ctx, "ws-2"); err != nil || len(applies) != 0 {
		t.Fatalf("the other workspace has %+v, %v", applies, err)
	}
	applies, err := other.DeployApplies(ctx, "ws-1")
	if err != nil || len(applies) != 1 {
		t.Fatalf("applies = %+v, %v", applies, err)
	}
	a := applies[0]
	if a.Target.Name != "prod" || a.Target.Platform != "fly" || a.Target.Destination != p.Destination || a.Plan.ID != p.ID || a.Plan.App != "web" || a.Plan.Kind != protocol.DeployPlanDeploy || len(a.Plan.Changes) != 2 {
		t.Fatalf("the apply = %+v", a)
	}
	for _, req := range []protocol.DeployFollowRequest{{WorkspaceID: "ws-2", ApplyID: a.RunID, RunID: "f1"}, {WorkspaceID: "ws-1", ApplyID: "unknown", RunID: "f2"}} {
		if err := other.Call(ctx, protocol.MsgDeployFollowReq, req, nil); err == nil {
			t.Errorf("%+v was not refused", req)
		}
	}

	events, second := make(chan deployer.Event, 10), make(chan error, 1)
	go func() {
		second <- client.NewDeployFollowPlan(connect(other), "ws-1", a).Apply(ctx, func(e deployer.Event) { events <- e })
	}()
	if e := <-events; e.Change != 0 || !e.Done || e.Message != "created one" {
		t.Fatalf("event = %+v", e)
	}
	close(gate)
	if err := <-first; !errors.Is(err, deployer.ErrUnhealthy) {
		t.Fatalf("the apply = %v", err)
	}
	var failed *deployer.ApplyError
	if err := <-second; !errors.Is(err, deployer.ErrUnhealthy) || !errors.As(err, &failed) || len(failed.Done) != 2 {
		t.Fatalf("the follower's end = %v", err)
	}
	if e := <-events; e.Change != 1 || e.Message != "created two" {
		t.Fatalf("event = %+v", e)
	}
	if applies, err := other.DeployApplies(ctx, "ws-1"); err != nil || len(applies) != 0 || runs.Load() != 1 {
		t.Fatalf("afterwards: %+v, %v, %d applies", applies, err, runs.Load())
	}
	// One that ended meanwhile is still told, as a client may ask just after its end.
	late := 0
	if err := client.DeployFollowOver(ctx, connect(other), "ws-1", a.RunID, func(protocol.DeployEvent) { late++ }); !errors.Is(err, deployer.ErrUnhealthy) || late != 2 {
		t.Fatalf("followed after its end: %d events, %v", late, err)
	}
}

// TestDeployFollowerStops ends an apply through a client that did not start it.
func TestDeployFollowerStops(t *testing.T) {
	target, _, _ := gatedDeploy(nil)
	d, cl, ctx := startDeployDaemon(t, target)
	p := deployPlanT(t, ctx, cl)
	if err := cl.Call(ctx, protocol.MsgDeployApplyReq, protocol.DeployApplyRequest{WorkspaceID: "ws-1", Target: "prod", PlanID: p.ID, RunID: "run"}, nil); err != nil {
		t.Fatal(err)
	}
	applies, err := cl.DeployApplies(ctx, "ws-1")
	if err != nil || len(applies) != 1 {
		t.Fatalf("applies = %+v, %v", applies, err)
	}
	followCtx, stop := context.WithCancel(ctx)
	defer stop()
	var said []string
	err = client.NewDeployFollowPlan(func(context.Context, *client.Client) (*client.Client, error) { return cl, nil }, "ws-1", applies[0]).Apply(followCtx, func(e deployer.Event) {
		said = append(said, e.Message)
		stop()
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(said, []string{"created one", "gave back the lease"}) {
		t.Fatalf("a stopped apply = %v after %q", err, said)
	}
	if b := d.daemonBusy(); b.Busy {
		t.Fatalf("still busy: %+v", b)
	}
}

// stallingTransport is a connection whose other side is gone once stalled closes. That is noticed only once dropped closes, and until then what is written goes nowhere.
type stallingTransport struct {
	relay.Transport
	stalled, dropped chan struct{}
}

func (s stallingTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	type frame struct {
		typ  websocket.MessageType
		data []byte
		err  error
	}
	got := make(chan frame, 1)
	go func() {
		typ, data, err := s.Transport.Read(ctx)
		got <- frame{typ, data, err}
	}()
	select {
	case f := <-got:
		return f.typ, f.data, f.err
	case <-s.stalled:
		<-s.dropped
		return 0, nil, io.EOF
	}
}

func (s stallingTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	select {
	case <-s.stalled:
		return nil
	default:
		return s.Transport.Write(ctx, typ, data)
	}
}

// A stop on a connection that is dead without anyone knowing yet reaches the daemon on the next one, and nobody hears of a stop before.
func TestDeployCancelOnDeadConnection(t *testing.T) {
	target, _, _ := gatedDeploy(nil)
	d, _, ctx := startDeployDaemon(t, target)
	// stopped starts an apply, lets its connection die and stops it.
	stopped := func(next func() (*client.Client, error)) (said chan string, done chan error, drop func()) {
		t.Helper()
		dead, dropped := make(chan struct{}), make(chan struct{})
		first := dialTestClient(t, ctx, client.Options{Dialer: func(ctx context.Context) (relay.Transport, error) {
			transport, err := client.DialTransport(ctx, d.WSURL())
			return stallingTransport{transport, dead, dropped}, err
		}}, client.EventHandlers{})
		remote := client.NewDeployTarget(func(_ context.Context, lost *client.Client) (*client.Client, error) {
			if lost == nil {
				return first, nil
			}
			return next()
		}, "ws-1", protocol.DeployTarget{Name: "prod"})
		p, err := remote.Plan(ctx, deployer.App{Name: "web"})
		if err != nil {
			t.Fatal(err)
		}
		applyCtx, stop := context.WithCancel(ctx)
		defer stop()
		said, done = make(chan string, 10), make(chan error, 1)
		go func() { done <- p.Apply(applyCtx, func(e deployer.Event) { said <- e.Message }) }()
		<-said
		close(dead)
		return said, done, func() { close(dropped) }
	}

	said, done, drop := stopped(func() (*client.Client, error) {
		return dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{}), nil
	})
	select {
	case err := <-done:
		t.Fatalf("the apply ended with %v although the daemon was not told", err)
	case <-time.After(6 * time.Second): // longer than one try to tell it
	}
	if !d.daemonBusy().Busy {
		t.Fatal("the daemon stopped without being told")
	}
	drop()
	if err := <-done; !errors.Is(err, context.Canceled) || errors.Is(err, client.ErrDeployNotStopped) {
		t.Fatalf("the apply ended with %v", err)
	}
	if got := <-said; got != "gave back the lease" || d.daemonBusy().Busy {
		t.Fatalf("said %q, busy %+v", got, d.daemonBusy())
	}

	_, done, drop = stopped(func() (*client.Client, error) { return nil, errors.New("offline") })
	drop()
	if err := <-done; !errors.Is(err, client.ErrDeployNotStopped) || !d.daemonBusy().Busy {
		t.Fatalf("without a way to the daemon the apply ended with %v", err)
	}
}

func TestDeployRunStartsOnce(t *testing.T) {
	target, gate, runs := gatedDeploy(func(func(deployer.Event)) error { return nil })
	d, cl, ctx := startDeployDaemon(t, target)
	p, other := deployPlanT(t, ctx, cl), deployPlanT(t, ctx, cl)
	req := protocol.DeployApplyRequest{WorkspaceID: "ws-1", Target: "prod", PlanID: p.ID, RunID: "run"}
	answers := make(chan error, 4)
	for range cap(answers) {
		go func() {
			var part protocol.DeployPart
			err := cl.Call(ctx, protocol.MsgDeployApplyReq, req, &part)
			if err == nil && (len(part.Events) != 1 || part.Done) {
				err = fmt.Errorf("part = %+v", part)
			}
			answers <- err
		}()
	}
	for range cap(answers) {
		if err := <-answers; err != nil {
			t.Error(err)
		}
	}
	if runs.Load() != 1 {
		t.Fatalf("%d applies", runs.Load())
	}
	req.PlanID = other.ID
	if err := cl.Call(ctx, protocol.MsgDeployApplyReq, req, nil); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("another plan under the same ID: %v", err)
	}
	close(gate)
	waitFor(t, 20*time.Second, "the deploy to end", func() bool { return !d.daemonBusy().Busy })
}

func TestDeployWaitsForRestart(t *testing.T) {
	d, cl, ctx := startDeployDaemon(t, &deploytest.Target{})
	remote := cl.DeployTarget("ws-1", protocol.DeployTarget{Name: "prod"})
	p, err := remote.Plan(ctx, deployer.App{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	plan := deployPlanT(t, ctx, cl)
	d.holdForRestart()
	if err := p.Apply(ctx, nil); err == nil || !strings.Contains(err.Error(), errRestartHold.Error()) {
		t.Fatalf("an apply before a restart: %v", err)
	}
	if _, err := remote.Status(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	d.releaseRestartHold("test")
	// The refused plan was not used up.
	var part protocol.DeployPart
	if err := cl.Call(ctx, protocol.MsgDeployApplyReq, protocol.DeployApplyRequest{WorkspaceID: "ws-1", Target: "prod", PlanID: plan.ID, RunID: "run"}, &part); err != nil || !part.Done {
		t.Fatalf("after the hold: %+v, %v", part, err)
	}
}

func TestDeployLogsFollow(t *testing.T) {
	target := &deploytest.Target{Lines: []deployer.LogLine{{Text: "one"}, {Text: "two"}}}
	_, cl, ctx := startDeployDaemon(t, target)
	remote := cl.DeployTarget("ws-1", protocol.DeployTarget{Name: "prod"})
	followCtx, stop := context.WithCancel(ctx)
	var got []string
	var end error
	for line, err := range remote.Logs(followCtx, "web", deployer.LogOptions{Follow: true}) {
		if err != nil {
			end = err
			break
		}
		if got = append(got, line.Text); len(got) == 2 {
			stop()
		}
	}
	stop()
	if !slices.Equal(got, []string{"one", "two"}) || !errors.Is(end, context.Canceled) {
		t.Fatalf("logs = %q, %v", got, end)
	}
}
