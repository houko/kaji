//go:build !js

package server

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/providers"
	"github.com/yldm/kaji/packages/protocol"
)

// Run only the bundled practice provider. Each hour exercises ten handoffs with a fresh client connection.
func TestStudioSoak(t *testing.T) {
	duration, interval, beat := 24*time.Hour, time.Hour, time.Minute
	switch os.Getenv("KAJI_STUDIO_SOAK") {
	case "24h":
	case "smoke":
		duration, interval, beat = 2*time.Minute, time.Minute, 10*time.Second
	default:
		t.Skip("set KAJI_STUDIO_SOAK to smoke or 24h")
	}
	started := time.Now().UTC()
	end := started.Add(duration)
	home := t.TempDir()
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{providers.NewMockProvider()}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	off := false
	lead, err := d.bots.CreateBot(protocol.BotCreateRequest{Name: "Rehearsal", Provider: "demo", Model: "kaji-fast", PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("start=%s deadline=%s provider=demo", started.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339))
	next := started
	cycles, samples, gaps := 0, 0, 0
	last := started
	for time.Now().Before(end) {
		now := time.Now().UTC()
		if now.Sub(last) > 2*beat+2*time.Minute {
			gaps++
		}
		last = now
		if !now.Before(next) {
			rehearseCompany(t, d, lead.ID, cycles)
			cycles++
			next = now.Add(interval)
		}
		op, err := d.bots.StudioOperations()
		if err != nil || len(op.Minutes) != 0 || len(op.Knowledge) == 0 {
			t.Fatalf("operations check failed: %v, unfinished=%d", err, len(op.Minutes))
		}
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		samples++
		t.Logf("utc=%s cycles=%d heartbeats=%d gaps=%d goroutines=%d heapMiB=%d", time.Now().UTC().Format(time.RFC3339), cycles, samples, gaps, runtime.NumGoroutine(), mem.HeapAlloc>>20)
		timer := time.NewTimer(min(beat, time.Until(end)))
		select {
		case <-t.Context().Done():
			timer.Stop()
			t.Fatal("interrupted")
		case <-timer.C:
		}
	}
	if time.Since(last) > 2*beat+2*time.Minute {
		gaps++
	}
	t.Logf("finished cycles=%d samples=%d gaps=%d elapsed=%s", cycles, samples, gaps, time.Since(started))
	if gaps > 0 || cycles < int(duration/interval) {
		t.Fatal("incomplete coverage, inspect heartbeat gaps or sleep")
	}
}

func rehearseCompany(t *testing.T, d *Daemon, lead string, cycle int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	first, err := cl.StudioOrder(ctx, protocol.StudioOrder{Company: true, Managed: true, AutoResume: true, Enqueue: true, RecruitHeads: cycle == 0, BotID: lead, Room: "product", Brief: "Rehearse a local launch", Objective: "Verify readiness", Seats: 1})
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
		items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(items) != 10*(cycle+1) {
			t.Fatalf("unexpected queue count %d: %v", len(items), err)
		}
		complete := 0
		for _, item := range items {
			m := item.Studio
			if m == nil || m.Cycle != first.Studio.Cycle {
				continue
			}
			if m.Provider != "demo" {
				t.Fatal("non-practice provider")
			}
			if item.Status == protocol.BotItemClosed {
				complete++
				continue
			}
			if item.Status != protocol.BotItemNeedsYou {
				continue
			}
			if m.Phase != "review" || (m.Stage != 5 && m.Stage != 9) || m.Stage == 9 && m.Strategy == nil {
				t.Fatalf("unexpected review at stage %d: %s", m.Stage, item.WaitReason)
			}
			item.Status = protocol.BotItemClosed
			if _, err = cl.UpsertBotItem(ctx, item); err != nil {
				t.Fatal(err)
			}
		}
		if complete == 10 {
			return
		}
	}
}
