//go:build !js

package cloud

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// buy quotes and approves a node of the fake provider, which costs 0.25 USD per hour, so 6 USD per day.
func buy(t *testing.T, m *Manager, spec protocol.CloudNodeSpec) (protocol.CloudNode, error) {
	t.Helper()
	q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: spec})
	if err != nil {
		return protocol.CloudNode{}, err
	}
	return m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency, AcceptUnknownPrice: !q.Price.Known})
}

// signIn stores credentials for two providers and makes disks and addresses free, so that a node costs what its machine does.
func signIn(t *testing.T, w *world, m *Manager) {
	t.Helper()
	w.set(func() { w.pool.DiskGBMonthUSD, w.pool.AddressHourUSD = new(0.0), new(0.0) })
	for _, req := range []protocol.CloudLoginRequest{login("me"), {Provider: "gcp", Credentials: map[string]string{"serviceAccount": "key"}}} {
		if err := m.Login(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
}

func providerOf(t *testing.T, m *Manager, id string) protocol.CloudProvider {
	t.Helper()
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range st.Providers {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no provider %s", id)
	return protocol.CloudProvider{}
}

func wantBudget(t *testing.T, m *Manager, provider string, daily, spent, reserved float64) {
	t.Helper()
	b := providerOf(t, m, provider).Budget
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	if b == nil || b.DailyUSD != daily || !near(b.SpentUSD, spent) || !near(b.ReservedUSD, reserved) {
		t.Fatalf("budget of %s = %+v, want %v daily, %v spent, %v reserved", provider, b, daily, spent, reserved)
	}
}

var (
	atAWS = protocol.CloudNodeSpec{Provider: "aws", IdleMinutes: protocol.CloudIdleNever}
	atGCP = protocol.CloudNodeSpec{Provider: "gcp", IdleMinutes: protocol.CloudIdleNever}
)

// TestBudgetsAreSeparate: a full budget at one provider leaves the other's untouched. The fake clock starts at midnight UTC.
func TestBudgetsAreSeparate(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		signIn(t, w, m)
		wantBudget(t, m, "gcp", protocol.DefaultCloudDailyBudgetUSD, 0, 0)
		for range 5 {
			if _, err := buy(t, m, atAWS); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := buy(t, m, atAWS); err == nil || !strings.Contains(err.Error(), "daily budget for AWS is 30.00 USD") || !strings.Contains(err.Error(), "cloud.aws.daily_budget_usd") {
			t.Fatalf("a sixth node at AWS: %v", err)
		}
		wantBudget(t, m, "aws", 30, 0, 30)
		wantBudget(t, m, "gcp", 30, 0, 0)
		if _, err := buy(t, m, atGCP); err != nil {
			t.Fatalf("AWS used up the budget of Google Cloud: %v", err)
		}
		w.limit("gcp", 10)
		if _, err := buy(t, m, atGCP); err == nil || !strings.Contains(err.Error(), "daily budget for Google Cloud is 10.00 USD") {
			t.Fatalf("a second node over the configured budget: %v", err)
		}
		pass(2 * time.Hour)
		wantBudget(t, m, "aws", 30, 2.5, 30)
		wantBudget(t, m, "gcp", 10, 0.5, 6)
	})
}

// TestDestroyedNodesCountUntilTheDayEnds also over a restart of the daemon.
func TestDestroyedNodesCountUntilTheDayEnds(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		m := w.manager(t, dir)
		signIn(t, w, m)
		n, err := buy(t, m, atGCP)
		if err != nil {
			t.Fatal(err)
		}
		pass(8 * time.Hour)
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 {
			t.Fatalf("left over: %+v", nodes)
		}
		wantBudget(t, m, "gcp", 30, 2, 2)
		m.Close()

		m = w.manager(t, dir)
		defer m.Close()
		pass(time.Hour)
		wantBudget(t, m, "gcp", 30, 2, 2)
		w.limit("gcp", 7)
		if _, err := buy(t, m, atGCP); err != nil { // 2 USD and 15 hours for 3.75 USD
			t.Fatal(err)
		}
		if _, err := buy(t, m, atGCP); err == nil {
			t.Fatal("two nodes could cost 12 USD on a full day")
		}
		pass(16 * time.Hour)
		wantBudget(t, m, "gcp", 7, 0.25, 6) // the next day, one hour old
	})
}

func TestBudgetOfZeroAndNodesWithoutPrice(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		signIn(t, w, m)
		mystery := atAWS
		mystery.InstanceType = "mystery"
		if _, err := buy(t, m, mystery); err != nil {
			t.Fatal(err)
		}
		if b := providerOf(t, m, "aws").Budget; b.Uncounted != 1 || b.ReservedUSD != 0 {
			t.Fatalf("budget = %+v", b)
		}
		w.limit("aws", 0)
		for _, spec := range []protocol.CloudNodeSpec{atAWS, mystery} {
			if _, err := buy(t, m, spec); err == nil {
				t.Errorf("%q was created with a budget of 0", spec.InstanceType)
			}
		}
	})
}

