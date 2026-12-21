//go:build unix && !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// writeFakeOpenCodeServe writes an `opencode` stand-in whose `serve` announces it listens, starts a child process the way the real server starts language and MCP servers, and records both pids in the returned file.
func writeFakeOpenCodeServe(t *testing.T) (bin, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pids")
	bin = filepath.Join(dir, "opencode")
	script := fmt.Sprintf(`#!/bin/sh
[ "$1" = serve ] || exit 2
sleep 600 &
echo "$$ $!" >> %q
echo "opencode server listening on http://127.0.0.1:$3"
wait
`, pidFile)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, pidFile
}

func recordedPIDs(t *testing.T, pidFile string) []int {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pids: %v", err)
	}
	var pids []int
	for _, f := range strings.Fields(string(data)) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("pid %q: %v", f, err)
		}
		pids = append(pids, pid)
	}
	return pids
}

func processAlive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func waitProcessesGone(t *testing.T, pids []int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for _, pid := range pids {
		for processAlive(pid) {
			if time.Now().After(deadline) {
				t.Fatalf("process %d still running after its server was stopped", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

func killRecorded(pidFile string) {
	data, _ := os.ReadFile(pidFile)
	for _, f := range strings.Fields(string(data)) {
		if pid, err := strconv.Atoi(f); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

func registryOpenCode(t *testing.T, r *Registry) *OpenCodeProvider {
	t.Helper()
	p, ok := r.Get("opencode")
	if !ok {
		t.Fatal("opencode provider not registered")
	}
	oc, ok := p.(*profileProvider).base.(*OpenCodeProvider)
	if !ok {
		t.Fatalf("opencode base is %T", p.(*profileProvider).base)
	}
	return oc
}

// Closing the registry with the daemon stops the shared `opencode serve` and everything it spawned, even while a turn still uses it.
func TestRegistryCloseStopsOpenCodeServe(t *testing.T) {
	t.Setenv("OPENCODE_SERVER_URL", "")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	bin, pidFile := writeFakeOpenCodeServe(t)
	t.Cleanup(func() { killRecorded(pidFile) })
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"opencode": {BinaryPath: bin}}})
	oc := registryOpenCode(t, r)

	baseURL, release, err := oc.ensureServer(context.Background(), LaunchOverride{})
	if err != nil {
		t.Fatalf("ensureServer: %v", err)
	}
	defer release()
	if !strings.HasPrefix(baseURL, "http://127.0.0.1:") {
		t.Fatalf("baseURL = %q", baseURL)
	}
	pids := recordedPIDs(t, pidFile)
	if len(pids) != 2 {
		t.Fatalf("recorded pids = %v, want the server and its child", pids)
	}
	for _, pid := range pids {
		if !processAlive(pid) {
			t.Fatalf("process %d not running before Close", pid)
		}
	}

	r.Close()
	waitProcessesGone(t, pids)
	if _, _, err := oc.ensureServer(context.Background(), LaunchOverride{}); !errors.Is(err, errOpenCodeClosed) {
		t.Fatalf("ensureServer after Close: err = %v, want errOpenCodeClosed", err)
	}
}

// A replaced (retired) registry keeps the shared server for the turn still running on it and stops it once that turn releases it.
func TestRegistryRetireStopsOpenCodeServeAfterLastTurn(t *testing.T) {
	t.Setenv("OPENCODE_SERVER_URL", "")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	bin, pidFile := writeFakeOpenCodeServe(t)
	t.Cleanup(func() { killRecorded(pidFile) })
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"opencode": {BinaryPath: bin}}})
	oc := registryOpenCode(t, r)

	_, release, err := oc.ensureServer(context.Background(), LaunchOverride{})
	if err != nil {
		t.Fatalf("ensureServer: %v", err)
	}
	pids := recordedPIDs(t, pidFile)

	r.Retire()
	for _, pid := range pids {
		if !processAlive(pid) {
			t.Fatalf("process %d stopped while a turn still used the server", pid)
		}
	}
	release()
	waitProcessesGone(t, pids)
}

// A temporary probe server is stopped by its release, including the processes it spawned.
func TestOpenCodeProbeServerReleaseStopsProcessGroup(t *testing.T) {
	t.Setenv("OPENCODE_SERVER_URL", "")
	bin, pidFile := writeFakeOpenCodeServe(t)
	t.Cleanup(func() { killRecorded(pidFile) })
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})

	_, release, err := oc.probeServer(context.Background(), LaunchOverride{})
	if err != nil {
		t.Fatalf("probeServer: %v", err)
	}
	pids := recordedPIDs(t, pidFile)
	release()
	waitProcessesGone(t, pids)
}
