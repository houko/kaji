//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-deployer"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/deploy/deploytest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type deployResult struct {
	Plan    protocol.DeployPlan
	Release string
	Events  []protocol.DeployEvent
	Applied bool
	Pending string
}

var deployChanges = []deployer.Change{
	{Action: deployer.Create, Resource: "secret/web"},
	{Action: deployer.Update, Resource: "app/web", Fields: []deployer.FieldChange{{Path: "image", Old: "web:1", New: "web:2", Drift: true}, {Path: "env.OLD", Old: "x"}, {Path: "env.NEW", New: "y"}}},
}

// startDeployCLI starts a daemon with a workspace that deploys to target, whatever its project file names.
func startDeployCLI(t *testing.T, target *deploytest.Target) (cliDaemon, protocol.Workspace) {
	t.Helper()
	t.Setenv("KAJI_SESSION_ID", "")
	t.Setenv("PATH", os.Getenv("PATH")) // the daemon extends it
	d := startCLIDaemonWith(t, server.Options{DeployTarget: func(string, string) deployer.Target { return target }})
	dir := t.TempDir()
	writeTestFile(t, dir, protocol.DeployFile, "app: {name: web, image: \"example.com/web:1\"}\ntargets:\n  prod: {fly: {org: acme, region: nrt}}\n  staging: {k8s: {context: kind, namespace: web}}\n")
	return d, d.workspace(t, dir)
}

// runDeployText runs a command that prints for a person.
func runDeployText(t *testing.T, addr string, args ...string) (string, error) {
	t.Helper()
	cmdutil.FlagFormat, cmdutil.FlagJSONOut = cmdutil.FormatTable, false
	return runCLI(t, append([]string{"--host", addr}, args...)...)
}

func TestDeployCLIReads(t *testing.T) {
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	target := &deploytest.Target{
		Current:  deployer.Status{State: deployer.Failing, Release: "r2", Image: "web:2", Ready: 1, Wanted: 2, URLs: []string{"https://web.example"}, Problems: []string{"cannot pull web:3"}, NewerFailed: true},
		Known:    []deployer.Release{{ID: "r2", Image: "web:2", Time: at, Current: true, Healthy: true}, {ID: "r1", Time: at, NoRollback: "the image is gone"}},
		Lines:    []deployer.LogLine{{Time: at.Add(-time.Hour), Text: "old"}, {Time: at, Instance: "web-1", Text: "ready"}},
		Changes:  deployChanges,
		Warnings: []string{"a tag can move"},
	}
	d, ws := startDeployCLI(t, target)
	addr := d.Addr()
	in := func(args ...string) []string {
		return append([]string{"deploy", args[0], "--workspace", ws.ID}, args[1:]...)
	}
	text := func(args ...string) string {
		t.Helper()
		out, err := runDeployText(t, addr, in(args...)...)
		if err != nil {
			t.Fatalf("deploy %v: %v", args, err)
		}
		return out
	}

	if p := cliJSON[protocol.DeployProject](t, addr, in("targets")...); !p.Found || p.App != "web" || len(p.Targets) != 2 {
		t.Fatalf("targets = %+v", p)
	}
	if out := text("targets", "-q"); out != "prod\nstaging\n" {
		t.Fatalf("targets -q printed %q", out)
	}
	cmdutil.FlagQuiet = false
	empty := d.workspace(t, t.TempDir())
	if out, err := runDeployText(t, addr, "deploy", "targets", "--workspace", empty.ID); err != nil || !strings.Contains(out, "no "+protocol.DeployFile) {
		t.Fatalf("targets without a file printed %q, %v", out, err)
	}

	// A person sees every field of the plan, and an agent may ask for it too.
	t.Setenv("KAJI_SESSION_ID", "se-1")
	want := `web -> Fly.io organization acme, region nrt
warning: a tag can move
create secret/web
update app/web
  image: web:1 -> web:2  (the old value was set by someone else)
  env.OLD: x -> (removed)
  env.NEW: y
`
	if got := text("plan", "prod", "--image", "web:2"); got != want {
		t.Fatalf("plan printed %q", got)
	}
	if planned := target.Planned(); planned[0].App.Image != "web:2" {
		t.Fatalf("planned %+v", planned)
	}
	if p := cliJSON[protocol.DeployPlan](t, addr, in("plan", "prod")...); p.ID == "" || len(p.Changes) != 2 {
		t.Fatalf("plan = %+v", p)
	}
	cliFails(t, addr, "the value is empty", in("plan", "prod", "--image", "")...)
	cliFails(t, addr, "it has prod, staging", in("plan", "nosuch")...)

	if out := text("status", "prod"); !strings.HasPrefix(out, "failing, 1 of 2 ready\nimage    web:2\nrelease  r2\n") || !strings.Contains(out, "a newer release failed") || !strings.Contains(out, "https://web.example\nproblem  cannot pull web:3\n") {
		t.Fatalf("status printed %q", out)
	}
	if s := cliJSON[protocol.DeployStatus](t, addr, in("status", "prod")...); s.State != protocol.DeployFailing || !s.NewerFailed {
		t.Fatalf("status = %+v", s)
	}
	if out := text("releases", "prod"); !strings.Contains(out, "current, healthy\n") || !strings.Contains(out, "no rollback: the image is gone\n") {
		t.Fatalf("releases printed %q", out)
	}
	if out := text("logs", "prod"); out != "old\nweb-1 ready\n" {
		t.Fatalf("logs printed %q", out)
	}
	var line protocol.DeployLogLine
	if out := runCLICapture(t, addr, in("logs", "prod", "--since", "10m")...); strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &line) != nil || line.Text != "ready" || !line.Time.Equal(at) {
		t.Fatalf("logs --since printed %q", out)
	}
	cliFails(t, addr, "--since", in("logs", "prod", "--since", "soon")...)
	cliFails(t, addr, "not yaml", in("logs", "prod", "-o", "yaml")...)
}

