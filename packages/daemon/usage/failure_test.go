//go:build !js

package usage

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// codexAccount is a usage service that reads only Codex, from a server a test answers for, with the sign-in a test writes.
type codexAccount struct {
	*Service
	t    *testing.T
	home string
}

func newCodexAccount(t *testing.T, answer http.HandlerFunc) codexAccount {
	t.Helper()
	srv := httptest.NewServer(answer)
	t.Cleanup(srv.Close)
	a := codexAccount{Service: NewService(nil), t: t, home: t.TempDir()}
	t.Setenv("CODEX_HOME", a.home)
	a.endpoints.Codex = srv.URL
	a.SetPluginFilter(func(id string) bool { return id == "codex-usage-source" })
	a.signIn("first")
	return a
}

func (a codexAccount) signIn(user string) {
	a.t.Helper()
	// Two people of one workspace share its account ID.
	if err := os.WriteFile(filepath.Join(a.home, "auth.json"), fmt.Appendf(nil, `{"tokens":{"access_token":%q,"account_id":"workspace"}}`, user), 0o600); err != nil {
		a.t.Fatal(err)
	}
}

func (a codexAccount) read(force bool) protocol.UsageSnapshot {
	a.t.Helper()
	snaps := a.Snapshot(context.Background(), force)
	if len(snaps) != 1 || snaps[0].Provider != "codex" {
		a.t.Fatalf("want the Codex snapshot alone, got %+v", snaps)
	}
	return snaps[0]
}

// writeUsage answers with a five-hour and a weekly window. The balance is a string, as Codex also reports it.
func writeUsage(w http.ResponseWriter, fiveHour, weekly float64, fiveHourReset, weeklyReset time.Time) {
	_, _ = fmt.Fprintf(w, `{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":%v,"reset_at":%d,"limit_window_seconds":18000},"secondary_window":{"used_percent":%v,"reset_at":%d,"limit_window_seconds":604800}},"credits":{"balance":"24.5"}}`,
		fiveHour, fiveHourReset.Unix(), weekly, weeklyReset.Unix())
}

// A reading that fails keeps the windows of the one before, says why, and drops them as soon as they may be another account's.
func TestFailedReadingKeepsTheAccountsWindows(t *testing.T) {
	var status atomic.Int64
	status.Store(http.StatusOK)
	stall := make(chan struct{})
	a := newCodexAccount(t, func(w http.ResponseWriter, r *http.Request) {
		switch code := int(status.Load()); code {
		case http.StatusOK:
			writeUsage(w, 42, 18, time.Now().Add(2*time.Hour), time.Now().Add(96*time.Hour))
		case 0:
			select {
			case <-stall:
			case <-r.Context().Done():
			}
		default:
			w.WriteHeader(code)
		}
	})
	defer close(stall)

	first := a.read(true)
	if first.Status != "ok" || len(first.Metrics) != 3 || first.Metrics[2].Used != 24.5 {
		t.Fatalf("first reading = %+v", first)
	}
	expectKept := func(code string, fiveHour float64, readAt time.Time) {
		t.Helper()
		snap := a.read(true)
		if snap.Status != "error" || snap.ErrorCode != code || snap.Error == "" {
			t.Fatalf("want error %q, got status %q code %q (%s)", code, snap.Status, snap.ErrorCode, snap.Error)
		}
		if len(snap.Metrics) != 3 || snap.Metrics[0].ID != "five_hour" || snap.Metrics[0].UsedPercent != fiveHour || snap.Metrics[1].UsedPercent != 18 || snap.UsedPercent != fiveHour || snap.Plan != "plus" {
			t.Fatalf("the windows were not kept: %+v", snap)
		}
		if !snap.FetchedAt.Equal(readAt) {
			t.Fatalf("kept windows claim to be read at %v, want %v", snap.FetchedAt, readAt)
		}
	}
	status.Store(http.StatusTooManyRequests)
	expectKept(protocol.UsageErrorRateLimited, 42, first.FetchedAt)
	if w := a.Windows("codex"); len(w) != 3 {
		t.Fatalf("Windows = %+v, want the kept ones", w)
	}

	// A running session still reports its account while the endpoint refuses.
	observed, ok := a.Observe(Observation{Provider: "codex", Windows: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 55}}})
	if !ok || observed.Metrics[0].UsedPercent != 55 {
		t.Fatalf("an observation did not merge into kept windows: ok=%v %+v", ok, observed)
	}
	status.Store(http.StatusUnauthorized)
	expectKept(protocol.UsageErrorExpired, 55, observed.FetchedAt)
	status.Store(http.StatusBadGateway)
	expectKept(protocol.UsageErrorUnreachable, 55, observed.FetchedAt)
	status.Store(0)
	a.httpCli.Timeout = 100 * time.Millisecond
	expectKept(protocol.UsageErrorUnreachable, 55, observed.FetchedAt)
	a.httpCli.Timeout = 5 * time.Second

	// Another sign-in is another account, whose usage is not known until it is read.
	status.Store(http.StatusTooManyRequests)
	a.signIn("second")
	other := a.read(true)
	if other.Status != "error" || other.ErrorCode != protocol.UsageErrorRateLimited || other.UsedPercent != 0 || other.Plan != "" || hasQuota(other) {
		t.Fatalf("another account shows the windows of the first: %+v", other)
	}
	if w := a.Windows("codex"); w != nil {
		t.Fatalf("Windows = %+v for an account that was never read", w)
	}
	if _, ok := a.Observe(Observation{Provider: "codex", Windows: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 60}}}); ok {
		t.Fatal("an observation merged into a snapshot without windows")
	}
	// Going back to the first account does not bring its old windows back either.
	a.signIn("first")
	if again := a.read(true); hasQuota(again) {
		t.Fatalf("dropped windows came back: %+v", again)
	}

	status.Store(http.StatusOK)
	if snap := a.read(true); snap.Status != "ok" || snap.Error != "" || snap.ErrorCode != "" || snap.UsedPercent != 42 {
		t.Fatalf("a reading that works again = %+v", snap)
	}
}

