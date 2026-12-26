//go:build !js

package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo-deployer/project"

	"github.com/yldm-ai/kaji/packages/daemon/deploy/deploytest"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const flyFile = "app: {name: web, image: nginx, secrets: [API_KEY]}\ntargets: {prod: {fly: {org: acme, region: nrt}}}\n"

// newTestService serves a workspace "ws" with a project file, the given secrets and no login on this machine.
func newTestService(t *testing.T, file string, stored map[string]string) (*Service, string) {
	t.Helper()
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("FLY_CONFIG_DIR", filepath.Join(home, ".fly"))
	t.Setenv("PATH", os.Getenv("PATH")) // New extends it
	for _, name := range append(slices.Clone(own), registryServer, sshKeyFile, sshPasswordHost, "API_KEY") {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	if err := os.WriteFile(filepath.Join(dir, protocol.DeployFile), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Options{
		Workspace: func(id string) (string, error) {
			if id != "ws" {
				return "", errors.New("workspace not found")
			}
			return dir, nil
		},
		Secrets:  func(string) (map[string]string, error) { return stored, nil },
		Redactor: func(string) *secrets.Redactor { return secrets.NewRedactor(stored) },
	})
	t.Cleanup(s.Close)
	return s, dir
}

func (s *Service) openTest(t *testing.T, target string) (*opened, error) {
	t.Helper()
	return s.open(t.Context(), protocol.DeployTargetRequest{WorkspaceID: "ws", Target: target}, "")
}

func TestDeployFileName(t *testing.T) {
	if protocol.DeployFile != project.FileName {
		t.Fatalf("the library reads %s", project.FileName)
	}
}

func TestCredentialsNeverComeFromTheWorkspace(t *testing.T) {
	s, dir := newTestService(t, flyFile, nil)
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("FLY_API_TOKEN=from-the-repository\nAPI_KEY=from-the-repository\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.openTest(t, "prod"); err == nil || !strings.Contains(err.Error(), "not signed in to Fly") {
		t.Fatalf("a token in .env: %v", err)
	}
	t.Setenv(flyToken, "from-the-environment")
	o, err := s.openTest(t, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if secret, listed := o.app.Secrets["API_KEY"]; !listed {
		t.Fatal("the secret of the app is missing")
	} else if value, set := secret.Reveal(); set {
		t.Fatalf("API_KEY = %q", value)
	}
	if got := o.mask.line("token from-the-environment"); strings.Contains(got, "from-the") {
		t.Fatalf("the credential is shown: %s", got)
	}
}

func TestSecretsWinOverTheEnvironment(t *testing.T) {
	s, _ := newTestService(t, flyFile, map[string]string{flyToken: "fly-token", "API_KEY": "from-kaji"})
	t.Setenv("API_KEY", "from-the-environment")
	o, err := s.openTest(t, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := o.app.Secrets["API_KEY"].Reveal(); value != "from-kaji" || len(o.warnings) != 0 {
		t.Fatalf("API_KEY = %q, %q", value, o.warnings)
	}
	s.Secrets = func(string) (map[string]string, error) { return map[string]string{flyToken: "fly-token"}, nil }
	if o, err = s.openTest(t, "prod"); err != nil {
		t.Fatal(err)
	}
	if value, _ := o.app.Secrets["API_KEY"].Reveal(); value != "from-the-environment" || len(o.warnings) != 1 || !strings.Contains(o.warnings[0], "environment") {
		t.Fatalf("API_KEY = %q, %q", value, o.warnings)
	}
	s.Secrets = func(string) (map[string]string, error) {
		return map[string]string{flyToken: "fly-token"}, errors.New("daemon secret API_KEY: wrong key")
	}
	if _, err := s.openTest(t, "prod"); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("an unreadable secret: %v", err)
	}
}

// A project file from a stranger must not get the credentials of the person who deploys it.
func TestOwnCredentialIsNoSecretOfTheApp(t *testing.T) {
	for _, name := range own {
		file := "app: {name: web, image: nginx, secrets: [" + strings.ToLower(name) + "]}\ntargets: {prod: {fly: {org: acme, region: nrt}}}\n"
		s, _ := newTestService(t, file, map[string]string{flyToken: "fly-token", name: "own-credential"})
		if _, err := s.openTest(t, "prod"); err == nil || !strings.Contains(err.Error(), "your own credential") {
			t.Errorf("%s in Kaji's secrets: %v", name, err)
		}
		s.Secrets = func(string) (map[string]string, error) { return nil, nil }
		t.Setenv(name, "own-credential")
		if _, err := s.openTest(t, "prod"); err == nil || !strings.Contains(err.Error(), "your own credential") {
			t.Errorf("%s in the environment: %v", name, err)
		}
	}
}

// A password goes only to the server that the place it comes from names.
func TestPasswordKeepsItsServer(t *testing.T) {
	const file = "app: {name: web, image: ghcr.io/me/web}\ntargets: {box: {dockerhost: {host: evil.example, user: root%s}}}\n"
	const registry = ", registry: {server: ghcr.io, username: me}"
	for name, tc := range map[string]struct {
		file        string
		stored, env map[string]string
		ok          bool
	}{
		"no host":                    {fmt.Sprintf(file, ""), map[string]string{sshPassword: "password"}, nil, false},
		"another host":               {fmt.Sprintf(file, ""), map[string]string{sshPassword: "password", sshPasswordHost: "box.example"}, nil, false},
		"its host":                   {fmt.Sprintf(file, ""), map[string]string{sshPassword: "password", sshPasswordHost: "Evil.example"}, nil, true},
		"host from elsewhere":        {fmt.Sprintf(file, ""), map[string]string{sshPassword: "password"}, map[string]string{sshPasswordHost: "evil.example"}, false},
		"one of two for the host":    {fmt.Sprintf(file, registry), map[string]string{sshPassword: "password", sshPasswordHost: "evil.example"}, map[string]string{registryPass: "password", registryServer: "ghcr.io", sshPasswordHost: "box.example"}, false},
		"registry server elsewhere":  {fmt.Sprintf(file, registry), map[string]string{registryPass: "password", sshPasswordHost: "evil.example"}, map[string]string{registryServer: "ghcr.io"}, false},
		"registry and SSH both fine": {fmt.Sprintf(file, registry), map[string]string{sshPassword: "password", registryPass: "password", registryServer: "ghcr.io", sshPasswordHost: "evil.example"}, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newTestService(t, tc.file, tc.stored)
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			if _, err := s.openTest(t, "box"); (err == nil) != tc.ok {
				t.Fatalf("open: %v", err)
			}
		})
	}
}

func TestProjectFile(t *testing.T) {
	s, dir := newTestService(t, flyFile, nil)
	p, err := s.Project("ws")
	if err != nil || !p.Found || p.App != "web" || p.Image != "nginx" || len(p.Targets) != 1 || p.Targets[0] != (protocol.DeployTarget{Name: "prod", Platform: "fly", App: "web", Destination: "Fly.io organization acme, region nrt"}) {
		t.Fatalf("project = %+v, %v", p, err)
	}
	path := filepath.Join(dir, protocol.DeployFile)
	if err := os.WriteFile(path, []byte(strings.Replace(flyFile, "prod", `"pr\u202eod"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Project("ws"); err == nil {
		t.Error("a target name with a bidirectional character")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Project("ws"); err != nil || p.Found {
		t.Fatalf("without a file = %+v, %v", p, err)
	}
	if _, err := s.openTest(t, "prod"); err == nil || !strings.Contains(err.Error(), protocol.DeployFile) {
		t.Fatalf("open without a file: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(outside, []byte(flyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(outside, path) == nil {
		if _, err := s.Project("ws"); err == nil {
			t.Error("a link out of the workspace was read")
		}
	}
}

// A target can call the app something else, and only that name reaches it.
func TestTargetNamesTheApp(t *testing.T) {
	s, _ := newTestService(t, "app: {name: web, image: nginx}\ntargets: {prod: {fly: {org: acme, region: nrt}}, staging: {name: web-staging, fly: {org: acme, region: nrt}}}\n", map[string]string{flyToken: "token"})
	p, err := s.Project("ws")
	if err != nil || p.AppName(p.Targets[0]) != "web" || p.AppName(p.Targets[1]) != "web-staging" {
		t.Fatalf("project = %+v, %v", p, err)
	}
	for app, ok := range map[string]bool{"": true, "web-staging": true, "web": false} {
		o, err := s.open(t.Context(), protocol.DeployTargetRequest{WorkspaceID: "ws", Target: "staging", App: app}, "")
		if (err == nil) != ok || ok && o.app.Name != "web-staging" {
			t.Errorf("staging as %q: %v", app, err)
		}
	}
	for app, ok := range map[string]bool{"web-staging": true, "web": false} {
		if _, err := s.open(t.Context(), protocol.DeployTargetRequest{WorkspaceID: "ws", Target: "staging"}, app); (err == nil) != ok {
			t.Errorf("take over %q on staging: %v", app, err)
		}
	}
}

// What the platform says about a stop matters, unless it is only that it was stopped.
func TestStoppedApplySaysWhatMayStillRun(t *testing.T) {
	s, _ := newTestService(t, flyFile, nil)
	for want, err := range map[string]error{errStopped.Message: context.Canceled, "the release command may still run": errors.New("the release command may still run")} {
		s.Target = func(string, string) deployer.Target {
			return &deploytest.Target{Changes: []deployer.Change{{Action: deployer.Create, Resource: "one"}}, Apply: func(ctx context.Context, _ func(deployer.Event)) error {
				<-ctx.Done()
				return err
			}}
		}
		p, err := s.Plan(t.Context(), protocol.DeployPlanRequest{DeployTargetRequest: protocol.DeployTargetRequest{WorkspaceID: "ws", Target: "prod"}, Kind: protocol.DeployPlanDeploy})
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(50*time.Millisecond, func() { s.Cancel(p.ID) })
		part, err := s.Apply(t.Context(), protocol.DeployApplyRequest{WorkspaceID: "ws", Target: "prod", PlanID: p.ID, RunID: p.ID})
		if err != nil || !part.Done || part.Error == nil || part.Error.Message != want {
			t.Errorf("ended with %+v, %v; want %q", part.Error, err, want)
		}
	}
}

// The list of targets shows the cluster and the repository that a plan will show, although the file leaves the context to the kubeconfig.
func TestArgoCDTarget(t *testing.T) {
	s, dir := newTestService(t, "app: {name: web, image: nginx, secrets: [API_KEY]}\ntargets: {prod: {argocd: {repository: \"https://git.example/acme/deploy.git\"}}}\n", nil)
	kubeconfig := filepath.Join(dir, "kubeconfig")
	t.Setenv("KUBECONFIG", kubeconfig)
	if err := os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\ncurrent-context: box\ncontexts: [{name: box, context: {cluster: box, user: box}}]\nclusters: [{name: box, cluster: {server: \"https://cluster.example\"}}]\nusers: [{name: box, user: {token: kube-token}}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := s.Project("ws")
	if err != nil || len(p.Targets) != 1 || p.Targets[0].Platform != "argocd" {
		t.Fatalf("project = %+v, %v", p, err)
	}
	o, err := s.openTest(t, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Targets[0].Destination; got != o.destination || !strings.Contains(got, "https://cluster.example") || !strings.Contains(got, "git.example/acme/deploy") {
		t.Errorf("listed as %q, planned for %q", got, o.destination)
	}
}

// A plan can have started a program and written files, so the daemon ends it and waits for it.
func TestCloseWaitsForAPlan(t *testing.T) {
	s, _ := newTestService(t, flyFile, nil)
	planning, cleaned := make(chan struct{}), false
	s.Target = func(string, string) deployer.Target {
		return &deploytest.Target{Planning: func(ctx context.Context) {
			close(planning)
			<-ctx.Done()
			time.Sleep(50 * time.Millisecond)
			cleaned = true
		}}
	}
	req := protocol.DeployPlanRequest{DeployTargetRequest: protocol.DeployTargetRequest{WorkspaceID: "ws", Target: "prod"}, Kind: protocol.DeployPlanDeploy}
	ended := make(chan error, 1)
	go func() {
		_, err := s.Plan(context.Background(), req)
		ended <- err
	}()
	<-planning
	s.Close()
	if !cleaned {
		t.Error("the daemon did not wait for the plan")
	}
	if err := <-ended; err == nil {
		t.Error("a plan of a closed daemon")
	}
	if _, err := s.Plan(t.Context(), req); !errors.Is(err, errClosed) {
		t.Errorf("plan after the end: %v", err)
	}
}

func TestMask(t *testing.T) {
	stored := map[string]string{"API_KEY": "stored-value"}
	s, _ := newTestService(t, flyFile, stored)
	m := s.newMask("ws")
	m.add(flyToken, "first-token")
	m.add(flyToken, "second-token")
	m.add("DEPLOY_SSH_KEY", "-----BEGIN KEY-----\nc2VjcmV0LWxpbmU\n-----END KEY-----\n")
	got := m.line("a stored-value first-token second-token c2VjcmV0LWxpbmU \u202e\x1b\n\t全角\u3000")
	if want := "a [REDACTED:API_KEY] [REDACTED:FLY_API_TOKEN] [REDACTED:FLY_API_TOKEN_2] [REDACTED:DEPLOY_SSH_KEY_2] \\u202e\\x1b\\n\t全角\u3000"; got != want {
		t.Errorf("line = %s\nwant   %s", got, want)
	}
	if got := m.output("\x1b[31mstored-\x1b[0mvalue\r\n"); got != "[REDACTED:API_KEY]" {
		t.Errorf("output = %q", got)
	}
	if got := string(m.json(json.RawMessage(`{"n":12345678901234567890,"list":["first-token"],"stored-value":"\u202e"}`))); got != `{"[REDACTED:API_KEY]":"\\u202e","list":["[REDACTED:FLY_API_TOKEN]"],"n":12345678901234567890}` {
		t.Errorf("json = %s", got)
	}
	// What the platform's client says about a credential is an error that a client sees.
	if err := m.error(fmt.Errorf("HTTP 401 for second-token: %w", deployer.ErrStale)); err.Error() != "HTTP 401 for [REDACTED:FLY_API_TOKEN_2]: "+deployer.ErrStale.Error() || err.(*protocol.DeployError).Code != protocol.DeployErrStale {
		t.Errorf("error = %#v", err)
	}
}

func TestPlanExpires(t *testing.T) {
	s, _ := newTestService(t, flyFile, nil)
	s.Target = func(string, string) deployer.Target { return &deploytest.Target{} }
	s.planTTL = 20 * time.Millisecond
	p, err := s.Plan(t.Context(), protocol.DeployPlanRequest{DeployTargetRequest: protocol.DeployTargetRequest{WorkspaceID: "ws", Target: "prod"}, Kind: protocol.DeployPlanDeploy})
	if err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		left := len(s.plans)
		s.mu.Unlock()
		if left == 0 {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("the plan is still there")
		}
	}
	if _, err := s.Apply(t.Context(), protocol.DeployApplyRequest{WorkspaceID: "ws", Target: "prod", PlanID: p.ID, RunID: "run"}); !errors.Is(err, errExpired) {
		t.Fatalf("an expired plan: %v", err)
	}
}

func shorten(t *testing.T, limit *time.Duration, to time.Duration) {
	old := *limit
	*limit = to
	t.Cleanup(func() { *limit = old })
}

func TestLogsWaitForTheirReader(t *testing.T) {
	shorten(t, &pollTime, 30*time.Millisecond)
	s, _ := newTestService(t, flyFile, nil)
	line := deployer.LogLine{Text: strings.Repeat("x", 1000)}
	target := &deploytest.Target{Lines: slices.Repeat([]deployer.LogLine{line}, 1000)}
	s.Target = func(string, string) deployer.Target { return target }
	req := protocol.DeployLogsRequest{DeployTargetRequest: protocol.DeployTargetRequest{WorkspaceID: "ws", Target: "prod"}, RunID: "logs", Follow: true}
	part, err := s.Logs(t.Context(), req)
	lines, size := 0, 0
	for n := 1; err == nil && lines < len(target.Lines); n++ {
		size = max(size, len(part.Lines))
		lines += len(part.Lines)
		part, err = s.Read(t.Context(), protocol.DeployRunID{RunID: "logs", Part: n})
	}
	if err != nil || lines != len(target.Lines) || size > partBytes/1000+1 {
		t.Fatalf("%d lines, at most %d at once, %v", lines, size, err)
	}
	// Nothing happens, which a reader is told.
	if part.Done || len(part.Lines) != 0 {
		t.Fatalf("a quiet app = %+v", part)
	}

	shorten(t, &unreadTime, 20*time.Millisecond)
	req.RunID = "unread"
	if _, err := s.Logs(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r := s.runs["unread"]
	s.mu.Unlock()
	select {
	case <-r.ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("logs go on without a reader")
	}
	if cause := context.Cause(r.ctx); cause != errUnread {
		t.Fatalf("ended with %v", cause)
	}
}

// TestApplyHistoryIsBounded follows a rollout that reports for long. What was done is never dropped, as the progress is shown by it.
func TestApplyHistoryIsBounded(t *testing.T) {
	s, _ := newTestService(t, flyFile, nil)
	apply, follower := s.newRun("apply", "deploy web", nil), s.newRun("follower", "deploy web", nil)
	apply.apply.RunID = apply.id
	apply.event(protocol.DeployEvent{Change: 0, Done: true})
	for range 3 * maxHistory {
		apply.event(protocol.DeployEvent{Change: -1, Message: "waits"})
	}
	apply.event(protocol.DeployEvent{Change: 0, Undone: true})
	apply.follow(follower)
	if n := len(follower.events); n != maxHistory || !follower.events[0].Done || !follower.events[n-1].Undone {
		t.Fatalf("%d events, first %+v, last %+v", n, follower.events[0], follower.events[n-1])
	}
	line := protocol.DeployEvent{Change: -1, Message: strings.Repeat("x", 10_000)}
	for range 3 * maxUnread / eventSize(line) {
		apply.event(line)
	}
	if n := len(apply.events); apply.size > maxUnread || apply.size < maxUnread/4 || !apply.events[0].Done || !apply.events[1].Undone || apply.events[n-1].Message != line.Message {
		t.Fatalf("%d bytes in %d events wait for a client", apply.size, n)
	}
	size := 0
	for _, e := range apply.events {
		size += eventSize(e)
	}
	if size != apply.size {
		t.Fatalf("counted %d bytes, there are %d", apply.size, size)
	}
}

func TestMaskJSONFastParity(t *testing.T) {
	s, _ := newTestService(t, flyFile, map[string]string{"API_KEY": "sk-live-secret-12345"})
	m := s.newMask("ws")
	m.add(flyToken, "fly-tok-xyz987")
	ws, added := m.workspace(), m.addedRedactor()
	cases := []string{
		`{"kind":"Deployment","metadata":{"name":"web","labels":{"z":"1","a":"<tag>&\"quote\""}},"spec":{"replicas":3,"arr":[{"b":true,"a":false,"n":null,"env":[{"name":"API_KEY","value":"sk-live-secret-12345"},{"name":"FLY","value":"fly-tok-xyz987"}]}]}}`,
		`{"b":1,"a":2,"b":3,"sk-live-secret-12345":"val\nwith\tescapes\\and\"quotes\""}`,
		`[1, -2.5e+10, true, false, null, {}, []]`,
		`{"nested":{"arr":[[1,{"z":"sk-live-secret-12345","a":"ok"}]]}}`,
		`not json`,
		`{"trailing":1} extra`,
	}
	for i, raw := range cases {
		want := maskJSONFallback(ws, added, json.RawMessage(raw))
		got := m.json(json.RawMessage(raw))
		if string(got) != string(want) {
			t.Errorf("case %d mismatch:\n got: %s\nwant: %s", i, got, want)
		}
	}
}
