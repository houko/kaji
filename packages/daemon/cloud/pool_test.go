//go:build !js

package cloud

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const testRepo = "https://github.com/acme/app.git"

// poolBubble is a bubble in which the user approved the pool.
func poolBubble(t *testing.T, fn func(t *testing.T, w *world, m *Manager)) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Enabled = true
			w.pool.Types = map[string]float64{"t3.large": 0.25}
		})
		if err := m.Login(t.Context(), login("me")); err != nil {
			t.Fatal(err)
		}
		fn(t, w, m)
	})
}

func poolNode(t *testing.T, m *Manager) protocol.CloudNode {
	t.Helper()
	q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Repo: testRepo}})
	if err != nil || !q.Covered {
		t.Fatalf("quote = %+v, %v", q, err)
	}
	n, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestNodeGetsKeysOfItsOwn(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.missing = "missing: go\n"
			w.unready[protocol.EveryAPICodexProviderID] = "codex CLI not found on PATH"
		})
		n := poolNode(t, m)
		pass(time.Minute)
		ready := onlyNode(t, m, protocol.CloudNodeReady)
		if ready.Spec.Layers != "go" || ready.Spec.Region != "ap-northeast-1" || !strings.Contains(ready.Missing, "go; everyapi-codex (codex CLI") {
			t.Fatalf("node = %+v", ready)
		}
		if !w.keys[keyName(n.ID)] || w.deployKeys["acme/app "+keyName(n.ID)] != "ssh-ed25519 AAAA node" {
			t.Fatalf("keys = %v, deploy keys = %v", w.keys, w.deployKeys)
		}
		if strings.Contains(w.userData, "sk-") {
			t.Fatal("the user data holds a key, which any program on the node can read")
		}
		for _, s := range w.scripts {
			if strings.Contains(s, "sk-"+keyName(n.ID)) {
				t.Fatal("a script holds the key in clear text")
			}
		}
		// While its keys cannot be revoked the node stays listed, but it costs nothing.
		w.set(func() { w.accessErr = errors.New("not signed in") })
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if left := onlyNode(t, m, protocol.CloudNodeDestroying); !strings.Contains(left.Error, "could not be revoked") || len(w.machines) != 0 {
			t.Fatalf("node = %+v, machines = %v", left, w.machines)
		}
		if b := providerOf(t, m, "aws").Budget; b.HourlyUSD != 0 {
			t.Fatalf("a machine that is gone costs %v per hour", b.HourlyUSD)
		}
		w.set(func() { w.accessErr = nil })
		pass(destroyRetryMax)
		if len(nodesOf(t, m)) != 0 || len(w.keys) != 0 || len(w.deployKeys) != 0 {
			t.Fatalf("left over: %v %v", w.keys, w.deployKeys)
		}
	})
}

func TestNodeWithoutAProviderIsDestroyed(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			for _, id := range []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID} {
				w.unready[id] = "not found"
			}
		})
		poolNode(t, m)
		pass(5 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, "no agent provider works") || len(w.keys) != 0 || len(w.machines) != 0 {
			t.Fatalf("node = %+v, keys = %v", n, w.keys)
		}
		if coming, why := m.Grow(Want{Key: "a"}); coming || !strings.Contains(why, "did not come up") {
			t.Fatalf("grow after a failure = %v %q", coming, why)
		}
	})
}

