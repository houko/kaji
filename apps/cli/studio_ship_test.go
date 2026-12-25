//go:build !js

package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// checkedProvider is a scripted session whose work the daemon checks like that of a real one. The practice provider changes no files, so its deliveries can never be handed off, packaged or opened as a pull request. It answers as Antigravity, the only provider that may run its own swarm.
type checkedProvider struct{}

func (checkedProvider) ID() string { return "antigravity" }
func (checkedProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "antigravity", Label: "Scripted", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "antigravity", ID: "script", Label: "Script", IsDefault: true}}}
}
func (checkedProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (checkedProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (checkedProvider) RunTurn(_ context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if strings.HasPrefix(r.SessionID, "metadata-") {
		return providers.TurnResult{}, errors.New("metadata turns are not scripted")
	}
	file, text := "", "Done."
	switch {
	case strings.HasPrefix(r.Prompt, "/swarm "):
		file, text = "swarm.txt", "Swarm finished."
	case strings.HasPrefix(r.Prompt, "[Studio plan "):
		text = `[{"role":"Owner","task":"Do the work"}]`
	case strings.HasPrefix(r.Prompt, "[Studio tasks]") && strings.Contains(r.Prompt, "Use only ops, support or data"):
		text = `[{"title":"Write the runbook","department":"ops"}]`
	case strings.HasPrefix(r.Prompt, "[Studio tasks]"):
		text = `[{"title":"Build it","department":"engineering"}]`
	case strings.HasPrefix(r.Prompt, "[Studio manager]"):
		text = `{"action":"approve","reason":"Verified."}`
	case strings.HasPrefix(r.Prompt, "[Studio work ops]"):
		text = "Runbook written.\nACTION: echo shipped > \"$SHIPPED\" && echo announced -- announce the release\nACTION: echo broken; exit 3 -- fails\nACTION: true -- not needed"
	case strings.HasPrefix(r.Prompt, "[Studio work engineering]"):
		file, text = "game.txt", "Built the game."
	}
	if file != "" {
		if err := os.WriteFile(filepath.Join(r.Cwd, file), []byte(text), 0o600); err != nil {
			return providers.TurnResult{}, err
		}
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newShipRepo returns a project whose origin reads as GitHub but pushes to a local bare repository, which it returns too.
func newShipRepo(t *testing.T) (repo, remote string) {
	t.Helper()
	// Nothing in these tests may reach the real host behind the origin URL.
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	remote = filepath.Join(t.TempDir(), "remote.git")
	repo = filepath.Join(t.TempDir(), "rocket")
	testGit(t, t.TempDir(), "init", "-q", "--bare", remote)
	testGit(t, t.TempDir(), "init", "-q", "-b", "main", repo)
	testGit(t, repo, "commit", "-q", "--allow-empty", "-m", "Start")
	testGit(t, repo, "remote", "add", "origin", "https://github.com/acme/rocket.git")
	testGit(t, repo, "remote", "set-url", "--push", "origin", remote)
	return repo, remote
}

// installFakeGH puts a gh first on PATH that records its calls and answers from files in the returned directory: a "refuse" file fails pr create, a "blind" file makes pr view fail.
func installFakeGH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
dir="` + dir + `"
echo "$*" >> "$dir/calls"
case "$1 $2" in
"pr create")
	[ -e "$dir/refuse" ] && { echo "GraphQL: refused by the test" >&2; exit 1; }
	touch "$dir/created"
	echo "https://github.com/acme/rocket/pull/7" ;;
"pr view")
	[ -e "$dir/blind" ] || [ ! -e "$dir/created" ] && { echo "no pull requests found" >&2; exit 1; }
	echo '{"number":7,"title":"PR","state":"OPEN","url":"https://github.com/acme/rocket/pull/7","isDraft":true}' ;;
"auth status") ;;
*) echo "[]" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

type shipCLI struct {
	t    *testing.T
	addr string
}

func (c shipCLI) run(v any, args ...string) {
	c.t.Helper()
	// Fields left out of the answer must not keep what an earlier one set.
	reflect.ValueOf(v).Elem().SetZero()
	if err := json.Unmarshal([]byte(runCLICapture(c.t, c.addr, args...)), v); err != nil {
		c.t.Fatalf("kaji %v: %v", args, err)
	}
}

