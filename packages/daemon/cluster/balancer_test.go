//go:build unix && !ios && !android

package cluster

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/scripts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The members are this test binary, started with these variables: a stand-in daemon that locks its home with a file, as the real one does.
const (
	helperVersion = "CLUSTER_TEST_VERSION"
	helperHome    = "CLUSTER_TEST_HOME"
	helperBase    = "CLUSTER_TEST_BASE"
)

func TestMain(m *testing.M) {
	if os.Getenv(helperVersion) != "" {
		runHelper()
	}
	os.Exit(m.Run())
}

func runHelper() {
	version, home := os.Getenv(helperVersion), os.Getenv(helperHome)
	if version == "unstartable" {
		os.Exit(3)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	err := NewMember(MemberOptions{Base: os.Getenv(helperBase), Version: version, Ready: func() error {
		if version == "unready" {
			return errors.New("cannot read the database")
		}
		return nil
	}, Start: func(ln net.Listener) (Daemon, error) {
		lock, err := os.OpenFile(filepath.Join(home, "lock"), os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		_ = lock.Close()
		d := &helperDaemon{home: home, script: filepath.Join(home, "script-"+version)}
		mux := http.NewServeMux()
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
			status := "ok"
			if version == "unhealthy" {
				status = "broken"
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"status": status, "version": version})
		})
		mux.HandleFunc("/who", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, version, " ", r.RemoteAddr) })
		// The real daemon connects to its workers while it starts. This one never lets go of them.
		var worker net.Conn
		if socket := filepath.Join(home, "worker"); fileExists(socket) {
			if worker, err = WorkerLink(os.Getenv(helperBase)).Dial(socket); err != nil {
				return nil, err
			}
			fmt.Fprintln(worker, version)
		}
		mux.HandleFunc("/worker", func(w http.ResponseWriter, _ *http.Request) {
			line, err := bufio.NewReader(worker).ReadString('\n')
			fmt.Fprint(w, line, err)
		})
		mux.HandleFunc("/exit/{code}", func(w http.ResponseWriter, r *http.Request) {
			var code int
			fmt.Sscan(r.PathValue("code"), &code)
			d.Close()
			os.Exit(code)
		})
		d.srv = &http.Server{Handler: mux}
		go func() { _ = d.srv.Serve(ln) }()
		return d, nil
	}}).Run(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// It answers nobody any more and is still there.
	if fileExists(filepath.Join(home, "slow-"+version)) {
		time.Sleep(time.Second)
	}
	os.Exit(0)
}

func fileExists(path string) bool { _, err := os.Stat(path); return err == nil }

type helperDaemon struct {
	home, script string
	srv          *http.Server
	once         sync.Once
}

func (d *helperDaemon) Drain(time.Duration) protocol.DaemonPrepareRestartResponse {
	if _, err := os.Stat(filepath.Join(d.home, "busy")); err == nil {
		return protocol.DaemonPrepareRestartResponse{Busy: protocol.DaemonBusy{Reasons: []string{"1 kiln job"}}}
	}
	// A real daemon takes a while to close, during which clients keep arriving.
	time.Sleep(200 * time.Millisecond)
	d.Close()
	return protocol.DaemonPrepareRestartResponse{Ready: true}
}

func (d *helperDaemon) OwnScripts() []scripts.Snapshot {
	_, err := os.Stat(d.script)
	return []scripts.Snapshot{{Status: protocol.ScriptStatus{ScriptID: "dev", WorkspaceID: "w", Running: err == nil}}}
}
func (d *helperDaemon) StopScripts() { _ = os.Remove(d.script) }
func (d *helperDaemon) Close() {
	d.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.srv.Shutdown(ctx)
		_ = os.Remove(filepath.Join(d.home, "lock"))
	})
}

type helperProcess struct {
	*exec.Cmd
	stdin io.Closer
}

func (p helperProcess) PID() int  { return p.Process.Pid }
func (p helperProcess) Wait() int { _ = p.Cmd.Wait(); return p.ProcessState.ExitCode() }
func (p helperProcess) Stop()     { _ = p.stdin.Close() }
func (p helperProcess) Kill()     { _ = p.Process.Kill() }

type fixture struct {
	*Balancer
	t                    *testing.T
	home, addr           string
	done                 chan error
	replaced, rolledBack atomic.Int32
}