func TestQuoteNeedsAnEveryAPISignIn(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.accessErr = errors.New("not signed in") })
		if _, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{}); err == nil || !strings.Contains(err.Error(), "everyapi_key_days") {
			t.Fatalf("err = %v", err)
		}
		w.set(func() { w.pool.EveryAPIKeyDays = new(0) })
		if _, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestPoolCoversWhatTheUserApproved(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		for name, c := range map[string]struct {
			spec protocol.CloudNodeSpec
			set  func()
			want string
		}{
			"covered":    {},
			"type":       {spec: protocol.CloudNodeSpec{InstanceType: "m7i.large"}, want: "cloud_pool.types"},
			"region":     {spec: protocol.CloudNodeSpec{Region: "us-east-1"}, want: "ap-northeast-1 only"},
			"provider":   {spec: protocol.CloudNodeSpec{Provider: "azure"}, want: "aws"},
			"off":        {set: func() { w.pool.Enabled = false }, want: "kaji cloud pool enable"},
			"dearer":     {set: func() { w.pool.Types = map[string]float64{"t3.large": 0.2} }, want: "more than the 0.2"},
			"hourly cap": {set: func() { w.pool.HourlyCapUSD = new(0.2) }, want: "hourly_cap_usd"},
			"daily cap": {set: func() {
				w.config = map[string]protocol.CloudProviderConfig{"aws": {DailyBudgetUSD: new(0.01)}}
			}, want: "daily_budget_usd"},
			"unknown type": {spec: protocol.CloudNodeSpec{InstanceType: "mystery"}, set: func() { w.pool.Types = map[string]float64{"mystery": 0.1} }},
		} {
			before, config := w.pool, w.config
			w.set(func() {
				if c.set != nil {
					c.set()
				}
				if c.spec.Provider == "azure" {
					w.secrets[credentialsKey("azure")] = "{}"
				}
			})
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: c.spec})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if q.Covered != (c.want == "") || !strings.Contains(q.NotCovered, c.want) {
				t.Errorf("%s: covered = %v, %q", name, q.Covered, q.NotCovered)
			}
			if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true}); (err == nil) != q.Covered {
				t.Errorf("%s: approve = %v", name, err)
			}
			w.set(func() { w.pool, w.config = before, config })
			for _, n := range nodesOf(t, m) {
				_ = m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true})
			}
			pass(5 * time.Minute)
		}
	})
}

// TestDailyCapHolds: a day never costs much more than its cap, the idle node goes, the one with work is stopped and goes on the next day. The bubble starts at midnight UTC.
func TestDailyCapHolds(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.DailyAlertUSD = new(0.5)
			w.activity.Working = []string{"1 running session"}
		})
		w.limit("aws", 1)
		n := poolNode(t, m)
		pass(2 * time.Hour)
		if w.alerts != 1 {
			t.Fatalf("%d alerts", w.alerts)
		}
		pass(3 * time.Hour)
		onlyNode(t, m, protocol.CloudNodePaused)
		if !w.stopped[n.ID] || w.destroys != 0 {
			t.Fatalf("stopped = %v, destroys = %d", w.stopped, w.destroys)
		}
		if m.Placeable(n.HostID) {
			t.Error("placement may choose a stopped node")
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID}); err == nil {
			t.Error("a stopped node with work was destroyed without force")
		}
		pass(18 * time.Hour)
		if b := providerOf(t, m, "aws").Budget; b.SpentUSD > 1 || b.SpentUSD < 0.8 {
			t.Fatalf("spent %v of 1", b.SpentUSD)
		}
		scripts := len(w.scripts)
		pass(2 * time.Hour)
		onlyNode(t, m, protocol.CloudNodeReady)
		if len(w.stopped) != 0 || len(w.scripts) != scripts+1 {
			t.Fatalf("stopped = %v, %d scripts more, want only the wait for the start", w.stopped, len(w.scripts)-scripts)
		}
		// Without work it is destroyed instead.
		w.set(func() { w.activity = protocol.CloudActivity{}; w.quiet = 0 })
		w.limit("aws", 0.1)
		pass(5 * time.Minute)
		if len(nodesOf(t, m)) != 0 {
			t.Fatalf("nodes = %+v", nodesOf(t, m))
		}
	})
}

func TestStoredImagesCount(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.images = []StoredImage{{ID: "ami-1", GB: 730}, {ID: "ami-2", GB: 730}} })
		pass(imagesInterval + time.Minute)
		if b := providerOf(t, m, "aws").Budget; b.Images != 2 || b.ImagesGB != 1460 || b.HourlyUSD < 0.0999 || b.HourlyUSD > 0.1001 {
			t.Fatalf("budget = %+v", b)
		}
	})
}