func TestDeployCLIChanges(t *testing.T) {
	target := &deploytest.Target{Changes: deployChanges}
	d, ws := startDeployCLI(t, target)
	c := shipCLI{t, d.Addr()}
	in := func(args ...string) []string {
		return append([]string{"deploy", args[0], "prod", "--workspace", ws.ID}, args[1:]...)
	}
	applied := 0
	target.Apply = func(_ context.Context, emit func(deployer.Event)) error {
		applied++
		emit(deployer.Event{Change: 0, Done: true, Message: "made"})
		return nil
	}

	c.refused("nothing was changed", in("apply")...)
	c.refused("not the name of the app", in("destroy")...)
	if applied != 0 {
		t.Fatal("a plan nobody confirmed was applied")
	}
	var got deployResult
	if out := c.answerOffline(in("apply", "--image", "web:3")...); json.Unmarshal([]byte(out), &got) != nil || !got.Applied || got.Plan.Kind != protocol.DeployPlanDeploy || len(got.Events) != 1 || applied != 1 {
		t.Fatalf("apply printed %q, applied %d times", out, applied)
	}
	if out := c.replyOffline("web", in("destroy")...); json.Unmarshal([]byte(out), &got) != nil || got.Plan.Kind != protocol.DeployPlanDestroy || applied != 2 {
		t.Fatalf("destroy printed %q, applied %d times", out, applied)
	}
	if out, err := runDeployText(t, c.addr, in("apply", "-y")...); err != nil || out != "Done.\n" {
		t.Fatalf("apply printed %q, %v", out, err)
	}

	// A failed deploy keeps its data on stdout and says why it failed.
	target.Apply = func(_ context.Context, emit func(deployer.Event)) error {
		emit(deployer.Event{Change: 0, Done: true})
		return deployer.ErrUnhealthy
	}
	out, err := runCLI(t, append([]string{"--host", c.addr, "-o", "json"}, in("apply", "-y")...)...)
	if err == nil || !strings.Contains(err.Error(), deployer.ErrUnhealthy.Error()) || json.Unmarshal([]byte(out), &got) != nil || got.Applied || len(got.Events) != 1 {
		t.Fatalf("a failed apply printed %q, %v", out, err)
	}
	target.Apply = func(context.Context, func(deployer.Event)) error { return deployer.ErrStale }
	c.refused("Run the command again to see the new plan", in("apply", "-y")...)

	// Waiting for somebody is no failure of the deploy, and the data says what for.
	target.Apply = func(_ context.Context, emit func(deployer.Event)) error {
		emit(deployer.Event{Change: 0, Done: true})
		return fmt.Errorf("the pull request waits to be merged: %w", deployer.ErrPending)
	}
	out, err = runCLI(t, append([]string{"--host", c.addr, "-o", "json"}, in("apply", "-y")...)...)
	if err == nil || !strings.HasPrefix(err.Error(), "not deployed yet: the pull request waits to be merged\n") || json.Unmarshal([]byte(out), &got) != nil || got.Applied || got.Pending != "the pull request waits to be merged" {
		t.Fatalf("a deploy that waits printed %q, %v", out, err)
	}
	c.refused("run rollback again and name release r1", in("rollback", "r1", "-y")...)

	// Something else created the app.
	target.Apply, target.Foreign = nil, true
	c.refused("add --adopt with the name of the app", in("apply", "-y")...)
	c.refused("the value is empty", in("apply", "-y", "--adopt", "")...)
	c.refused("unknown flag", in("destroy", "-y", "--adopt", "web")...)
	for _, args := range [][]string{in("destroy", "-y"), in("rollback", "r1", "-y")} {
		if _, err := runCLI(t, append([]string{"--host", c.addr}, args...)...); err == nil || strings.Contains(err.Error(), "--adopt") {
			t.Errorf("%v on somebody else's app: %v", args, err)
		}
	}
	got = deployResult{}
	if c.run(&got, in("apply", "-y", "--adopt", "web")...); !got.Applied {
		t.Fatalf("taking the app over = %+v", got)
	}
	target.Foreign = false

	c.refused("the release is empty", in("rollback", " ")...)
	c.refused("no earlier release is known to be healthy", in("rollback")...)
	target.Apply = nil
	release := func(id string, current, healthy bool) deployer.Release {
		return deployer.Release{ID: id, Current: current, Healthy: healthy}
	}
	gone := deployer.Release{ID: "gone", Healthy: true, NoRollback: "the image is gone"}
	for _, step := range []struct {
		known       []deployer.Release
		newerFailed bool
		args        []string
		want        string
	}{
		{[]deployer.Release{release("r3", true, true), release("r2", false, false), gone, release("r1", false, true)}, false, nil, "r1"},
		// A newer release failed and r2 still serves, so going back means r2.
		{[]deployer.Release{release("r3", false, false), release("r2", true, true), release("r1", false, true)}, true, nil, "r2"},
		{[]deployer.Release{release("r3", false, true), release("r2", true, true), release("r1", false, true)}, false, nil, "r1"},
		// Argo CD could not deploy the newer one, which is not in the list then.
		{[]deployer.Release{release("r2", true, true), release("r1", false, true)}, true, nil, "r2"},
		{[]deployer.Release{release("r2", true, true), release("r1", false, true)}, false, []string{"r0"}, "r0"},
	} {
		target.Known, target.Current.NewerFailed = step.known, step.newerFailed
		c.run(&got, in(append(append([]string{"rollback"}, step.args...), "-y")...)...)
		planned := target.Planned()
		if got.Release != step.want || planned[len(planned)-1].Rollback != step.want {
			t.Errorf("rollback %v of %+v went to %q", step.args, step.known, got.Release)
		}
	}
}

