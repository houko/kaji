//go:build !js

package schedule

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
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

func TestRunnerNextRunCacheInvalidation(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(st, am, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	created, err := r.Create(protocol.Schedule{
		Name:     "Cache test",
		Cron:     "0 12 * * *",
		Timezone: "UTC",
		Prompt:   "ping",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.NextRunAt == nil {
		t.Fatal("expected NextRunAt after Create")
	}
	got, err := r.Get(created.ID)
	if err != nil || got.NextRunAt == nil || !got.NextRunAt.Equal(*created.NextRunAt) {
		t.Fatalf("Get mismatch: got=%v err=%v", got.NextRunAt, err)
	}
	list, err := r.List()
	if err != nil || len(list) != 1 || list[0].NextRunAt == nil || !list[0].NextRunAt.Equal(*created.NextRunAt) {
		t.Fatalf("List mismatch: len=%d err=%v", len(list), err)
	}
	// Update cadence -> NextRunAt must change immediately.
	got.Cron = "30 14 * * *"
	updated, err := r.Update(got)
	if err != nil || updated.NextRunAt == nil {
		t.Fatalf("Update failed: err=%v next=%v", err, updated.NextRunAt)
	}
	if u := updated.NextRunAt.UTC(); u.Minute() != 30 || u.Hour() != 14 {
		t.Fatalf("expected 14:30 UTC, got %v", u)
	}
	got2, err := r.Get(created.ID)
	if err != nil || got2.NextRunAt == nil || !got2.NextRunAt.Equal(*updated.NextRunAt) {
		t.Fatalf("Get after Update stale: %v vs %v", got2.NextRunAt, updated.NextRunAt)
	}
	// Pause -> NextRunAt must become nil.
	paused, err := r.SetPaused(created.ID, true)
	if err != nil || paused.NextRunAt != nil {
		t.Fatalf("SetPaused(true): next=%v err=%v", paused.NextRunAt, err)
	}
	got3, err := r.Get(created.ID)
	if err != nil || got3.NextRunAt != nil {
		t.Fatalf("Get after pause: next=%v err=%v", got3.NextRunAt, err)
	}
}

func TestWebhookMayContainCredentialParity(t *testing.T) {
	samples := []string{
		"Bearer abcdefgh123456",
		"basic dXNlcjpwYXNz",
		"Token 0123456789abcdef",
		"ghp_0123456789abcdef",
		"GHO_0123456789abcdef",
		"ghu_0123456789abcdef",
		"ghs_0123456789abcdef",
		"ghr_0123456789abcdef",
		"github_pat_0123456789",
		"glpat-0123456789abcdef",
		"xoxb-0123456789abcdef",
		"xoxp-0123456789abcdef",
		"sk-0123456789abcdef",
		"AKIAIOSFODNN7EXAMPLE",
		"akiaiosfodnn7example",
		"72d3162e-cc78-11e3-81ab-4c9367dc0958",
		"check_suite",
		"acme/widgets",
	}
	for _, s := range samples {
		matched := credentialValue.MatchString(s)
		if matched && !mayContainCredential(s) {
			t.Fatalf("mayContainCredential missed match for %q", s)
		}
	}
	if mayContainCredential("72d3162e-cc78-11e3-81ab-4c9367dc0958") {
		t.Fatal("expected UUID not to trigger credential regex")
	}
}

func TestWebhookSignVerifyPooledHMACConcurrency(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ts := now.Unix()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			secret := fmt.Sprintf("secret-key-%d", gid%4)
			for i := range 100 {
				payload := []byte(fmt.Sprintf(`{"g":%d,"i":%d}`, gid, i))
				name, sig := SignWebhook(protocol.WebhookPresetGenericHMAC, secret, payload, ts)
				h := http.Header{}
				h.Set(name, sig)
				h.Set(WebhookTimestampHeader(protocol.WebhookPresetGenericHMAC), strconv.FormatInt(ts, 10))
				if err := VerifyWebhook(protocol.WebhookPresetGenericHMAC, secret, h, payload, now); err != nil {
					t.Errorf("verify failed: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestExtractWebhookEventFastPathParity(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	ghHeaders := http.Header{}
	ghHeaders.Set("X-GitHub-Event", "pull_request")
	ghHeaders.Set("X-GitHub-Delivery", "deliv-1")

	ghCases := []struct {
		name string
		body string
		want protocol.ScheduleRunTrigger
	}{
		{
			name: "escaped_sender_fallback",
			body: `{"action":"opened","pull_request":{"number":7,"head":{"sha":"abc123"}},"repository":{"full_name":"acme/widgets"},"sender":{"login":"octo\ncat"}}`,
			want: protocol.ScheduleRunTrigger{Source: protocol.ScheduleTriggerWebhook, Event: "pull_request", Action: "opened", DeliveryID: "deliv-1", Repository: "acme/widgets", Number: 7, Sender: "octo cat", HeadSha: "abc123", ReceivedAt: now},
		},
		{
			name: "duplicate_key_last_wins",
			body: `{"action":"opened","action":"synchronized","number":1,"number":99,"repository":{"full_name":"a/b"},"sender":{"login":"u"},"after":"sha1"}`,
			want: protocol.ScheduleRunTrigger{Source: protocol.ScheduleTriggerWebhook, Event: "pull_request", Action: "synchronized", DeliveryID: "deliv-1", Repository: "a/b", Number: 99, Sender: "u", HeadSha: "sha1", ReceivedAt: now},
		},
		{
			name: "malformed_trailing_garbage",
			body: `{"action":"opened","repository":{"full_name":"a/b"}} trailing`,
			want: protocol.ScheduleRunTrigger{Source: protocol.ScheduleTriggerWebhook, Event: "pull_request", DeliveryID: "deliv-1", ReceivedAt: now},
		},
		{
			name: "null_nested_objects",
			body: `{"action":"closed","repository":null,"sender":null,"check_suite":{"head_sha":"s1","pull_requests":[]},"after":"s2"}`,
			want: protocol.ScheduleRunTrigger{Source: protocol.ScheduleTriggerWebhook, Event: "pull_request", Action: "closed", DeliveryID: "deliv-1", HeadSha: "s1", ReceivedAt: now},
		},
		{
			name: "credential_redacted",
			body: `{"action":"opened","sender":{"login":"ghp_0123456789abcdefABCDEF"},"repository":{"full_name":"acme/app"}}`,
			want: protocol.ScheduleRunTrigger{Source: protocol.ScheduleTriggerWebhook, Event: "pull_request", Action: "opened", DeliveryID: "deliv-1", Repository: "acme/app", Sender: "[redacted]", ReceivedAt: now},
		},
	}
	for _, tc := range ghCases {
		t.Run("github/"+tc.name, func(t *testing.T) {
			got := ExtractWebhookEvent(protocol.WebhookPresetGitHub, ghHeaders, []byte(tc.body), now)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}

	glHeaders := http.Header{}
	glHeaders.Set("X-Gitlab-Event-UUID", "gl-uuid-1")
	glBody := []byte(`{"object_kind":"merge_request","user":{"username":"dev"},"project":{"path_with_namespace":"grp/svc"},"object_attributes":{"iid":19,"status":"opened","last_commit":{"id":"deadbeef"}}}`)
	gotGL := ExtractWebhookEvent(protocol.WebhookPresetGitLabToken, glHeaders, glBody, now)
	wantGL := protocol.ScheduleRunTrigger{
		Source: protocol.ScheduleTriggerWebhook, Event: "merge_request", Action: "opened",
		DeliveryID: "gl-uuid-1", Repository: "grp/svc", Number: 19, Sender: "dev", HeadSha: "deadbeef", ReceivedAt: now,
	}
	if gotGL != wantGL {
		t.Fatalf("gitlab got %+v, want %+v", gotGL, wantGL)
	}
}