func TestGrowMakesOneNodeForSeveralSessions(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createTime = time.Minute })
		ask := func(keys ...string) {
			t.Helper()
			for range 5 {
				for _, key := range keys {
					if coming, why := m.Grow(Want{Key: key, Repo: testRepo, Provider: protocol.EveryAPIClaudeProviderID}); !coming {
						t.Fatalf("nothing comes: %s", why)
					}
				}
				pass(2 * time.Second)
			}
		}
		ask("a", "b")
		if nodes := nodesOf(t, m); len(nodes) != 1 || !nodes[0].Pool || nodes[0].Spec.Repo != testRepo || m.Placeable(nodes[0].HostID) {
			t.Fatalf("nodes = %+v", nodes)
		}
		ask("a", "b", "c")
		if nodes := nodesOf(t, m); len(nodes) != 2 || m.Coming() == "" {
			t.Fatalf("%d nodes for 3 sessions", len(nodes))
		}
		if coming, why := m.Grow(Want{Key: "x", Provider: "cursor"}); coming || !strings.Contains(why, "cloud_pool.providers") {
			t.Fatalf("grow for another provider = %v %q", coming, why)
		}
		w.set(func() { w.pool.Enabled = false })
		if coming, why := m.Grow(Want{Key: "a"}); coming || why != "" {
			t.Fatalf("the pool is off: %v %q", coming, why)
		}
	})
}

// TestGrowWaitsForANodeThatJustBecameReady: placement learns a moment later that the node takes work, and a second node for the same work would only cost money.
func TestGrowWaitsForANodeThatJustBecameReady(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		ask := func() bool { coming, _ := m.Grow(Want{Key: "a", Repo: testRepo}); return coming }
		ask()
		for range 60 {
			if pass(time.Second); nodesOf(t, m)[0].Phase == protocol.CloudNodeReady {
				break
			}
		}
		onlyNode(t, m, protocol.CloudNodeReady)
		if !ask() {
			t.Fatal("the node that just became ready is not on its way")
		}
		pass(time.Second)
		onlyNode(t, m, protocol.CloudNodeReady)
		pass(settling)
		ask()
		pass(time.Second)
		if n := len(nodesOf(t, m)); n != 2 {
			t.Fatalf("%d nodes, want another for work that the first one does not take", n)
		}
	})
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
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{})
		if err != nil {
			t.Fatal(err)
		}
		n, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true})
		if err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if got := onlyNode(t, m, protocol.CloudNodeReady).Spec.Layers; got != "" {
			t.Fatalf("layers without a project = %q", got)
		}
		var said []string
		for range 2 {
			if err := m.Prepare(t.Context(), n.HostID, testRepo, func(s string) { said = append(said, s) }); err != nil {
				t.Fatal(err)
			}
		}
		if got := onlyNode(t, m, protocol.CloudNodeReady).Spec.Layers; got != "go" || len(w.deployKeys) != 1 || len(said) != 3 {
			t.Fatalf("layers = %q, deploy keys = %v, said %q", got, w.deployKeys, said)
		}
		if err := m.Prepare(t.Context(), "other", testRepo, nil); err != nil {
			t.Fatal(err)
		}
	})
}

func TestBestImage(t *testing.T) {
	image := func(id, arch, layers, date string) ec2types.Image {
		return ec2types.Image{ImageId: aws.String(id), Architecture: ec2types.ArchitectureValues(arch), CreationDate: aws.String(date), Tags: []ec2types.Tag{{Key: aws.String(imageLayersTag), Value: aws.String(layers)}}}
	}
	images := []ec2types.Image{
		image("base", "x86_64", "base", "2026-12-20"), image("go-old", "x86_64", "base,go", "2026-12-19"), image("go", "x86_64", "base,go", "2026-12-21"),
		image("all", "x86_64", "base,go,node,rust", "2026-12-22"), image("arm", "arm64", "base,go", "2026-12-23"),
	}
	for want, c := range map[string]struct {
		arch   string
		layers []string
	}{"go": {amd64, []string{"go"}}, "base": {amd64, nil}, "all": {amd64, []string{"go", "node"}}, "arm": {arm64, []string{"rust"}}} {
		if best, _ := bestImage(images, c.arch, c.layers); aws.ToString(best.ImageId) != want {
			t.Errorf("image for %v on %s = %s, want %s", c.layers, c.arch, aws.ToString(best.ImageId), want)
		}
	}
	if _, ok := bestImage(nil, amd64, nil); ok {
		t.Error("found an image among none")
	}
}
