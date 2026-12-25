//go:build !js

package schedule

import (
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkScheduleSpecParse(b *testing.B) {
	specs := []protocol.Schedule{
		{Cron: "*/15 9-17 * * 1-5", Timezone: "America/New_York"},
		{Cron: "0 9 31 * *", Timezone: "Asia/Tokyo"},
		{Cron: "30 2 * * *", Timezone: "UTC"},
		{Cron: "0 */4 * * *"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, sc := range specs {
			if _, err := scheduleSpec(sc); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func newBenchRunner(b *testing.B, count int) *Runner {
	b.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		b.Fatal(err)
	}
	for i := range count {
		sc := protocol.Schedule{
			ID:       fmt.Sprintf("sched-%03d", i),
			Name:     fmt.Sprintf("Schedule %d", i),
			Cron:     fmt.Sprintf("%d */2 * * *", i%60),
			Timezone: "UTC",
			Prompt:   "Check repo status and summarize changes",
			Provider: "demo",
		}
		if i%10 == 0 {
			sc.Deferred = &protocol.ScheduleDeferral{
				Count:      1,
				LastReason: protocol.ScheduleDeferSessionRunning,
				Since:      time.Now().UTC(),
				RetryAt:    time.Now().UTC().Add(time.Hour),
			}
		}
		if _, err := st.SaveSchedule(sc); err != nil {
			b.Fatal(err)
		}
	}
	r, err := NewRunner(st, am, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		r.Close()
		_ = st.Close()
	})
	return r
}

func BenchmarkRunnerList_200(b *testing.B) {
	r := newBenchRunner(b, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, err := r.List()
		if err != nil || len(list) != 200 {
			b.Fatalf("list=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkScheduleRunnerLoad_200(b *testing.B) {
	r := newBenchRunner(b, 200)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		id := fmt.Sprintf("sched-%03d", i%200)
		i++
		sc, ok, err := r.load(id)
		if err != nil || !ok || sc.ID != id {
			b.Fatalf("load(%s): ok=%v err=%v", id, ok, err)
		}
	}
}

func BenchmarkScheduleRunnerGet_200(b *testing.B) {
	r := newBenchRunner(b, 200)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		id := fmt.Sprintf("sched-%03d", i%200)
		i++
		sc, err := r.Get(id)
		if err != nil || sc.ID != id {
			b.Fatalf("Get(%s): err=%v", id, err)
		}
	}
}

func BenchmarkRunnerRuntime_200(b *testing.B) {
	r := newBenchRunner(b, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		snap := r.Runtime()
		if len(snap.Deferred) != 20 {
			b.Fatalf("deferred=%d", len(snap.Deferred))
		}
	}
}

func BenchmarkWebhookExtractGitHub(b *testing.B) {
	h := http.Header{}
	h.Set("X-GitHub-Event", "check_suite")
	h.Set("X-GitHub-Delivery", "72d3162e-cc78-11e3-81ab-4c9367dc0958")
	body := []byte(`{"action":"completed","check_suite":{"head_sha":"def1234567890abcdef","pull_requests":[{"number":42}]},"repository":{"full_name":"acme/widgets"},"sender":{"login":"octocat"}}`)
	now := time.Unix(1_800_000_000, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ev := ExtractWebhookEvent(protocol.WebhookPresetGitHub, h, body, now)
		if ev.Number != 42 || ev.HeadSha == "" {
			b.Fatalf("unexpected %+v", ev)
		}
	}
}

func BenchmarkWebhookVerifyAndSign(b *testing.B) {
	payload := []byte(`{"event":"agent.finished","id":"evt-123456","repository":"acme/widgets","number":42,"sender":"bot","sha":"abcdef123456"}`)
	secret := "kaji_wh_super_secret_signing_key_123456"
	now := time.Unix(1_800_000_000, 0)
	ts := now.Unix()
	name, sig := SignWebhook(protocol.WebhookPresetGenericHMAC, secret, payload, ts)
	h := http.Header{}
	h.Set(name, sig)
	h.Set(WebhookTimestampHeader(protocol.WebhookPresetGenericHMAC), strconv.FormatInt(ts, 10))

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = SignWebhook(protocol.WebhookPresetGenericHMAC, secret, payload, ts)
		if err := VerifyWebhook(protocol.WebhookPresetGenericHMAC, secret, h, payload, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWebhookAdmissionAllow_500Endpoints(b *testing.B) {
	now := time.Unix(1_800_000_000, 0)
	a := NewWebhookAdmission()
	a.now = func() time.Time { return now }
	// Populate 500 distinct endpoints with non-full buckets.
	for i := range 500 {
		id := fmt.Sprintf("ep-%03d", i)
		a.endpoints[id] = perMinuteLimiter(WebhookEndpointPerMinute)
		a.endpoints[id].AllowN(now, 1)
	}

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		_ = a.Allow(fmt.Sprintf("ep-%03d", i%500))
		i++
	}
}

func BenchmarkNoteUserInput_500Agents(b *testing.B) {
	r := newBenchRunner(b, 1)
	now := time.Now().UTC()
	r.now = func() time.Time { return now }
	for i := range 500 {
		r.userInput[fmt.Sprintf("ag-%03d", i)] = now
	}

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		r.NoteUserInput(fmt.Sprintf("ag-%03d", i%500))
		i++
	}
}