func startBalancer(t *testing.T) *fixture {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "kaji-cluster-test-")
	if err != nil {
		t.Fatal(err)
	}
	// Workers listen in the home, and the path of a Unix socket is short, which the test's own directory is not on macOS.
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, home: home, addr: ln.Addr().String(), done: make(chan error, 1)}
	f.Balancer = New(Options{
		Listener: ln, Dir: dir, Log: slog.New(slog.DiscardHandler),
		Spawn: func(spec Spec) (Process, error) {
			cmd := exec.Command(exe)
			cmd.Env = append(os.Environ(), helperVersion+"="+spec.Binary, helperHome+"="+f.home, helperBase+"="+spec.Base)
			cmd.Stderr = os.Stderr
			stdin, err := cmd.StdinPipe()
			if err != nil {
				return nil, err
			}
			return helperProcess{cmd, stdin}, cmd.Start()
		},
		Newer:    func(offered, active string) bool { return offered > active },
		Previous: func(active string) string { return map[string]string{"2": "1"}[active] },
		RollBack: func(active string) (devrelease.DaemonTarget, func(), error) {
			if active != "2" {
				return devrelease.DaemonTarget{}, nil, errors.New("no previous version")
			}
			return devrelease.DaemonTarget{Binary: "1", Version: "1"}, func() {}, nil
		},
		Replaced:   func(_, _ devrelease.DaemonTarget) { f.replaced.Add(1) },
		RolledBack: func() { f.rolledBack.Add(1) },
	})
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { f.done <- f.Run(ctx, "1"); close(finished) }()
	t.Cleanup(func() {
		cancel()
		<-finished
		if n := len(f.Status().Members); n != 0 {
			t.Errorf("%d members outlived the balancer", n)
		}
		_ = os.RemoveAll(dir)
	})
	f.expect("1")
	return f
}

func (f *fixture) get(path string) (string, error) {
	client := http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://" + f.addr + path)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

func (f *fixture) expect(version string) {
	f.t.Helper()
	got, err := f.get("/who")
	if err != nil || !strings.HasPrefix(got, version+" ") {
		f.t.Fatalf("answered by %q (%v), want %s", got, err, version)
	}
}

func (f *fixture) replace(version string) error {
	return f.Replace(context.Background(), protocol.ClusterUpdate, devrelease.DaemonTarget{Binary: version, Version: version})
}

func (f *fixture) eventually(what string, ok func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("timed out: %s; members %+v", what, f.Status().Members)
		}
	}
}

func TestReplaceLosesNoConnection(t *testing.T) {
	f := startBalancer(t)
	stop := make(chan struct{})
	var served atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := f.get("/who"); err != nil {
					t.Errorf("a request failed during the replacement: %v", err)
					return
				}
				served.Add(1)
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
	for _, v := range []string{"2", "3"} {
		if err := f.replace(v); err != nil {
			t.Fatal(err)
		}
		f.expect(v)
	}
	close(stop)
	wg.Wait()
	if served.Load() == 0 || f.replaced.Load() != 2 {
		t.Fatalf("served %d requests, replaced %d times", served.Load(), f.replaced.Load())
	}
	f.eventually("the drained members leave", func() bool { return len(f.Status().Members) == 1 })
}

