//go:build !js

package cronwake

import (
	"fmt"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

func BenchmarkReconcileAwake_500(b *testing.B) {
	c := cron.New()
	c.Start()
	defer c.Stop()

	entries := make(map[string]cron.EntryID, 500)
	job := cron.FuncJob(func() {})
	for i := range 500 {
		entries[fmt.Sprintf("sched-%03d", i)] = c.Schedule(hourly{}, job)
	}
	now := time.Now()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		missed := Reconcile(c, entries, now, false)
		if len(missed) != 0 {
			b.Fatalf("unexpected missed=%d", len(missed))
		}
	}
}

func BenchmarkReconcileSlept_200(b *testing.B) {
	c := cron.New()
	c.Start()
	defer c.Stop()

	entries := make(map[string]cron.EntryID, 200)
	job := cron.FuncJob(func() {})
	for i := range 200 {
		entries[fmt.Sprintf("sched-%03d", i)] = c.Schedule(hourly{}, job)
	}
	now := time.Now()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Reconcile(c, entries, now, true)
	}
}
