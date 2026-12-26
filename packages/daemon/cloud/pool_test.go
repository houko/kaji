//go:build !js

package cloud

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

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
		events := eventsOf(m)
		n := poolNode(t, m)
		pass(2 * time.Hour)
		if got := events(); got != "approved, created, ready" {
			t.Errorf("events = %s", got)
		}
		if w.alerts != 1 {
			t.Fatalf("%d alerts", w.alerts)
		}
		pass(3 * time.Hour)
		onlyNode(t, m, protocol.CloudNodePaused)
		if got := events(); got != "paused" {
			t.Errorf("events of the stop = %s", got)
		}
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
		if got := events(); got != "ready" {
			t.Errorf("events of the next day = %s", got)
		}
		if len(w.stopped) != 0 || len(w.scripts) != scripts+2 || !strings.Contains(w.scripts[scripts+1], "KAJI_TOKEN") {
			t.Fatalf("stopped = %v, %d scripts more, want the wait for the start and a token for the new address", w.stopped, len(w.scripts)-scripts)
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