// TestApprovedNodesComeBeforeThePool: the budget keeps the rest of the day for a node the user approved, and the pool gets what is left.
func TestApprovedNodesComeBeforeThePool(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.DiskGBMonthUSD, w.pool.AddressHourUSD = new(0.0), new(0.0) })
		w.limit("aws", 7)
		if _, err := buy(t, m, atAWS); err != nil {
			t.Fatal(err)
		}
		wantBudget(t, m, "aws", 7, 0, 6)
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		pooled := poolNode(t, m)
		wantBudget(t, m, "aws", 7, 0, 7)
		pass(6 * time.Hour)
		phases := map[bool]protocol.CloudNodePhase{}
		for _, n := range nodesOf(t, m) {
			phases[n.ID == pooled.ID] = n.Phase
		}
		if phases[true] != protocol.CloudNodePaused || phases[false] != protocol.CloudNodeReady {
			t.Fatalf("phases = %v, want the pool's node to stop and the approved one to go on", phases)
		}
		pass(17 * time.Hour)
		if b := providerOf(t, m, "aws").Budget; b.SpentUSD > 7 || b.ReservedUSD > 7.1 {
			t.Fatalf("budget = %+v", b)
		}
	})
}

func TestAllowedTypesAndConfiguredDefaults(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		signIn(t, w, m)
		quote := func(spec protocol.CloudNodeSpec) (protocol.CloudQuote, error) {
			return m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: spec})
		}
		q, err := quote(atGCP)
		if err != nil || q.Spec.Region != "asia-northeast1" || q.Spec.InstanceType != "e2-standard-2" || q.Spec.Image != protocol.CloudStockImage {
			t.Fatalf("defaults = %+v %v", q.Spec, err)
		}
		big := atGCP
		big.InstanceType = "n2-standard-64"
		if _, err := quote(big); err == nil || !strings.Contains(err.Error(), "cloud.gcp.allowed_types") {
			t.Fatalf("a type that is not allowed: %v", err)
		}
		w.set(func() {
			w.config = map[string]protocol.CloudProviderConfig{"gcp": {Region: "europe-west4", InstanceType: "n2-standard-64", AllowedTypes: []string{"n2-standard-64"}}}
		})
		q2, err := quote(atGCP)
		if err != nil || q2.Spec.Region != "europe-west4" || q2.Spec.InstanceType != "n2-standard-64" {
			t.Fatalf("configured defaults = %+v %v", q2.Spec, err)
		}
		if p := providerOf(t, m, "gcp"); p.Region != "europe-west4" || len(p.AllowedTypes) != 1 {
			t.Fatalf("status = %+v", p)
		}
		// The first quote is for a type that is no longer allowed.
		if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: "USD"}); err == nil || !strings.Contains(err.Error(), "allowed") {
			t.Fatalf("an old quote: %v", err)
		}
		w.set(func() {
			w.config = map[string]protocol.CloudProviderConfig{"gcp": {AllowedTypes: []string{protocol.CloudAnyType}}}
		})
		if _, err := quote(big); err != nil {
			t.Fatal(err)
		}
	})
}

type imageProvider struct{ fakeProvider }

func (imageProvider) ResolveImage(_ context.Context, _ protocol.CloudNodeSpec, _, image string) (string, error) {
	return "resolved/" + image, nil
}

func TestImageLayers(t *testing.T) {
	e, _ := lookup("gcp")
	c := protocol.CloudProviderConfig{Image: "base", Images: map[string]string{"base": "kaji-base", "go": "kaji-go-{arch}"}}
	for _, tc := range []struct {
		layer  string
		config protocol.CloudProviderConfig
		want   string
	}{
		{e.defaultImage(protocol.CloudProviderConfig{}), protocol.CloudProviderConfig{}, "stock"},
		{e.defaultImage(c), c, "resolved/kaji-base"},
		{"go", c, "resolved/kaji-go-arm64"},
		{protocol.CloudStockImage, c, "stock"},
		{"rust", c, ""},
	} {
		o, err := e.image(t.Context(), imageProvider{}, tc.config, Offer{Spec: protocol.CloudNodeSpec{Image: tc.layer}, Arch: arm64, Image: "stock"})
		if tc.want == "" {
			if err == nil || !strings.Contains(err.Error(), "choose one of base, go, ubuntu") {
				t.Errorf("%q: %v", tc.layer, err)
			}
		} else if err != nil || o.Image != tc.want || o.Spec.Image == "" {
			t.Errorf("%q: %+v %v, want %s", tc.layer, o, err, tc.want)
		}
	}
	if _, err := e.image(t.Context(), fakeProvider{}, c, Offer{}); err == nil {
		t.Error("a provider without custom images took one")
	}
}

// TestUnreadableSpendStopsApprovals and leaves the rest of the status readable.
func TestUnreadableSpendStopsApprovals(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		signIn(t, w, m)
		w.set(func() { w.ledgerErr = errors.New("disk full") })
		if _, err := buy(t, m, atGCP); err == nil || !strings.Contains(err.Error(), "budget is unknown") {
			t.Fatalf("approved without knowing the budget: %v", err)
		}
		if b := providerOf(t, m, "gcp").Budget; b != nil {
			t.Fatalf("budget = %+v", b)
		}
	})
}