func TestMemberSeesTheClientsAddress(t *testing.T) {
	f := startBalancer(t)
	c, err := net.Dial("tcp", f.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET /who HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if want := "1 " + c.LocalAddr().String(); string(body) != want {
		t.Fatalf("the daemon sees %q, want %q", body, want)
	}
	// Whoever skips the balancer has no address and is turned away.
	f.mu.Lock()
	socket := PublicSocket(f.active.base)
	f.mu.Unlock()
	direct, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer direct.Close()
	fmt.Fprintf(direct, "GET /who HTTP/1.1\r\nHost: localhost\r\n\r\n")
	_ = direct.SetReadDeadline(time.Now().Add(5 * time.Second))
	if resp, err := http.ReadResponse(bufio.NewReader(direct), nil); err == nil && resp.StatusCode == http.StatusOK {
		t.Fatal("a connection without a PROXY header was served")
	}
}

func TestBusyDaemonStays(t *testing.T) {
	f := startBalancer(t)
	busy := filepath.Join(f.home, "busy")
	if err := os.WriteFile(busy, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pid := f.Status().Members[0].PID
	var be *BusyError
	if err := f.replace("2"); !errors.As(err, &be) || be.Reasons[0] != "1 kiln job" {
		t.Fatalf("replace: %v", err)
	}
	f.expect("1")
	if r := f.Status().Rollout; r == nil || r.State != protocol.RolloutWaiting || r.From != "1" || r.To != "2" || r.FinishedAt == nil {
		t.Fatalf("rollout %+v", r)
	}
	if st := f.Status().Members; len(st) != 1 || st[0].PID != pid || st[0].State != StateActive {
		t.Fatalf("members %+v", st)
	}
	_ = os.Remove(busy)
	if err := f.replace("2"); err != nil {
		t.Fatal(err)
	}
	f.expect("2")
}

func TestBrokenDaemonIsRolledBack(t *testing.T) {
	f := startBalancer(t)
	pid := f.Status().Members[0].PID
	if err := f.replace("unstartable"); err == nil {
		t.Fatal("a daemon that cannot start took over")
	}
	if err := f.replace("unready"); err == nil || !strings.Contains(err.Error(), "cannot read the database") {
		t.Fatalf("replace with a daemon that is not ready: %v", err)
	}
	// It never got as far as asking the old one to hand over.
	if st := f.Status().Members; len(st) != 1 || st[0].PID != pid {
		t.Fatalf("members %+v", st)
	}
	if err := f.replace("unhealthy"); err == nil || !strings.Contains(err.Error(), "1 is back") {
		t.Fatalf("replace: %v", err)
	}
	f.expect("1")
	if r := f.Status().Rollout; r.State != protocol.RolloutFailed || r.To != "unhealthy" || r.Error == "" {
		t.Fatalf("rollout %+v", r)
	}
	if f.replaced.Load() != 0 {
		t.Fatal("a failed replacement was reported as done")
	}
}

func TestCrashWithinTheTrialGoesBack(t *testing.T) {
	f := startBalancer(t)
	if err := f.replace("2"); err != nil {
		t.Fatal(err)
	}
	_, _ = f.get("/exit/9")
	f.eventually("the previous daemon is back", func() bool { got, err := f.get("/who"); return err == nil && strings.HasPrefix(got, "1 ") })
	if f.rolledBack.Load() != 1 {
		t.Fatalf("rolled back %d times", f.rolledBack.Load())
	}
}

func TestCrashedDaemonIsStartedAgain(t *testing.T) {
	f := startBalancer(t)
	for range maxCrashes {
		pid := f.Status().Members[0].PID
		_, _ = f.get("/exit/9")
		f.expect("1")
		if st := f.Status().Members; len(st) != 1 || st[0].PID == pid {
			t.Fatalf("members after a crash: %+v", st)
		}
	}
	// One that keeps crashing ends the balancer, and the service manager takes over.
	_, _ = f.get("/exit/9")
	if err := <-f.done; err == nil || !strings.Contains(err.Error(), "code 9") {
		t.Fatalf("run: %v", err)
	}
}

func TestDrainingDaemonKeepsItsScripts(t *testing.T) {
	f := startBalancer(t)
	script := filepath.Join(f.home, "script-1")
	if err := os.WriteFile(script, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.home, "slow-2"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"2", "3"} {
		if err := f.replace(v); err != nil {
			t.Fatal(err)
		}
	}
	f.expect("3")
	// The active member learns about them from the balancer, also while the one before it is leaving.
	balancer := NewClient(ControlSocket(f.controlBase()))
	if list, err := balancer.Scripts(t.Context()); err != nil || !slices.ContainsFunc(list, func(s scripts.Snapshot) bool { return s.Status.Running }) {
		t.Fatalf("scripts while a member leaves: %+v, %v", list, err)
	}
	f.eventually("only the member with the script drains", func() bool { return len(f.Status().Members) == 2 })
	st := f.Status().Members
	if st[0].Version != "1" || st[0].State != StateDraining || st[1].State != StateActive {
		t.Fatalf("members %+v", st)
	}
	list, err := balancer.Scripts(t.Context())
	if err != nil || len(list) != 1 || !list[0].Status.Running {
		t.Fatalf("scripts of the draining member: %+v, %v", list, err)
	}
	_ = os.Remove(script)
	if _, err := balancer.Scripts(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.eventually("the empty member leaves", func() bool { return len(f.Status().Members) == 1 })
}

func TestDrain(t *testing.T) {
	f := startBalancer(t)
	if err := os.WriteFile(filepath.Join(f.home, "script-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := f.Status().Members[0].PID
	drain := func(pid int) error {
		return f.Act(protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: pid})
	}
	if err := drain(1); err == nil {
		t.Fatal("drained a process that is no member")
	}
	// The active daemon makes room for a fresh one of its version, which is no update.
	if err := drain(old); err != nil {
		t.Fatal(err)
	}
	f.eventually("the fresh daemon takes over", func() bool { r := f.Status().Rollout; return r != nil && r.State != protocol.RolloutRunning })
	st := f.Status()
	if len(st.Members) != 2 || st.Members[0].PID != old || st.Members[0].Scripts != 1 || st.Members[1].State != StateActive || st.Members[0].StartedAt.IsZero() {
		t.Fatalf("members %+v", st.Members)
	}
	if f.replaced.Load() != 0 || st.Rollout.Action != protocol.ClusterDrain || st.Rollout.State != protocol.RolloutDone {
		t.Fatalf("replaced %d, rollout %+v", f.replaced.Load(), st.Rollout)
	}
	if err := drain(old); err != nil {
		t.Fatal(err)
	}
	f.eventually("the drained member leaves", func() bool { return len(f.Status().Members) == 1 })
}

func TestRestartAndShutdown(t *testing.T) {
	f := startBalancer(t)
	pid := f.Status().Members[0].PID
	_, _ = f.get(fmt.Sprintf("/exit/%d", ExitRestart))
	f.expect("1")
	if st := f.Status().Members; len(st) != 1 || st[0].PID == pid {
		t.Fatalf("members after a restart: %+v", st)
	}
	if err := NewClient(ControlSocket(f.controlBase())).Leaving(context.Background()); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", f.addr)
	if err != nil {
		t.Fatalf("the address is still taken after the daemon left: %v", err)
	}
	_ = ln.Close()
	f.mu.Lock()
	m := f.active
	f.mu.Unlock()
	m.proc.Stop()
	if err := <-f.done; err != nil {
		t.Fatalf("run after a shutdown: %v", err)
	}
}