func TestFailedReadingDropsWindowsThatHaveAllReset(t *testing.T) {
	var fail atomic.Bool
	a := newCodexAccount(t, func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		writeUsage(w, 97, 80, time.Now().Add(-time.Minute), time.Now().Add(-time.Second))
	})
	a.read(true)
	fail.Store(true)
	if snap := a.read(true); snap.Status != "error" || hasQuota(snap) || snap.UsedPercent != 0 {
		t.Fatalf("windows were kept past their resets: %+v", snap)
	}
}

// Overlapping requests share one reading, and a client that leaves does not end it for the others.
func TestSnapshotRequestsShareOneReading(t *testing.T) {
	var asked atomic.Int64
	arrived, answer := make(chan struct{}), make(chan struct{})
	a := newCodexAccount(t, func(w http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) == 1 {
			close(arrived)
		}
		<-answer
		writeUsage(w, 42, 18, time.Now().Add(2*time.Hour), time.Now().Add(96*time.Hour))
	})

	ctx, leave := context.WithCancel(context.Background())
	left := make(chan struct{})
	go func() {
		defer close(left)
		a.Snapshot(ctx, false)
	}()
	<-arrived
	var wg sync.WaitGroup
	got := make([][]protocol.UsageSnapshot, 2)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = a.Snapshot(context.Background(), false)
		}()
	}
	leave()
	select {
	case <-left:
	case <-time.After(4 * time.Second):
		t.Error("a client that left still waits for the reading")
	}
	close(answer)
	wg.Wait()
	for _, snaps := range got {
		if len(snaps) != 1 || snaps[0].UsedPercent != 42 {
			t.Fatalf("a joined request got %+v", snaps)
		}
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("overlapping requests asked the provider %d times, want once", n)
	}
}

// A window that resets ends the cache early, once: the reading after it is as fresh as any other.
func TestResetEndsTheCache(t *testing.T) {
	var asked atomic.Int64
	a := newCodexAccount(t, func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		writeUsage(w, 97, 18, time.Now().Add(2*time.Hour), time.Now().Add(96*time.Hour))
	})
	a.read(false)
	a.read(false)
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times while the cache was fresh, want once", n)
	}
	// The five-hour window reset between the reading and now.
	passed := time.Now().Add(-10 * time.Second)
	a.cachedAt = passed.Add(-time.Minute)
	a.cached[0].Metrics[0].ResetAt = passed.UTC().Format(time.RFC3339)
	a.read(false)
	if n := asked.Load(); n != 2 {
		t.Fatalf("asked %d times after a window reset, want twice", n)
	}
	// A source that still reports the old reset is not asked again until the cache is old.
	a.cached[0].Metrics[0].ResetAt = passed.UTC().Format(time.RFC3339)
	a.read(false)
	if n := asked.Load(); n != 2 {
		t.Fatalf("asked %d times after a reading that followed the reset, want twice", n)
	}
}

// An item the keychain refused may make the system ask the user, so only a refresh the user asked for reads it again.
func TestRefusedKeychainItemWaitsForTheUser(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const item = "kaji-usage-test-missing-item"
	svc := NewService(nil)
	svc.keychainBlocked[item] = true
	svc.keychain(context.Background(), item, "", false)
	if !svc.keychainBlocked[item] {
		t.Fatal("a reading nobody asked for went to the keychain")
	}
	svc.keychain(context.Background(), item, "", true)
	if svc.keychainBlocked[item] {
		t.Fatal("a refresh did not read the item again")
	}
}
