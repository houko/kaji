//go:build !js && !windows

package scripts

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func writeKajiYAML(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func statuses(t *testing.T, m *Manager, workspaceID, dir string) []protocol.ScriptStatus {
	t.Helper()
	list, err := m.ListStatuses(workspaceID, dir)
	if err != nil {
		t.Fatal(err)
	}
	return list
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

func TestStatusesTellServices(t *testing.T) {
	dir := t.TempDir()
	writeKajiYAML(t, dir, "scripts:\n  - id: dev\n    command: sleep 30\n  - id: web\n    type: service\n    command: sleep 30\n")
	m := NewManager(nil)
	defer m.Close()
	for _, when := range []string{"before a run", "while running"} {
		if list := statuses(t, m, "ws", dir); list[0].Service || !list[1].Service {
			t.Errorf("%s: %+v", when, list)
		}
		for _, id := range []string{"dev", "web"} {
			if _, err := m.Start("ws", dir, id); err != nil {
				t.Fatal(err)
			}
		}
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
	if err := m.StopRun("ws", "", "dev", *one.StartedAt); err == nil {
		t.Fatal("stale stop accepted")
	}
	if now := statuses(t, m, "ws", dir)[0]; !now.Running || now.PID != two.PID {
		t.Fatal("stale stop affected new process")
	}
	if err := m.StopRun("ws", "", "dev", *two.StartedAt); err != nil {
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
	list := statuses(t, m, "ws-1", dir)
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
	if got := statuses(t, m, "ws-1", dir)[0]; got.Health != protocol.ScriptHealthHealthy || !got.Healthy {
		t.Fatalf("expected healthy, got %+v", got)
	}

	_ = ln.Close()
	m.pollHealth()
	if got := statuses(t, m, "ws-1", dir)[0]; got.Health != protocol.ScriptHealthHealthy {
		t.Fatalf("one failure must not flip health, got %q", got.Health)
	}
	m.pollHealth()
	if got := statuses(t, m, "ws-1", dir)[0]; got.Health != protocol.ScriptHealthUnhealthy || got.Healthy {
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
	list, err := NewManager(nil).Discover(dir)
	if err != nil || len(list) != 2 || list[0].ID != "test" || list[1].ID != "web" {
		t.Fatalf("unexpected discovery %+v, %v", list, err)
	}
	if !IsService(list[1]) || list[1].ServicePort != 4123 || IsService(list[0]) {
		t.Fatalf("service metadata not parsed: %+v", list)
	}
}

func TestKajiYAMLReadsEveryField(t *testing.T) {
	dir := t.TempDir()
	writeKajiYAML(t, dir, `scripts:
  - id: web
    name: Web app
    type: service
    command: npm run dev
    cwd: frontend
    env:
      CI: "1"
    servicePort: 4123
    healthUrl: http://127.0.0.1:${PORT}/health
  - name: old
    command: ./old
    serviceport: 4124
    healthurl: http://127.0.0.1:4124/
`)
	list, err := NewManager(nil).Discover(dir)
	want := []protocol.ScriptConfig{
		{ID: "web", Name: "Web app", Type: "service", Command: "npm run dev", Cwd: "frontend", Env: map[string]string{"CI": "1"}, ServicePort: 4123, HealthURL: "http://127.0.0.1:${PORT}/health"},
		{ID: "old", Name: "old", Command: "./old", ServicePort: 4124, HealthURL: "http://127.0.0.1:4124/"},
	}
	if err != nil || !reflect.DeepEqual(list, want) {
		t.Fatalf("got %+v, %v", list, err)
	}
}

func TestBrokenKajiYAMLIsReported(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"syntax", "scripts:\n  - id: web\n    command: [npm\n", "line "},
		{"wrong type", "scripts:\n  - id: web\n    command: npm run dev\n    servicePort: web\n", "line 4"},
		{"not a list", "scripts:\n  web: npm run dev\n", "line 2"},
		{"no command", "scripts:\n  - id: web\n    command: npm run dev\n  - id: api\n    command: \" \"\n", `"api" has no command`},
		{"no id", "scripts:\n  - command: npm run dev\n", "script 1 has no id"},
		{"same id", "scripts:\n  - id: web\n    command: a\n  - name: web\n    command: b\n", `more than one script has the id "web"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeKajiYAML(t, dir, tc.body)
			// Without the error these scripts would be guessed instead.
			if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o644); err != nil {
				t.Fatal(err)
			}
			m := NewManager(nil)
			defer m.Close()
			list, err := m.ListStatuses("ws", dir)
			if err == nil || !strings.Contains(err.Error(), "kaji.yaml") || !strings.Contains(err.Error(), tc.want) || len(list) != 0 {
				t.Fatalf("got %+v, %v", list, err)
			}
			if _, serr := m.Start("ws", dir, "dev"); serr == nil || serr.Error() != err.Error() {
				t.Fatalf("start: %v, want %v", serr, err)
			}
		})
	}
}

func TestScriptsAreGuessedWithoutScriptsSection(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite","test":"vitest"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		list, err := NewManager(nil).Discover(dir)
		if err != nil || len(list) != 2 || list[0].Command != "npm run dev" || list[1].Command != "npm run test" {
			t.Fatalf("%s: %+v, %v", when, list, err)
		}
	}
	check("no kaji.yaml")
	writeKajiYAML(t, dir, "worktree:\n  setup: npm install\n")
	check("kaji.yaml without scripts")
}

func TestRunningScriptIsListedWhileKajiYAMLIsBroken(t *testing.T) {
	dir := t.TempDir()
	writeKajiYAML(t, dir, "scripts:\n  - id: web\n    command: sleep 30\n  - id: test\n    command: \"true\"\n")
	m := NewManager(nil)
	defer m.Close()
	if _, err := m.Start("ws", dir, "web"); err != nil {
		t.Fatal(err)
	}
	writeKajiYAML(t, dir, "scripts: [\n")
	list, err := m.ListStatuses("ws", dir)
	if err == nil || len(list) != 1 || list[0].ScriptID != "web" || !list[0].Running {
		t.Fatalf("got %+v, %v", list, err)
	}
	if other, err := m.ListStatuses("ws-2", dir); err == nil || len(other) != 0 {
		t.Fatalf("another workspace lists %+v, %v", other, err)
	}
}

// Directories that are no workspace have no ID to tell their scripts apart.
func TestScriptsOfPlainDirectoriesAreApart(t *testing.T) {
	m := NewManager(nil)
	t.Cleanup(m.Close)
	one, two := t.TempDir(), t.TempDir()
	for _, dir := range []string{one, two} {
		if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: sleep 30\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first, err := m.Start("", one, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if first.Cwd == "" || first.WorkspaceID != "" {
		t.Fatalf("status = %+v", first)
	}
	if list, err := m.ListStatuses("", two); err != nil || len(list) != 1 || list[0].Running {
		t.Fatalf("the other directory lists %+v %v", list, err)
	}
	if err := m.Stop("", two, "dev"); err == nil {
		t.Error("stopped a script that never ran there")
	}
	if _, err := m.Start("", two, "dev"); err != nil {
		t.Fatal(err)
	}
	if running := m.Running(); len(running) != 2 {
		t.Fatalf("running = %+v", running)
	}
	if err := m.StopRun("", one, "dev", *first.StartedAt); err != nil {
		t.Fatal(err)
	}
	<-m.stop(scopeOf("", one), "dev")
	if running := m.Running(); len(running) != 1 || running[0].Cwd != scopeOf("", two) {
		t.Fatalf("running after stopping one = %+v", running)
	}
}

func TestScriptsFollowADirectoryThatBecomesAWorkspace(t *testing.T) {
	m := NewManager(nil)
	t.Cleanup(m.Close)
	dir := t.TempDir()
	m.SetWorkspaceDir(func(id string) string { return map[string]string{"ws-1": dir, "ws-2": t.TempDir()}[id] })
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: sleep 30\n  - id: api\n    command: sleep 30\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dev, err := m.Start("", dir, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start("", dir, "api"); err != nil {
		t.Fatal(err)
	}
	// A request may name a workspace and a directory that is not the workspace's.
	for _, other := range []string{"ws-2", "ws-gone"} {
		if list, err := m.ListStatuses(other, dir); err != nil || len(list) != 2 || list[0].Running || list[1].Running {
			t.Fatalf("%s lists %+v %v", other, list, err)
		}
	}
	if running := statuses(t, m, "", dir); !running[0].Running || !running[1].Running {
		t.Fatalf("the directory lost its scripts: %+v", running)
	}
	if err := m.StopRun("ws-1", dir, "dev", *dev.StartedAt); err != nil {
		t.Fatal(err)
	}
	<-m.stop("ws-1", "dev")
	list, err := m.ListStatuses("ws-1", dir)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v %v", list, err)
	}
	for _, st := range list {
		if st.WorkspaceID != "ws-1" || st.Cwd != "" || st.PID == 0 || st.Running != (st.ScriptID == "api") {
			t.Errorf("status = %+v", st)
		}
	}
	// A restart replaces the process of the directory instead of leaving it behind.
	if _, err := m.Start("ws-1", dir, "api"); err != nil {
		t.Fatal(err)
	}
	if running := m.Running(); len(running) != 1 || running[0].WorkspaceID != "ws-1" {
		t.Fatalf("running = %+v", running)
	}
	if err := m.Stop("ws-1", dir, "api"); err != nil {
		t.Fatal(err)
	}
}

// The command line up to 0.1.1 starts a script with a directory but stops it without one.
func TestStopWithoutADirectory(t *testing.T) {
	m := NewManager(nil)
	t.Cleanup(m.Close)
	one, two := t.TempDir(), t.TempDir()
	m.SetWorkspaceDir(func(id string) string { return map[string]string{"ws-1": one}[id] })
	for _, dir := range []string{one, two} {
		writeKajiYAML(t, dir, "scripts:\n  - id: dev\n    command: sleep 30\n")
	}
	if err := m.Stop("", "", "dev"); err == nil || !strings.Contains(err.Error(), "not been started") {
		t.Fatalf("nothing runs: %v", err)
	}
	for _, dir := range []string{one, two} {
		if _, err := m.Start("", dir, "dev"); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Stop("", "", "dev"); err == nil || !strings.Contains(err.Error(), "2 directories") {
		t.Fatalf("two could be meant: %v", err)
	}
	// A script is off the list a moment after its processes are gone.
	left := func(want int) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for len(m.Running()) != want {
			if time.Now().After(deadline) {
				t.Fatalf("running = %+v, want %d", m.Running(), want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := m.Stop("", two, "dev"); err != nil {
		t.Fatal(err)
	}
	left(1)
	// Listed as a workspace's meanwhile, it is still the one that was started without one.
	if list := statuses(t, m, "ws-1", one); !list[0].Running {
		t.Fatalf("list = %+v", list)
	}
	if err := m.Stop("", "", "dev"); err != nil {
		t.Fatal(err)
	}
	left(0)
	// A workspace's own script is none of them.
	if _, err := m.Start("ws-1", one, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("", "", "dev"); err == nil {
		t.Fatal("stopped the script of a workspace that was not named")
	}
}

func TestOutputFromAnOffset(t *testing.T) {
	m := NewManager(nil)
	red := secrets.NewRedactor(map[string]string{"TOKEN": "hunter2-hunter2"})
	m.SetOutputRedactor(func(string) *secrets.Redactor { return red })
	rs := &runningScript{status: protocol.ScriptStatus{ScriptID: "dev", WorkspaceID: "ws", Running: true}}
	m.running["ws:dev"] = rs
	w := &scriptLogWriter{m: m, rs: rs}
	var next int64
	read := func(want string, skipped int64) {
		t.Helper()
		out, err := m.Output(protocol.ScriptOutputRequest{WorkspaceID: "ws", ScriptID: "dev", Offset: next})
		if err != nil || out.Output != want || out.Skipped != skipped {
			t.Fatalf("output from %d = %q, %d skipped, %v, want %q, %d skipped", next, out.Output, out.Skipped, err, want, skipped)
		}
		next = out.Next
	}
	write := func(s string) {
		t.Helper()
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	read("", 0)
	write("tick\ntick\n")
	read("tick\ntick\n", 0)
	read("", 0)
	// The start of a secret and of a character wait for the rest.
	write("key hunter2-")
	read("key ", 0)
	write("hunter2 ok \xe6\xb0")
	read(protocol.RedactedMarker("TOKEN")+" ok ", 0)
	write("\xb4\n")
	read("\u6c34\n", 0)

	// Only the last 32 KiB are kept, from the first whole line on.
	line := strings.Repeat("x", 99) + "\n"
	write(strings.Repeat(line, 1000))
	kept := strings.Repeat(line, 32*1024/100)
	read(kept, int64(1000*100-len(kept)))
	write("hunter2-")
	read("", 0)
	rs.status.Running = false
	read("hunter2-", 0)
	next = 1 << 40
	read("", 0)

	// Asking from the middle of a secret shows none of it.
	at := rs.written
	write("a hunter2-hunter2 b\n")
	for i := range int64(len("hunter2-hunter2") - 1) {
		next = at + 3 + i
		read(protocol.RedactedMarker("TOKEN")+" b\n", 0)
	}
	rs.status.Running = true
	at = rs.written
	write("a hunter2-")
	next = at + 5
	read("", 0)

	// Nor does what is left of a secret of several lines whose first part is no longer kept.
	key := "-----BEGIN KEY-----\n" + strings.Repeat("c2VjcmV0\n", 20) + "-----END KEY-----"
	red = secrets.NewRedactor(map[string]string{"KEY": key})
	fill := strings.Repeat("y", 99) + "\n"
	write("\n" + key + "\n" + strings.Repeat(fill, 326))
	for _, next = range []int64{0, rs.written - 32*1024, rs.written - 32*1024 + 9} {
		out, err := m.Output(protocol.ScriptOutputRequest{WorkspaceID: "ws", ScriptID: "dev", Offset: next})
		if err != nil || strings.Contains(out.Output, "c2VjcmV0") || strings.Contains(out.Output, "END KEY") || !strings.Contains(out.Output, fill) {
			t.Fatalf("output from %d begins with %.200q, %v", next, out.Output, err)
		}
	}
	if _, err := m.Output(protocol.ScriptOutputRequest{WorkspaceID: "ws", ScriptID: "nosuch"}); err == nil {
		t.Fatal("read a script that never ran")
	}
}

func BenchmarkScriptLogWriter(b *testing.B) {
	m := NewManager(nil)
	rs := &runningScript{
		status: protocol.ScriptStatus{WorkspaceID: "ws", ScriptID: "dev", Running: true},
	}
	w := &scriptLogWriter{m: m, rs: rs}
	// Pre-fill the 32 KiB ring so every write exercises steady-state full-buffer behavior.
	seed := []byte(strings.Repeat("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n", 600))
	_, _ = w.Write(seed)
	chunk := []byte("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n")

	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := w.Write(chunk); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScriptLogWriterWithSecrets(b *testing.B) {
	m := NewManager(nil)
	red := secrets.NewRedactor(map[string]string{
		"API_KEY":  "sk-live-secret-token-value-1234567890",
		"DB_PASS":  "super-secret-database-password-987654",
		"JWT_SIGN": "jwt-signing-key-material-abcdef123456",
	})
	m.SetOutputRedactor(func(string) *secrets.Redactor { return red })
	rs := &runningScript{
		status: protocol.ScriptStatus{WorkspaceID: "ws", ScriptID: "dev", Running: true},
	}
	w := &scriptLogWriter{m: m, rs: rs}
	seed := []byte(strings.Repeat("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n", 600))
	_, _ = w.Write(seed)
	chunk := []byte("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n")

	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := w.Write(chunk); err != nil {
			b.Fatal(err)
		}
	}
}

func TestScriptLogWriterImmutableTailAndSlabRollover(t *testing.T) {
	var captured []string
	m := NewManager(func(st protocol.ScriptStatus) {
		captured = append(captured, st.OutputTail)
	})
	red := secrets.NewRedactor(map[string]string{"TOKEN": "secret-val-12345"})
	m.SetOutputRedactor(func(string) *secrets.Redactor { return red })
	rs := &runningScript{
		status: protocol.ScriptStatus{WorkspaceID: "ws", ScriptID: "dev", Running: true},
	}
	w := &scriptLogWriter{m: m, rs: rs}

	// Write > 100 KiB across multiple slab rollovers and verify every captured snapshot stays immutable.
	var expectedCopies []string
	for i := 0; i < 2000; i++ {
		line := "line-" + strconv.Itoa(i) + " tok=secret-val-12345 payload-padding-0123456789\n"
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		if i%250 == 0 {
			expectedCopies = append(expectedCopies, strings.Clone(captured[len(captured)-1]))
		}
	}
	for idx, want := range expectedCopies {
		got := captured[idx*250]
		if got != want {
			t.Fatalf("captured snapshot %d was mutated after later writes", idx*250)
		}
		if strings.Contains(got, "secret-val-12345") {
			t.Fatalf("snapshot %d leaked secret", idx*250)
		}
	}
	rs.mu.Lock()
	wantTail := m.outputTail(rs)
	rs.mu.Unlock()
	if gotTail := captured[len(captured)-1]; gotTail != wantTail {
		t.Fatalf("final incremental tail diverged from outputTail (len %d vs %d)", len(gotTail), len(wantTail))
	}
}

func BenchmarkScriptLogWriterWithOnUpdate(b *testing.B) {
	var lastLen int
	m := NewManager(func(st protocol.ScriptStatus) {
		lastLen = len(st.OutputTail)
	})
	rs := &runningScript{
		status: protocol.ScriptStatus{WorkspaceID: "ws", ScriptID: "dev", Running: true},
	}
	w := &scriptLogWriter{m: m, rs: rs}
	seed := []byte(strings.Repeat("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n", 600))
	_, _ = w.Write(seed)
	chunk := []byte("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n")

	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := w.Write(chunk); err != nil {
			b.Fatal(err)
		}
	}
	if lastLen == 0 {
		b.Fatal("expected non-empty tail")
	}
}

func BenchmarkScriptOutput_NoNewData(b *testing.B) {
	m := NewManager(nil)
	rs := &runningScript{
		status: protocol.ScriptStatus{WorkspaceID: "ws", ScriptID: "dev", Running: true},
	}
	m.running["ws:dev"] = rs
	w := &scriptLogWriter{m: m, rs: rs}
	_, _ = w.Write([]byte(strings.Repeat("INFO [server] handled request 200 OK\n", 900)))
	offset := rs.written

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := m.Output(protocol.ScriptOutputRequest{WorkspaceID: "ws", ScriptID: "dev", Offset: offset})
		if err != nil || out.Output != "" || out.Next != offset {
			b.Fatalf("unexpected output: %+v %v", out, err)
		}
	}
}

func BenchmarkScriptOutput_Delta(b *testing.B) {
	m := NewManager(nil)
	red := secrets.NewRedactor(map[string]string{"API_KEY": "sk-live-secret-token-value-1234567890"})
	m.SetOutputRedactor(func(string) *secrets.Redactor { return red })
	rs := &runningScript{
		status: protocol.ScriptStatus{WorkspaceID: "ws", ScriptID: "dev", Running: true},
	}
	m.running["ws:dev"] = rs
	w := &scriptLogWriter{m: m, rs: rs}
	_, _ = w.Write([]byte(strings.Repeat("INFO [server] handled request 200 OK\n", 900)))
	offset := rs.written - 128

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := m.Output(protocol.ScriptOutputRequest{WorkspaceID: "ws", ScriptID: "dev", Offset: offset})
		if err != nil || len(out.Output) == 0 {
			b.Fatalf("unexpected output: %+v %v", out, err)
		}
	}
}

func BenchmarkScriptDiscover_Cached(b *testing.B) {
	dir := b.TempDir()
	yamlCfg := "scripts:\n  - id: dev\n    name: Dev Server\n    type: service\n    command: npm run dev\n    service_port: 3000\n  - id: test\n    command: go test ./...\n"
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(yamlCfg), 0o644); err != nil {
		b.Fatal(err)
	}
	m := NewManager(nil)
	if _, err := m.Discover(dir); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := m.Discover(dir)
		if err != nil || len(list) != 2 {
			b.Fatalf("got %d %v", len(list), err)
		}
	}
}

func TestDiscoverCacheInvalidationAndIsolation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "kaji.yaml")
	if err := os.WriteFile(p, []byte("scripts:\n  - id: dev\n    command: echo one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	first, err := m.Discover(dir)
	if err != nil || len(first) != 1 || first[0].Command != "echo one" {
		t.Fatalf("first: %+v %v", first, err)
	}
	first[0].Command = "mutated"
	second, err := m.Discover(dir)
	if err != nil || second[0].Command != "echo one" {
		t.Fatalf("cache leaked mutation: %+v %v", second, err)
	}
	if err := os.WriteFile(p, []byte("scripts:\n  - id: dev\n    command: echo two-updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	third, err := m.Discover(dir)
	if err != nil || third[0].Command != "echo two-updated" {
		t.Fatalf("cache did not invalidate on edit: %+v %v", third, err)
	}
}

func TestServiceEnvNameEdgeCases(t *testing.T) {
	cases := map[string]string{
		"api-server":     "API_SERVER",
		"__web--app!!":   "WEB_APP",
		"myService2":     "MYSERVICE2",
		"---":            "",
		"a/b.c:d":        "A_B_C_D",
		"ALREADY_CLEAN1": "ALREADY_CLEAN1",
	}
	for in, want := range cases {
		if got := ServiceEnvName(in); got != want {
			t.Errorf("ServiceEnvName(%q) = %q, want %q", in, got, want)
		}
	}
}
