//go:build !js

package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadPaseoJSONNormalizesLifecycle(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "paseo.json", `{"worktree": {
		"setup": "npm ci\nnpm run build",
		"teardown": ["docker compose down", "  ", 3],
		"teardownTimeoutMs": 2500,
		"terminals": [{"name": "dev", "command": " npm run dev "}, {"command": ""}, "bad"],
		"servicePorts": {"range": "4000-4010"}
	}}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Source != "paseo.json" || len(cfg.Setup) != 1 || cfg.Setup[0] != "npm ci\nnpm run build" {
		t.Fatalf("setup: %+v", cfg)
	}
	if len(cfg.Teardown) != 1 || cfg.Teardown[0] != "docker compose down" || cfg.TeardownTimeout != 2500*time.Millisecond {
		t.Fatalf("teardown: %+v", cfg)
	}
	if len(cfg.Terminals) != 1 || cfg.Terminals[0] != (TerminalSpec{Name: "dev", Command: "npm run dev"}) {
		t.Fatalf("terminals: %+v", cfg.Terminals)
	}
	if cfg.ServicePorts == nil || cfg.ServicePorts.Range != "4000-4010" {
		t.Fatalf("service ports: %+v", cfg.ServicePorts)
	}
	if !cfg.HasRepoCommands() || cfg.Hash() == "" {
		t.Fatal("expected repository commands with a hash")
	}
}

func TestLoadInvalidTimeoutFallsBackAndKajiYAMLWins(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "paseo.json", `{"worktree": {"setup": ["from-paseo"], "teardownTimeoutMs": -5}}`)
	cfg, err := Load(dir)
	if err != nil || cfg.TeardownTimeout != DefaultTeardownTimeout {
		t.Fatalf("expected default timeout, got %v err=%v", cfg.TeardownTimeout, err)
	}
	writeFile(t, dir, "kaji.yaml", "worktree:\n  setup:\n    - from-kaji\n  teardownTimeoutMs: 1000\n")
	cfg, err = Load(dir)
	if err != nil || cfg.Source != "kaji.yaml" || cfg.Setup[0] != "from-kaji" || cfg.TeardownTimeout != time.Second {
		t.Fatalf("expected kaji.yaml config, got %+v err=%v", cfg, err)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	if cfg, err := Load(dir); err != nil || cfg.HasRepoCommands() {
		t.Fatalf("missing config should be empty: %+v %v", cfg, err)
	}
	writeFile(t, dir, "paseo.json", `{"worktree": `)
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "paseo.json") {
		t.Fatalf("expected parse error, got %v", err)
	}
	writeFile(t, dir, "paseo.json", `{"worktree": {"servicePorts": {"range": "9000-80"}}}`)
	if _, err := Load(dir); err == nil {
		t.Fatal("expected invalid range error")
	}
}

func TestHashChangesWithCommands(t *testing.T) {
	a := Config{Setup: []string{"npm ci"}}
	b := Config{Setup: []string{"npm ci"}, Teardown: []string{"rm -rf /tmp/x"}}
	if a.Hash() == b.Hash() || a.Hash() != (Config{Setup: []string{"npm ci"}}).Hash() {
		t.Fatal("hash must fingerprint exactly the command set")
	}
	if (Config{}).Hash() != "" {
		t.Fatal("empty config has no hash")
	}
}

func TestRunStopsAtFirstFailureAndStreams(t *testing.T) {
	dir := t.TempDir()
	var events []Event
	results, err := Run(context.Background(), RunOptions{
		Commands: []string{"echo one", "echo $KAJI_TEST_VALUE; exit 4", "echo never"},
		Cwd:      dir,
		Env:      map[string]string{"KAJI_TEST_VALUE": "from-env"},
		OnEvent:  func(ev Event) { events = append(events, ev) },
	})
	var cmdErr *CommandError
	if !errors.As(err, &cmdErr) || cmdErr.Command != "echo $KAJI_TEST_VALUE; exit 4" {
		t.Fatalf("expected failure of the second command, got %v", err)
	}
	if len(results) != 2 || *results[0].ExitCode != 0 || *results[1].ExitCode != 4 || !strings.Contains(results[1].Output, "from-env") {
		t.Fatalf("unexpected results %+v", results)
	}
	p := NewProgress(dir, "main")
	for _, ev := range events {
		p.Apply(ev)
	}
	d := p.Detail()
	if len(d.Commands) != 2 || d.Commands[0].Status != "completed" || d.Commands[1].Status != "failed" || !strings.Contains(d.Commands[0].Log, "one") {
		t.Fatalf("unexpected detail %+v", d)
	}
}

func TestRunCancelKillsCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Run(ctx, RunOptions{Commands: []string{"sleep 30"}, Cwd: t.TempDir()})
	var cmdErr *CommandError
	if !errors.As(err, &cmdErr) || cmdErr.Reason != "timed out" {
		t.Fatalf("expected timeout, got %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("cancel did not stop the command")
	}
}

func TestAccumulatorTruncatesMiddle(t *testing.T) {
	var a Accumulator
	a.Append(strings.Repeat("h", MaxCommandOutputBytes/2))
	a.Append(strings.Repeat("m", MaxCommandOutputBytes))
	a.Append("TAIL")
	out := a.String()
	if !a.Truncated() || len(out) > MaxCommandOutputBytes || !strings.HasPrefix(out, "hhh") || !strings.HasSuffix(out, "TAIL") || !strings.Contains(out, "truncated in the middle") {
		t.Fatalf("unexpected truncation: len=%d", len(out))
	}
}

func TestProcessCarriageReturns(t *testing.T) {
	if got := ProcessCarriageReturns("10%\r55%\r100%\ndone\r\n"); got != "100%\ndone\n" {
		t.Fatalf("got %q", got)
	}
}

func TestServiceEnvAndCollisions(t *testing.T) {
	env, err := ServiceEnv("api", "127.0.0.1", map[string]int{"api": 4001, "web-app": 4002})
	if err != nil {
		t.Fatal(err)
	}
	if env["PASEO_PORT"] != "4001" || env["PASEO_SERVICE_WEB_APP_URL"] != "http://localhost:4002" || env["HOST"] != "127.0.0.1" || env["KAJI_SERVICE_API_PORT"] != "4001" {
		t.Fatalf("unexpected env %v", env)
	}
	if _, err := ServiceEnv("a", "127.0.0.1", map[string]int{"web-app": 1, "web_app": 2, "a": 3}); err == nil {
		t.Fatal("expected env name collision")
	}
	if ResolveServiceBindHost("0.0.0.0") != "0.0.0.0" || ResolveServiceBindHost("localhost") != "127.0.0.1" {
		t.Fatal("bind host")
	}
}

func TestAllocateServicePortFromRangeAndScript(t *testing.T) {
	free, err := FreePort()
	if err != nil {
		t.Fatal(err)
	}
	port, err := AllocateServicePort(PortRequest{Allocation: &ServicePortAllocation{Range: "1-1"}, Reserved: map[int]bool{1: true}})
	if err == nil {
		t.Fatalf("reserved single-port range must fail, got %d", port)
	}
	rangeStr := strconv.Itoa(free) + "-" + strconv.Itoa(free)
	port, err = AllocateServicePort(PortRequest{Allocation: &ServicePortAllocation{Range: rangeStr}})
	if err != nil || port != free {
		t.Fatalf("expected %d from range, got %d err=%v", free, port, err)
	}
	dir := t.TempDir()
	writeFile(t, dir, "port.sh", "#!/bin/sh\necho 4321\n")
	if err := os.Chmod(filepath.Join(dir, "port.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	port, err = AllocateServicePort(PortRequest{Allocation: &ServicePortAllocation{PortScript: "./port.sh"}, Cwd: dir, ScriptName: "api"})
	if err != nil || port != 4321 {
		t.Fatalf("expected port from script, got %d err=%v", port, err)
	}
}
