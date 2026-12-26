//go:build !js && !ios && !android

// Package control starts, finds and stops a Kaji daemon running as its own `kaji daemon run` process, for the CLI and the desktop app.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// DefaultStartTimeout bounds how long Start waits for a spawned daemon to answer /health.
const DefaultStartTimeout = 60 * time.Second

// Instance is a running daemon as its PID record and /health describe it.
type Instance struct {
	config.PIDRecord
	Healthy bool
}

// StartOptions configures a detached daemon launch.
type StartOptions struct {
	// Home is the Kaji home directory (empty resolves $KAJI_HOME or ~/.kaji).
	Home string
	// Binary is the kaji CLI executable to run as `<Binary> daemon run`.
	Binary string
	// Args are appended after `daemon run --home <home>` (e.g. --listen, --desktop-managed).
	Args []string
	// Env replaces the child's environment when non-nil.
	Env []string
	// Timeout bounds the wait for readiness; zero means DefaultStartTimeout.
	Timeout time.Duration
}

// StartResult reports what Start did.
type StartResult struct {
	Spawned  bool
	Instance Instance
	LogPath  string
}

// StopOptions configures Stop.
type StopOptions struct {
	// Timeout bounds the graceful exit; zero means 15s.
	Timeout time.Duration
	// Force permits SIGKILL after Timeout.
	Force bool
	// KillTimeout bounds the wait after a forced kill; zero means 3s.
	KillTimeout time.Duration
	// RequestShutdown asks the daemon to exit over its RPC connection; when nil or failing, Stop signals the process instead.
	RequestShutdown func(ctx context.Context, inst Instance) error
}

// StopResult reports what Stop did.
type StopResult struct {
	Action string `json:"action"` // "not_running" | "stopped" | "killed"
	PID    int    `json:"pid,omitempty"`
	Forced bool   `json:"forced,omitempty"`
}

// ErrUnresponsive is returned when the recorded daemon process is alive but does not answer /health, so Stop will not signal it without Force.
var ErrUnresponsive = errors.New("the recorded daemon process does not answer /health")

// takeoverWait bounds how long find waits for a daemon behind a balancer that does not answer, because another one usually takes over from it at that moment.
const takeoverWait = 10 * time.Second

// Find returns the daemon published for home when its process, or the balancer in front of it, is alive. Healthy reports whether /health answered with the same server ID.
func Find(home string) (Instance, bool, error) {
	mgr, err := config.OpenRecords(home)
	if err != nil {
		return Instance{}, false, err
	}
	return find(mgr)
}

// Alive reports whether the process of the daemon published for home, or the balancer in front of it, exists. Unlike Find it asks the daemon nothing, so a busy one counts too.
func Alive(home string) bool {
	mgr, err := config.OpenRecords(home)
	if err != nil {
		return false
	}
	rec, err := mgr.ReadPID()
	return err == nil && rec.ListenAddr != "" && (ProcessAlive(rec.PID) || ProcessAlive(rec.BalancerPID))
}

func find(mgr *config.Manager) (Instance, bool, error) {
	for deadline := time.Now().Add(takeoverWait); ; time.Sleep(100 * time.Millisecond) {
		inst, ok, err := look(mgr)
		if err != nil || !ok || inst.Healthy || inst.BalancerPID == 0 || time.Now().After(deadline) {
			return inst, ok, err
		}
	}
}

func look(mgr *config.Manager) (Instance, bool, error) {
	rec, err := mgr.ReadPID()
	if errors.Is(err, os.ErrNotExist) {
		return Instance{}, false, nil
	}
	if err != nil {
		return Instance{}, false, err
	}
	if !ProcessAlive(rec.PID) && !ProcessAlive(rec.BalancerPID) {
		return Instance{}, false, nil
	}
	inst := Instance{PIDRecord: rec}
	inst.Healthy = probeHealth(rec.ListenAddr, rec.ServerID, time.Second)
	return inst, true, nil
}

// Answers asks the daemon of inst once more, with more time than Find has: on a busy computer a healthy daemon can need longer. One that is gone, or another one at its address, is still told at once.
func (inst Instance) Answers(timeout time.Duration) bool {
	return probeHealth(inst.ListenAddr, inst.ServerID, timeout)
}

