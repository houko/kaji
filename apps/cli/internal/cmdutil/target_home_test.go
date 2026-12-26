//go:build !js

package cmdutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

func TestDaemonOfAHomeWhoseConfigIsRefused(t *testing.T) {
	old := FlagHome
	t.Cleanup(func() { FlagHome = old })
	FlagHome = t.TempDir()
	if err := os.WriteFile(filepath.Join(FlagHome, "config.yaml"), []byte("session_max_cost_usd: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if url, err := localWSURL(); err == nil {
		t.Fatalf("no daemon runs, but the target is %s", url)
	}
	if err := os.WriteFile(filepath.Join(FlagHome, "config.yaml"), []byte("agent_computer_use: false\nlisten_addr: 127.0.0.1:4321\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if url, err := localWSURL(); err != nil || url != "ws://127.0.0.1:4321/ws" {
		t.Fatalf("target with the config of an earlier version = %s, %v", url, err)
	}
	mgr, err := config.OpenRecords(FlagHome)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: "127.0.0.1:1234"}); err != nil {
		t.Fatal(err)
	}
	if url, err := localWSURL(); err != nil || url != "ws://127.0.0.1:1234/ws" {
		t.Fatalf("target = %s, %v", url, err)
	}
}
