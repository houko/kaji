//go:build !js && !windows

package scripts

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func writeKajiYAML(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before timeout")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestStopRunRejectsStaleInstance(t *testing.T) {
	dir := t.TempDir()
	writeKajiYAML(t, dir, "scripts:\n  - id: dev\n    command: sleep 30\n")
	m := NewManager(nil)
	defer m.Close()
	one, err := m.Start("ws", dir, "dev")
	if err != nil {
		t.Fatal(err)
	}
	two, err := m.Start("ws", dir, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.StopRun("ws", "dev", *one.StartedAt); err == nil {
		t.Fatal("stale stop accepted")
	}
	if now := m.ListStatuses("ws", dir)[0]; !now.Running || now.PID != two.PID {
		t.Fatal("stale stop affected new process")
	}
	if err := m.StopRun("ws", "dev", *two.StartedAt); err != nil {
		t.Fatal(err)
	}
}

func TestStopKillsWholeProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	// The background child would be orphaned if only the shell were killed.
	writeKajiYAML(t, dir, "scripts:\n  - id: dev\n    command: \"sleep 60 & echo $! > child.pid; wait\"\n")
	m := NewManager(nil)
	defer m.Close()

	st, err := m.Start("ws-1", dir, "dev")
	if err != nil {
		t.Fatal(err)
	}
	var childPID int
	waitFor(t, 5*time.Second, func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		childPID, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && childPID > 0
	})

	<-m.stop("ws-1", "dev")
	if groupAlive(st.PID) {
		t.Fatalf("process group %d still alive after stop", st.PID)
	}
	// The orphaned child is reaped by init shortly after the group is killed.
	waitFor(t, 3*time.Second, func() bool { return syscall.Kill(childPID, 0) != nil })
	list := m.ListStatuses("ws-1", dir)
	if len(list) != 1 || list[0].Running {
		t.Fatalf("expected stopped status, got %+v", list)
	}
}

func TestServiceEnvExposesPeerPortsAndURLs(t *testing.T) {
	dir := t.TempDir()
	writeKajiYAML(t, dir, `scripts:
  - id: web
    type: service
    command: "env > web.env"
  - id: api-server
    type: service
    command: "sleep 1"
  - id: lint
    command: "true"
`)
	m := NewManager(nil)
	defer m.Close()
	m.SetListenHost("127.0.0.1:6767")

	st, err := m.Start("ws-1", dir, "web")
	if err != nil {
		t.Fatal(err)
	}
	var env string
	waitFor(t, 5*time.Second, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "web.env"))
		env = string(b)
		return err == nil && strings.Contains(env, "KAJI_URL=")
	})
	m.mu.RLock()
	apiPort := m.ports["ws-1:api-server"]
	m.mu.RUnlock()
	for _, want := range []string{
		"HOST=127.0.0.1",
		"KAJI_PORT=" + strconv.Itoa(st.Port),
		"KAJI_URL=http://localhost:" + strconv.Itoa(st.Port),
		"KAJI_SERVICE_WEB_PORT=" + strconv.Itoa(st.Port),
		"KAJI_SERVICE_API_SERVER_PORT=" + strconv.Itoa(apiPort),
		"KAJI_SERVICE_API_SERVER_URL=http://localhost:" + strconv.Itoa(apiPort),
	} {
		if !strings.Contains(env, want+"\n") {
			t.Errorf("env missing %q", want)
		}
	}
	if strings.Contains(env, "KAJI_SERVICE_LINT_") {
		t.Error("plain scripts must not be exported as services")
	}

	// The peer keeps the port it was planned with when it starts later.
	api, err := m.Start("ws-1", dir, "api-server")
	if err != nil {
		t.Fatal(err)
	}
	if api.Port != apiPort {
		t.Fatalf("api port %d, planned %d", api.Port, apiPort)
	}
}

func TestServiceEnvNameCollision(t *testing.T) {
	configs := []protocol.ScriptConfig{
		{ID: "api-server", Type: "service"},
		{ID: "api_server", Type: "service"},
	}
	_, err := buildServiceEnv(configs[0], configs, map[string]int{"api-server": 1, "api_server": 2}, "")
	if err == nil || !strings.Contains(err.Error(), "API_SERVER") {
		t.Fatalf("expected collision error, got %v", err)
	}
	if got := serviceBindHost("0.0.0.0:6767"); got != "0.0.0.0" {
		t.Fatalf("bind host for public listener = %q", got)
	}
	if got := serviceBindHost("[::1]:6767"); got != "127.0.0.1" {
		t.Fatalf("bind host for loopback listener = %q", got)
	}
}

func TestHealthMonitorTransitions(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	dir := t.TempDir()
	writeKajiYAML(t, dir, "scripts:\n  - id: web\n    serviceport: "+strconv.Itoa(port)+"\n    command: \"sleep 60\"\n")

	var mu sync.Mutex
	var updates []protocol.ScriptStatus
	m := NewManager(func(st protocol.ScriptStatus) {
		mu.Lock()
		updates = append(updates, st)
		mu.Unlock()
	})
	defer m.Close()
	st, err := m.Start("ws-1", dir, "web")
	if err != nil {
		t.Fatal(err)
	}
	if st.Health != protocol.ScriptHealthPending {
		t.Fatalf("initial health %q", st.Health)
	}
	m.mu.RLock()
	rs := m.running["ws-1:web"]
	m.mu.RUnlock()
	rs.mu.Lock()
	rs.startedAt = time.Now().Add(-time.Minute)
	rs.mu.Unlock()

	m.pollHealth()
	if got := m.ListStatuses("ws-1", dir)[0]; got.Health != protocol.ScriptHealthHealthy || !got.Healthy {
		t.Fatalf("expected healthy, got %+v", got)
	}

	_ = ln.Close()
	m.pollHealth()
	if got := m.ListStatuses("ws-1", dir)[0]; got.Health != protocol.ScriptHealthHealthy {
		t.Fatalf("one failure must not flip health, got %q", got.Health)
	}
	m.pollHealth()
	if got := m.ListStatuses("ws-1", dir)[0]; got.Health != protocol.ScriptHealthUnhealthy || got.Healthy {
		t.Fatalf("expected unhealthy, got %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(updates) == 0 || updates[len(updates)-1].Health != protocol.ScriptHealthUnhealthy {
		t.Fatal("health change was not broadcast")
	}
}

func TestPaseoJSONServiceDiscovery(t *testing.T) {
	dir := t.TempDir()
	body := `{"scripts":{"web":{"type":"service","command":"npm run dev","port":4123},"test":"npm test"}}`
	if err := os.WriteFile(filepath.Join(dir, "paseo.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	list := NewManager(nil).Discover(dir)
	if len(list) != 2 || list[0].ID != "test" || list[1].ID != "web" {
		t.Fatalf("unexpected discovery %+v", list)
	}
	if !IsService(list[1]) || list[1].ServicePort != 4123 || IsService(list[0]) {
		t.Fatalf("service metadata not parsed: %+v", list)
	}
}