// Start launches `kaji daemon run` detached from the caller (its own session or process group, output appended to daemon.log) unless a healthy daemon already serves home, and waits until it answers /health.
func Start(opts StartOptions) (StartResult, error) {
	mgr, err := config.Open(opts.Home)
	if err != nil {
		return StartResult{}, err
	}
	logPath := mgr.LogPath()
	if inst, ok, err := find(mgr); err != nil {
		return StartResult{}, err
	} else if ok && inst.Healthy {
		return StartResult{Instance: inst, LogPath: logPath}, nil
	}
	if strings.TrimSpace(opts.Binary) == "" {
		return StartResult{}, errors.New("no kaji executable to launch the daemon with")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultStartTimeout
	}

	if err := config.RotateLogIfLarge(logPath, config.DaemonLogMaxBytes); err != nil {
		return StartResult{}, err
	}
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return StartResult{}, fmt.Errorf("open daemon log: %w", err)
	}
	defer logf.Close()

	args := append([]string{"daemon", "run", "--home", mgr.HomeDir()}, opts.Args...)
	cmd := exec.Command(opts.Binary, args...)
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.Stdin = nil
	if opts.Env != nil {
		cmd.Env = opts.Env
	}
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return StartResult{}, fmt.Errorf("start daemon: %w", err)
	}
	pid := cmd.Process.Pid
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.Now().Add(timeout)
	delay := 10 * time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for time.Now().Before(deadline) {
		select {
		case werr := <-exited:
			return StartResult{}, startFailure(logPath, werr)
		case <-timer.C:
		}
		rec, err := mgr.ReadPID()
		if err == nil && (rec.PID == pid || rec.BalancerPID == pid) {
			if probeHealth(rec.ListenAddr, rec.ServerID, time.Second) {
				return StartResult{Spawned: true, Instance: Instance{PIDRecord: rec, Healthy: true}, LogPath: logPath}, nil
			}
		}
		if delay < 100*time.Millisecond {
			delay *= 2
			if delay > 100*time.Millisecond {
				delay = 100 * time.Millisecond
			}
		}
		timer.Reset(delay)
	}
	return StartResult{}, fmt.Errorf("daemon (pid %d) was not ready within %s; see %s", pid, timeout, logPath)
}

func startFailure(logPath string, werr error) error {
	msg := "daemon exited during startup"
	if werr != nil {
		msg += " (" + werr.Error() + ")"
	}
	if tail, _ := config.TailFile(logPath, 5, 16*1024); len(tail) > 0 {
		msg += ":\n" + strings.Join(tail, "\n")
	}
	return errors.New(msg)
}

