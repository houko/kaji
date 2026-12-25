//go:build !js

package server_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKeepAwakeRPCsPersistAndBroadcast(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var mu sync.Mutex
	var pushed []protocol.KeepAwakeStatus
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type != protocol.MsgKeepAwakeChanged {
				return
			}
			var st protocol.KeepAwakeStatus
			if json.Unmarshal(sm.Data, &st) == nil {
				mu.Lock()
				pushed = append(pushed, st)
				mu.Unlock()
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// Session mode is the default and holds nothing while no session works.
	st, err := cl.KeepAwake(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode != protocol.KeepAwakeSession || st.Active {
		t.Fatalf("default status = %+v", st)
	}

	st, err = cl.SetKeepAwake(ctx, protocol.KeepAwakeOff)
	if err != nil || st.Mode != protocol.KeepAwakeOff {
		t.Fatalf("set off = %+v, %v", st, err)
	}
	if got := d.Config().KeepAwake; got != protocol.KeepAwakeOff {
		t.Fatalf("config keep_awake = %q after set", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(pushed)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no daemon.keep_awake.changed event after the mode changed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if pushed[len(pushed)-1].Mode != protocol.KeepAwakeOff {
		t.Fatalf("pushed status = %+v", pushed[len(pushed)-1])
	}
	mu.Unlock()

	if _, err := cl.SetKeepAwake(ctx, "sometimes"); err == nil {
		t.Fatal("an unknown mode was accepted")
	}

	// The daemon config write path applies the mode too, and an empty mode from an older client means the default.
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.KeepAwake = ""
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if st, _ := cl.KeepAwake(ctx); st.Mode != protocol.KeepAwakeSession {
		t.Fatalf("status after a config write without keepAwake = %+v", st)
	}

	status, err := cl.DaemonStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ka, ok := status["keepAwake"].(map[string]any); !ok || ka["mode"] != string(protocol.KeepAwakeSession) {
		t.Fatalf("daemon status keepAwake = %#v", status["keepAwake"])
	}
	report, err := cl.Diagnostics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report, "Keep awake\n  Mode: session") {
		t.Fatalf("diagnostics lack the keep-awake section:\n%s", report)
	}
}
