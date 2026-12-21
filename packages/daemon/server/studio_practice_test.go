//go:build !js

package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPracticeHome(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "keep"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []Options{
		{HomeDir: home, ListenAddr: "127.0.0.1:0", StudioPractice: true},
		{HomeDir: t.TempDir(), ListenAddr: "0.0.0.0:0", StudioPractice: true},
		{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", StudioPractice: true, Providers: []providers.Provider{providers.NewMockProvider()}},
	} {
		if d, err := Start(opts); err == nil {
			d.Close()
			t.Fatal("accepted unsafe practice configuration")
		}
		if _, err := os.Stat(filepath.Join(opts.HomeDir, "kaji.db")); !os.IsNotExist(err) {
			t.Fatal("touched data before validation")
		}
	}
}

func TestPracticeOpening(t *testing.T) {
	opts := Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", StudioPractice: true}
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if d != nil {
			d.Close()
		}
	}()
	waitFor(t, 60*time.Second, "daily rehearsal", func() bool {
		op, err := d.bots.StudioOperations()
		if err != nil {
			t.Fatal(err)
		}
		if len(op.Knowledge) != len(protocol.StudioCycle) {
			return false
		}
		if len(op.Minutes) != 0 || op.Ledger.Total.Turns != 3*len(protocol.StudioCycle)-1 || op.Limits.DailyTurns != 40 {
			t.Fatalf("unexpected opening totals %+v", op.Ledger.Total)
		}
		return true
	})
	check := func() {
		bots, err := d.bots.ListBots()
		if err != nil || len(bots) != len(protocol.StudioCycle) {
			t.Fatalf("bots: %d %v", len(bots), err)
		}
		for _, b := range bots {
			if b.Provider != "demo" || b.LookAroundEnabled || b.MemoryUpkeep != protocol.BotMemoryUpkeepOff {
				t.Fatal("non-practice bot")
			}
		}
		staff, err := d.bots.StudioStaff()
		if err != nil || len(staff) != 2*len(protocol.StudioCycle) {
			t.Fatalf("staff: %d %v", len(staff), err)
		}
		list, err := d.bots.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(list) != len(protocol.StudioCycle) {
			t.Fatalf("orders: %d %v", len(list), err)
		}
		for _, it := range list {
			if it.Status != protocol.BotItemClosed || it.Studio.Provider != "demo" || it.Studio.ProjectID != "" || it.WorkspaceID == "" {
				t.Fatal("unexpected project scope")
			}
		}
		if _, ok := d.providers.Get("codex"); ok {
			t.Fatal("paid adapter available")
		}
		if _, ok := d.providers.Get("demo"); !ok {
			t.Fatal("missing practice provider")
		}
	}
	check()
	d.providers.Unregister("demo")
	check()
	d.replaceProviders(d.cfgMgr.Config())
	check()
	d.Close()
	d = nil
	normal := opts
	normal.StudioPractice = false
	if wrong, e := Start(normal); e == nil {
		wrong.Close()
		t.Fatal("opened a dedicated home with normal providers")
	}
	d, err = Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	check()
}