// Stop asks the daemon for home to exit, first over RequestShutdown and otherwise by signal, and waits for it to go away.
func Stop(home string, opts StopOptions) (StopResult, error) {
	mgr, err := config.OpenRecords(home)
	if err != nil {
		return StopResult{}, err
	}
	inst, ok, err := find(mgr)
	if err != nil {
		return StopResult{}, err
	}
	if !ok {
		mgr.ClearPID()
		return StopResult{Action: "not_running"}, nil
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	killTimeout := opts.KillTimeout
	if killTimeout <= 0 {
		killTimeout = 3 * time.Second
	}

	requested := false
	if opts.RequestShutdown != nil && inst.Healthy {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		requested = opts.RequestShutdown(ctx, inst) == nil
		cancel()
	}
	if !requested {
		if !inst.Healthy && !opts.Force {
			// Without a /health answer nothing proves the recorded PID is still the daemon: after a crash the OS may have reused it for an unrelated process.
			return StopResult{PID: inst.PID}, fmt.Errorf("%w (pid %d, %s); rerun with --force to signal it anyway", ErrUnresponsive, inst.PID, inst.ListenAddr)
		}
		if err := terminate(inst.PID); err != nil && !opts.Force {
			return StopResult{PID: inst.PID}, fmt.Errorf("signal daemon pid %d: %w", inst.PID, err)
		}
	}
	if waitGone(inst, timeout) {
		return StopResult{Action: "stopped", PID: inst.PID}, nil
	}
	if !opts.Force {
		return StopResult{PID: inst.PID}, fmt.Errorf("daemon pid %d did not exit within %s; rerun with --force", inst.PID, timeout)
	}
	for _, pid := range []int{inst.PID, inst.BalancerPID} {
		if pid <= 0 {
			continue
		}
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	}
	if waitGone(inst, killTimeout) {
		mgr.ClearPID()
		return StopResult{Action: "killed", PID: inst.PID, Forced: true}, nil
	}
	return StopResult{PID: inst.PID}, fmt.Errorf("daemon pid %d survived a forced kill", inst.PID)
}

// waitGone waits until the daemon process and its balancer, which holds the listen address, exit.
func waitGone(inst Instance, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	delay := 10 * time.Millisecond
	for {
		if !ProcessAlive(inst.PID) && (inst.BalancerPID == 0 || !ProcessAlive(inst.BalancerPID)) {
			return true
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		if delay > rem {
			delay = rem
		}
		time.Sleep(delay)
		if delay < 100*time.Millisecond {
			delay *= 2
			if delay > 100*time.Millisecond {
				delay = 100 * time.Millisecond
			}
		}
	}
}

// healthClient is shared across local /health probes; Proxy is nil so loopback probes skip environment proxy parsing and reuse keep-alive connections.
var healthClient = &http.Client{
	Transport: &http.Transport{
		Proxy:               nil,
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
	},
}

// Healthy reports whether a Kaji daemon answers /health on addr.
func Healthy(addr string) bool { return probeHealth(addr, "", 400*time.Millisecond) }

func isSimpleHostPort(addr string) bool {
	for i := 0; i < len(addr); i++ {
		c := addr[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '?' || c == '#' || c == '%' || c == '@' || c == '\\' {
			return false
		}
	}
	return true
}

// parseHealthFast parses flat JSON health payloads like {"status":"ok","serverId":"..."}
// without reflection; returns handled=false on unexpected syntax so json.Unmarshal handles it.
func parseHealthFast(raw []byte, wantServerID string) (ok, handled bool) {
	n := len(raw)
	i := 0
	for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
		i++
	}
	if i >= n || raw[i] != '{' {
		return false, false
	}
	i++
	var statusOK bool
	serverIDMatch := wantServerID == ""
	for {
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n {
			return false, false
		}
		if raw[i] == '}' {
			i++
			for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
				i++
			}
			if i != n {
				return false, false
			}
			return statusOK && serverIDMatch, true
		}
		if raw[i] != '"' {
			return false, false
		}
		i++
		kStart := i
		for i < n && raw[i] != '"' {
			if raw[i] == '\\' || raw[i] < 0x20 {
				return false, false
			}
			i++
		}
		if i >= n {
			return false, false
		}
		key := raw[kStart:i]
		i++
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n || raw[i] != ':' {
			return false, false
		}
		i++
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n {
			return false, false
		}
		if raw[i] == '"' {
			i++
			vStart := i
			for i < n && raw[i] != '"' {
				if raw[i] == '\\' || raw[i] < 0x20 {
					return false, false
				}
				i++
			}
			if i >= n {
				return false, false
			}
			val := raw[vStart:i]
			i++
			switch string(key) {
			case "status":
				statusOK = string(val) == "ok"
			case "serverId":
				if wantServerID != "" {
					serverIDMatch = string(val) == wantServerID
				}
			}
		} else if raw[i] == '{' || raw[i] == '[' {
			return false, false
		} else {
			// Skip simple scalar (number, bool, null) for unrelated fields.
			if string(key) == "status" || string(key) == "serverId" {
				return false, false
			}
			for i < n && raw[i] != ',' && raw[i] != '}' && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
		}
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i < n && raw[i] == ',' {
			i++
			continue
		}
		if i < n && raw[i] == '}' {
			continue
		}
		return false, false
	}
}

var emptyHeader = http.Header{}

// probeHealth checks that /health on addr answers for serverID.
func probeHealth(addr, serverID string, timeout time.Duration) bool {
	if addr == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var req *http.Request
	if isSimpleHostPort(addr) {
		r := http.Request{
			Method:     http.MethodGet,
			URL:        &url.URL{Scheme: "http", Host: addr, Path: "/health"},
			Proto:      "HTTP/1.1",
			ProtoMajor: 1,
			ProtoMinor: 1,
			Header:     emptyHeader,
			Host:       addr,
		}
		req = r.WithContext(ctx)
	} else {
		var err error
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/health", nil)
		if err != nil {
			return false
		}
	}
	resp, err := healthClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return false
	}
	var buf [1024]byte
	n, err := io.ReadFull(resp.Body, buf[:])
	var raw []byte
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		raw = buf[:n]
	} else if err != nil {
		return false
	} else {
		rest, rerr := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		if rerr != nil {
			return false
		}
		raw = make([]byte, n+len(rest))
		copy(raw, buf[:n])
		copy(raw[n:], rest)
	}
	if ok, handled := parseHealthFast(raw, serverID); handled {
		return ok
	}
	var body struct {
		Status   string `json:"status"`
		ServerID string `json:"serverId"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return false
	}
	return body.Status == "ok" && (serverID == "" || body.ServerID == serverID)
}