func TestDeployCLILeavesDeploysToPeople(t *testing.T) {
	target := &deploytest.Target{Changes: deployChanges, Known: []deployer.Release{{ID: "r2", Current: true}, {ID: "r1", Healthy: true}}}
	d, ws := startDeployCLI(t, target)
	t.Setenv("KAJI_SESSION_ID", "se-1")
	for _, verb := range []string{"apply", "rollback", "destroy"} {
		for _, aimed := range [][]string{nil, {"--on", "elsewhere"}} {
			cliFails(t, d.Addr(), "a person has to apply the plan", append([]string{"deploy", verb, "prod", "--yes", "--workspace", ws.ID}, aimed...)...)
		}
		if _, err := runCLI(t, "--home", t.TempDir(), "deploy", verb, "prod", "--yes"); err == nil || !strings.Contains(err.Error(), "a person has to apply the plan") {
			t.Errorf("deploy %s --home: %v", verb, err)
		}
	}
	if planned := target.Planned(); len(planned) != 0 {
		t.Fatalf("planned %+v", planned)
	}
}

func TestDeployCLIOnConnectedHost(t *testing.T) {
	target := &deploytest.Target{Changes: deployChanges}
	remote, ws := startDeployCLI(t, target)
	d := startCLIDaemon(t)
	linkHost(t, d, remote, buildServer)
	addr := d.Addr()
	if got := cliJSON[deployResult](t, addr, onBuildServer("deploy", "apply", "prod", "-y", "--workspace", ws.ID)...); !got.Applied || len(got.Events) != 2 {
		t.Fatalf("apply = %+v", got)
	}
	cliFails(t, addr, "pass --workspace", onBuildServer("deploy", "targets")...)
	cliFails(t, addr, "kaji deploy releases prod --workspace "+ws.ID+" --on 'Build Server'", onBuildServer("deploy", "rollback", "prod", "-y", "--workspace", ws.ID)...)
}