func (c shipCLI) refused(want string, args ...string) {
	c.t.Helper()
	if err := runCLIError(c.addr, args...); err == nil || !strings.Contains(err.Error(), want) {
		c.t.Fatalf("kaji %v: got %v, want an error with %q", args, err, want)
	}
}

// watch waits for work to settle. It drains the progress, which outgrows the pipe runCLICapture reads only at the end.
func (c shipCLI) watch(args ...string) {
	c.t.Helper()
	if out, err := runCLI(c.t, append([]string{"--host", c.addr, "studio", "watch", "--timeout", "90s"}, args...)...); err != nil {
		c.t.Fatalf("watch %v: %v\n%s", args, err, out)
	}
}

// deliver assigns work, waits for it and accepts it.
func (c shipCLI) deliver(args ...string) string {
	c.t.Helper()
	var it protocol.BotItem
	c.run(&it, append([]string{"studio", "assign"}, args...)...)
	c.watch(it.ID)
	c.run(&it, "studio", "accept", it.ID)
	return it.ID
}

// TestStudioShipCLI takes checked work out of the Studio through the commands an owner uses: hand off, open the pull request, package the release and run the actions a department proposed.
func TestStudioShipCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	gh := installFakeGH(t)
	repo, remote := newShipRepo(t)
	shipped := filepath.Join(t.TempDir(), "shipped")
	t.Setenv("SHIPPED", shipped)
	d, err := server.Start(server.Options{HomeDir: filepath.Join(t.TempDir(), "home"), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{checkedProvider{}, providers.NewMockProvider()}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c := shipCLI{t, d.Addr()}
	mark := func(name string, on bool) {
		t.Helper()
		path := filepath.Join(gh, name)
		if !on {
			err = os.Remove(path)
		} else {
			err = os.WriteFile(path, nil, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var lead protocol.Bot
	c.run(&lead, "bot", "create", "Lead", "--provider", "antigravity", "--model", "script")
	var projects []protocol.Project
	c.run(&projects, "project", "create", repo)
	on := []string{"--project", projects[0].ID, "--bot", lead.ID}
	const check = "test -f game.txt"

	t.Run("hand off and open a pull request", func(t *testing.T) {
		c := shipCLI{t, d.Addr()}
		var it protocol.BotItem
		c.run(&it, append([]string{"studio", "assign", "--room", "engineering", "--check", check, "Build the game"}, on...)...)
		id := it.ID
		c.watch(id)
		c.refused("sign off", "studio", "control", id, "handoff")
		c.run(&it, "studio", "accept", id)
		c.refused("hand", "studio", "control", id, "open-pr")
		c.refused("not found", "studio", "control", "nosuch", "open-pr")
		c.refused("not found", "studio", "control", "nosuch", "handoff")
		c.run(&it, "studio", "control", id, "handoff")
		if h := it.Studio.Handoff; h == nil || testGit(t, repo, "rev-parse", h.Branch) != h.Commit {
			t.Fatalf("handoff %+v", h)
		}

		mark("refuse", true)
		c.refused("refused by the test", "studio", "control", id, "open-pr")
		mark("refuse", false)
		// gh created the pull request but cannot show it: the daemon keeps the address gh printed.
		mark("blind", true)
		c.run(&it, "studio", "control", id, "open-pr")
		mark("blind", false)
		if got := it.Studio.Handoff.ChangeRequest; got != "https://github.com/acme/rocket/pull/7" {
			t.Fatalf("change request %q", got)
		}
		if got := testGit(t, remote, "rev-parse", it.Studio.Handoff.Branch); got != it.Studio.Handoff.Commit {
			t.Fatalf("pushed %s, handed off %s", got, it.Studio.Handoff.Commit)
		}

		id = c.deliver(append([]string{"--room", "engineering", "--check", check, "Build another"}, on...)...)
		c.run(&it, "studio", "control", id, "handoff")
		c.run(&it, "studio", "control", id, "open-pr", "--no-wait")
		if it.Studio.Handoff.ChangeRequestStatus != "opening" {
			t.Fatalf("--no-wait returned %+v", it.Studio.Handoff)
		}
		for deadline := time.Now().Add(20 * time.Second); it.Studio.Handoff.ChangeRequest == ""; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no pull request: %+v", it.Studio.Handoff)
			}
			c.run(&it, "studio", "show", id)
		}
		c.refused("release stage", "studio", "package", id)
	})

	t.Run("delivery and Antigravity swarm", func(t *testing.T) {
		c := shipCLI{t, d.Addr()}
		c.refused("--room product", append([]string{"studio", "assign", "--room", "engineering", "--delivery", "x"}, on...)...)
		id := c.deliver(append([]string{"--room", "product", "--delivery", "--check", check, "Deliver a product"}, on...)...)
		var it protocol.BotItem
		c.run(&it, "studio", "control", id, "handoff")
		if !it.Studio.Delivery || it.Studio.Seats != 3 || it.Studio.Handoff == nil {
			t.Fatalf("delivery %+v", it.Studio)
		}

		var before, after []protocol.Bot
		c.run(&before, "bot", "ls")
		c.refused("--provider antigravity", "studio", "assign", "--room", "product", "--agy-swarm", "--practice", "--recruit", "Wrong", "--provider", "demo", "x")
		c.refused("--room product", "studio", "assign", "--room", "ops", "--delivery", "--practice", "--recruit", "Wrong", "x")
		if c.run(&after, "bot", "ls"); len(after) != len(before) {
			t.Fatalf("a refused order hired someone: %d bots, then %d", len(before), len(after))
		}
		// Without --provider the daemon hires with its default provider, which may be Antigravity.
		cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err := cl.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		cfg, err := cl.GetDaemonConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		cfg.DefaultProvider = "antigravity"
		if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
		c.run(&it, "studio", "assign", "--room", "product", "--agy-swarm", "--practice", "--hold", "--recruit", "Default", "Swarm later")
		if it.Studio.Provider != "antigravity" {
			t.Fatalf("hired %s", it.Studio.Provider)
		}
		id = c.deliver(append([]string{"--room", "product", "--agy-swarm", "Swarm it"}, on...)...)
		if c.run(&it, "studio", "control", id, "handoff"); testGit(t, repo, "show", it.Studio.Handoff.Commit+":swarm.txt") != "Swarm finished." {
			t.Fatalf("swarm work was not handed off: %+v", it.Studio.Handoff)
		}
	})

	t.Run("package a release and run its actions", func(t *testing.T) {
		c := shipCLI{t, d.Addr()}
		var order protocol.BotItem
		c.run(&order, append([]string{"studio", "order", "--check", check, "--max-turns", "100", "--seats", "1", "Ship the game"}, on...)...)
		cycle := order.Studio.Cycle
		stage := func(n int) string {
			t.Helper()
			var items []protocol.BotItem
			c.run(&items, "studio", "ls", "--cycle", cycle)
			for _, it := range items {
				if it.Studio.Stage == n {
					return it.ID
				}
			}
			t.Fatalf("no stage %d in %s", n, cycle)
			return ""
		}
		c.watch("--cycle", cycle)
		release := stage(5)
		c.refused("approve a verified release", "studio", "package", release)
		c.refused("not found", "studio", "package", "nosuch")
		var it protocol.BotItem
		c.run(&it, "studio", "accept", release)
		var pkg protocol.StudioPackage
		c.run(&pkg, "studio", "package", release)
		zr, err := zip.OpenReader(pkg.Path)
		if err != nil {
			t.Fatalf("package %+v: %v", pkg, err)
		}
		zr.Close()

		c.watch("--cycle", cycle)
		ops := stage(6)
		c.refused("--action-id", "studio", "control", ops, "run-action")
		c.refused("", "studio", "control", ops, "run-action", "--action-id", "nosuch")
		c.run(&it, "studio", "control", ops, "run-action", "--action-id", "a1")
		if a := it.Studio.Actions[0]; a.Status != "done" || strings.TrimSpace(a.Output) != "announced" {
			t.Fatalf("action %+v", a)
		}
		if _, err := os.Stat(shipped); err != nil {
			t.Fatal(err)
		}
		c.refused("", "studio", "control", ops, "run-action", "--action-id", "a1")
		c.refused("broken", "studio", "control", ops, "run-action", "--action-id", "a2")
		c.run(&it, "studio", "control", ops, "dismiss-action", "--action-id", "a3")
		c.refused("", "studio", "control", ops, "run-action", "--action-id", "a3")
	})
}
