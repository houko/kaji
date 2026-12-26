//go:build !js

package cloud

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const testRepo = "https://github.com/acme/app.git"

func TestNodeGetsDeployKeysOfItsOwn(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Projects = &[]string{"git@github.com:acme/lib.git", testRepo}
			w.unready[protocol.EveryAPICodexProviderID] = "codex CLI not found on PATH"
		})
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base"}, "")
		pass(time.Minute)
		ready := onlyNode(t, m, protocol.CloudNodeReady)
		if !strings.Contains(ready.Missing, "Not ready: everyapi-codex (codex CLI") {
			t.Fatalf("node = %+v", ready)
		}
		if len(w.deployKeys) != 2 || w.deployKeys["acme/app "+tokenName(n.ID)] != "ssh-ed25519 AAAA node" || len(w.cloned) != 2 {
			t.Fatalf("deploy keys = %v, cloned %v", w.deployKeys, w.cloned)
		}
		// While its keys cannot be removed the node stays listed, but its machine is gone and no longer counts.
		w.set(func() { w.gitHubErr = errors.New("not signed in") })
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if left := onlyNode(t, m, protocol.CloudNodeDestroying); !strings.Contains(left.Error, "could not be removed") || len(w.machines) != 0 || len(w.tokens) != 0 {
			t.Fatalf("node = %+v, machines = %v, tokens = %v", left, w.machines, w.tokens)
		}
		spent := providerOf(t, m, "aws").Budget.SpentUSD
		pass(time.Hour)
		if after := providerOf(t, m, "aws").Budget.SpentUSD; after != spent {
			t.Fatalf("a machine that is gone went on costing money: %v, then %v", spent, after)
		}
		w.set(func() { w.gitHubErr = nil })
		pass(destroyRetryMax)
		if len(nodesOf(t, m)) != 0 || len(w.deployKeys) != 0 {
			t.Fatalf("left over: %v", w.deployKeys)
		}
	})
}

// TestNodeWithoutGitHubAccessStillWorks: a public repository can be cloned without a key.
func TestNodeWithoutGitHubAccessStillWorks(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.gitHubErr = errors.New("not signed in") })
		order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base"}, "")
		pass(time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeReady); !strings.Contains(n.Missing, "cannot push to acme/app") || len(w.cloned) != 1 {
			t.Fatalf("node = %+v, cloned %v", n, w.cloned)
		}
	})
}

func TestNodeWithoutAProviderIsDestroyed(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.tokenErr = errors.New("no account")
			for _, id := range []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID} {
				w.unready[id] = "not found"
			}
		})
		order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base"}, "")
		pass(5 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, "no agent provider works") || !strings.Contains(n.Error, "not signed in to EveryAPI: no account") || len(w.deployKeys) != 0 || len(w.machines) != 0 {
			t.Fatalf("node = %+v, deploy keys = %v", n, w.deployKeys)
		}
	})
}

// TestProvidersThatANodeCannotHaveAreNotAskedFor: plain Ubuntu was chosen without agents, and without a token none works through EveryAPI.
func TestProvidersThatANodeCannotHaveAreNotAskedFor(t *testing.T) {
	pool, _, _ := protocol.CloudPoolConfig{Providers: &[]string{protocol.EveryAPIClaudeProviderID, "claude"}}.Resolve(nil)
	for _, c := range []struct {
		image string
		quota float64
		want  int
	}{{"base", 50, 2}, {"base", 0, 1}, {protocol.CloudStockImage, 0, 0}} {
		rec := store.CloudNodeRecord{TokenQuotaUSD: c.quota}
		rec.Node.Spec.Image = c.image
		if got := wantedProviders(rec, pool); len(got) != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestExclusiveNodeIsNotPlaceable(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{Exclusive: true}, "")
		pass(time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		if m.Placeable(n.HostID) || !m.Placeable("other") || !m.Placeable("") {
			t.Fatal("placement may choose the exclusive node, or no other host")
		}
	})
}

func TestPrepareForAnotherProject(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{Image: "base"}, "")
		pass(time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		w.set(func() { w.project = dir })
		var said []string
		for range 2 {
			if err := m.Prepare(t.Context(), n.HostID, testRepo, func(s string) { said = append(said, s) }); err != nil {
				t.Fatal(err)
			}
		}
		if len(w.deployKeys) != 1 || len(said) != 2 || !slices.ContainsFunc(w.scripts, func(s string) bool { return strings.HasSuffix(s, " install go </dev/null\n") }) {
			t.Fatalf("deploy keys = %v, said %q", w.deployKeys, said)
		}
		if err := m.Prepare(t.Context(), "other", testRepo, nil); err != nil {
			t.Fatal(err)
		}
	})
}

func shell(t *testing.T, script string, env ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("nodes run Linux")
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-s")
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

// TestGitSSH: GitHub knows a deploy key for one repository only, so Git has to use the right one.
func TestGitSSH(t *testing.T) {
	home := t.TempDir()
	keys := filepath.Join(home, ".config", "kaji-node", "keys")
	if err := os.MkdirAll(keys, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"acme+app", "acme+app.pub", "acme+lib"} {
		if err := os.WriteFile(filepath.Join(keys, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	for name, body := range map[string]string{"ssh": "#!/bin/sh\necho \"$2\"\n", "git-ssh": gitSSH} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for command, want := range map[string]string{
		`git-ssh git@github.com "git-upload-pack 'acme/lib.git'"`:                "acme+lib",
		`git-ssh -o SendEnv=X git@github.com "git-receive-pack '/Acme/App.git'"`: "acme+app",
		`git-ssh git@github.com "git-upload-pack 'acme/other.git'"`:              "acme+app",
	} {
		if got := strings.TrimSpace(shell(t, command+"\n", "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"))); got != filepath.Join(keys, want) {
			t.Errorf("%s uses %q, want %s", command, got, want)
		}
	}
}