func interruptSelf(t *testing.T) {
	if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(os.Interrupt) != nil {
		t.Error("the interrupt was not sent")
	}
}

func TestDeployCLIInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot interrupt itself on Windows")
	}
	target := &deploytest.Target{Changes: deployChanges}
	d, ws := startDeployCLI(t, target)
	interrupt := func() { interruptSelf(t) }
	stopped := make(chan struct{}, 1)
	target.Apply = func(ctx context.Context, emit func(deployer.Event)) error {
		interrupt()
		<-ctx.Done()
		emit(deployer.Event{Change: 0, Undone: true})
		stopped <- struct{}{}
		return ctx.Err()
	}
	for want, args := range map[string][]string{
		"stopped: changes already made stay, and the platform may go on with the rollout; run the same command again": {"apply", "prod"},
		"run rollback again and name release r1":                              {"rollback", "prod", "r1"},
		"stopped: part of it may be gone already; run the same command again": {"destroy", "prod"},
	} {
		out, err := runCLI(t, append([]string{"--host", d.Addr(), "-o", "json", "deploy", args[0], "--workspace", ws.ID, "-y"}, args[1:]...)...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("deploy %v: %v", args, err)
		}
		select {
		case <-stopped:
		default:
			t.Errorf("deploy %v ended before the daemon stopped", args)
		}
		var got deployResult
		if json.Unmarshal([]byte(out), &got) != nil || got.Applied || len(got.Events) != 1 || !got.Events[0].Undone {
			t.Errorf("deploy %v printed %q", args, out)
		}
	}

	target.Lines = []deployer.LogLine{{Text: "one"}}
	go func() {
		time.Sleep(3 * time.Second)
		interrupt()
	}()
	if out, err := runDeployText(t, d.Addr(), "deploy", "logs", "prod", "-f", "--workspace", ws.ID); err != nil || out != "one\n" {
		t.Errorf("logs -f printed %q, %v", out, err)
	}
}

// droppingProxy passes connections on to a daemon until drop cuts them all.
type droppingProxy struct {
	net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func startDroppingProxy(t *testing.T, addr string) *droppingProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &droppingProxy{Listener: ln}
	t.Cleanup(func() { ln.Close(); p.drop() })
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", addr)
			if err != nil {
				from.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, from, to)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(to, from) }()
			go func() { _, _ = io.Copy(from, to) }()
		}
	}()
	return p
}

func (p *droppingProxy) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, conn := range slices.Backward(p.conns) {
		conn.Close()
	}
	p.conns = nil
}

func TestDeployCLISurvivesALostConnection(t *testing.T) {
	target := &deploytest.Target{Changes: deployChanges}
	d, ws := startDeployCLI(t, target)
	proxy := startDroppingProxy(t, d.Addr())
	starts := 0
	target.Apply = func(ctx context.Context, emit func(deployer.Event)) error {
		starts++
		emit(deployer.Event{Change: 0, Done: true, Message: "one"})
		time.Sleep(200 * time.Millisecond)
		proxy.drop()
		time.Sleep(200 * time.Millisecond)
		if ctx.Err() != nil {
			return errors.New("the lost connection stopped the deploy")
		}
		emit(deployer.Event{Change: 1, Done: true, Message: "two"})
		return nil
	}
	got := cliJSON[deployResult](t, proxy.Addr().String(), "deploy", "apply", "prod", "-y", "--workspace", ws.ID)
	if !got.Applied || starts != 1 || len(got.Events) != 2 || got.Events[1].Message != "two" {
		t.Fatalf("apply = %+v after %d starts", got, starts)
	}
}

// Without a connection the daemon cannot be told to stop, and the command does not claim that it did.
func TestDeployCLIInterruptWithoutDaemon(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot interrupt itself on Windows")
	}
	target := &deploytest.Target{Changes: deployChanges}
	d, ws := startDeployCLI(t, target)
	proxy := startDroppingProxy(t, d.Addr())
	target.Apply = func(ctx context.Context, emit func(deployer.Event)) error {
		proxy.Close()
		proxy.drop()
		time.Sleep(500 * time.Millisecond)
		interruptSelf(t)
		<-ctx.Done()
		return ctx.Err()
	}
	_, err := runCLI(t, "--host", proxy.Addr().String(), "-o", "json", "deploy", "apply", "prod", "-y", "--workspace", ws.ID)
	if err == nil || !strings.Contains(err.Error(), "it may still make the changes; see kaji deploy status prod --workspace "+ws.ID) {
		t.Fatalf("apply ended with %v", err)
	}
}
