//go:build !js && !ios && !android

package sshtunnel

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// runSSH runs the system ssh client; its stderr is kept (bounded) for failure classification.
func runSSH(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) (string, error) {
	bin, err := exec.LookPath("ssh")
	if err != nil {
		return "", errors.New("ssh client not found on PATH")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr limitedBuffer
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	return stderr.String(), err
}

// sshError turns a failed ssh run into a typed error.
func sshError(stderr string, err error) error {
	if code, ok := ClassifySSHFailure(stderr); ok {
		return &BootstrapError{Code: code, Detail: lastLine(stderr)}
	}
	detail := lastLine(withoutKnownHostsNotices(stderr))
	if detail == "" && err != nil {
		detail = err.Error()
	}
	return &BootstrapError{Code: ErrSSHFailed, Detail: detail}
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}

// Probe reports a host's platform, installed kaji and daemon in one non-mutating ssh round trip (Cindy installer.ts probeRemoteAgent).
func Probe(ctx context.Context, t Target) (ProbeResult, error) {
	args, err := t.sshArgs("sh -s")
	if err != nil {
		return ProbeResult{}, err
	}
	var out strings.Builder
	stderr, err := runSSH(ctx, args, strings.NewReader(probeScript), &out)
	if err != nil && !strings.Contains(out.String(), probeEnd) {
		return ProbeResult{}, sshError(stderr, err)
	}
	return ParseProbeOutput(out.String())
}

//go:embed probe_daemon.sh
var probeDaemonScript string

// ProbeDaemon reports the kaji whose daemon runs on a host, and its home, without changing anything. Unlike Probe, which looks only where SSH host setup installs kaji, it also finds the kaji of the daemon's service and the one on the user's PATH. When no daemon runs, it reports the first kaji it finds.
func ProbeDaemon(ctx context.Context, t Target) (ProbeResult, error) {
	args, err := t.sshArgs("sh -s")
	if err != nil {
		return ProbeResult{}, err
	}
	var out strings.Builder
	stderr, err := runSSH(ctx, args, strings.NewReader(probeDaemonScript), &out)
	if ctx.Err() != nil {
		return ProbeResult{}, ctx.Err()
	}
	if err != nil {
		return ProbeResult{}, sshError(stderr, err)
	}
	return parseDaemonProbe(out.String())
}

// parseDaemonProbe picks from the blocks of probe_daemon.sh the first with a running daemon, or else the first with a kaji.
func parseDaemonProbe(out string) (ProbeResult, error) {
	var found ProbeResult
	blocks := strings.SplitAfter(out, probeEnd)
	for i, block := range blocks {
		if i > 0 && i == len(blocks)-1 {
			break // what follows the last block
		}
		r, err := ParseProbeOutput(block)
		if err != nil {
			return r, err
		}
		if r.Installed && r.DaemonRunning {
			return r, nil
		}
		if i == 0 || !found.Installed && r.Installed {
			found = r
		}
	}
	return found, nil
}

// ScriptError is a script that ran on the host and failed there, as opposed to a host that could not be reached.
type ScriptError struct {
	ExitCode int
	Output   string
}

func (e *ScriptError) Error() string {
	return fmt.Sprintf("the script exited with status %d: %s", e.ExitCode, lastLine(e.Output))
}

// Run runs a shell script on a host, passing it on stdin so that its text appears in no argument list, and returns the end of what it printed. A script that fails is an error with its exit status; the output stays bounded.
func Run(ctx context.Context, t Target, script string) (output string, err error) {
	args, err := t.sshArgs("sh -s")
	if err != nil {
		return "", err
	}
	var out limitedBuffer
	stderr, err := runSSH(ctx, args, strings.NewReader(script), &out)
	output = strings.TrimSpace(out.String() + "\n" + withoutKnownHostsNotices(stderr))
	if err == nil {
		return output, nil
	}
	if ctx.Err() != nil {
		return output, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() != 255 {
		return output, &ScriptError{ExitCode: exit.ExitCode(), Output: output}
	}
	return output, sshError(stderr, err)
}

// LocalCLI describes the kaji binary at path for streaming to hosts of this machine's platform.
func LocalCLI(path, version string) (*LocalBinary, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return nil, err
	}
	return &LocalBinary{Path: path, Platform: Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}, Version: version, SHA256: hex.EncodeToString(h.Sum(nil)), Size: n}, nil
}

// Bootstrap probes a host and installs, updates and starts its kaji daemon as needed, reporting every step to onEvent (Cindy installRemoteAgent, Orca ssh-host-server-on-connect.ts). It returns the probe taken before any change.
func Bootstrap(ctx context.Context, opts BootstrapOptions, onEvent func(BootstrapEvent)) (ProbeResult, error) {
	t, err := opts.Target.Normalize()
	if err != nil {
		return ProbeResult{}, err
	}
	progress := func(format string, args ...any) {
		onEvent(BootstrapEvent{Kind: "progress", Message: fmt.Sprintf(format, args...)})
	}
	progress("Connecting to %s", t.Host)
	probe, err := Probe(ctx, t)
	if err != nil {
		return probe, err
	}
	switch {
	case !probe.Installed:
		progress("%s, kaji not installed", probe.Platform)
	case probe.DaemonRunning && probe.DaemonHealthy:
		progress("%s, kaji %s running", probe.Platform, probe.Version)
	default:
		progress("%s, kaji %s installed, daemon stopped", probe.Platform, probe.Version)
	}
	plan, err := PlanInstall(probe, opts)
	if err != nil {
		return probe, err
	}
	if plan.UpToDate {
		return probe, finishBootstrap(ctx, t, opts.Version, onEvent)
	}
	onEvent(BootstrapEvent{Kind: "installing", Message: opts.Version})
	if plan.Source == SourceRelease {
		progress("Downloading kaji %s for %s", opts.Version, probe.Platform)
		opts.Local, err = opts.Release(ctx, probe.Platform)
		if ctx.Err() != nil {
			return probe, ctx.Err()
		}
		if err != nil {
			return probe, &BootstrapError{Code: ErrReleaseUnavailable, Detail: err.Error()}
		}
		plan.Source = SourceStdin
	}
	command, err := installCommand(installArgs(plan, opts, t.DaemonPort))
	if err != nil {
		return probe, err
	}
	args, err := t.sshArgs(command)
	if err != nil {
		return probe, err
	}
	stdin := []io.Reader{strings.NewReader(bootstrapScript)}
	if plan.Source == SourceStdin {
		f, err := os.Open(opts.Local.Path)
		if err != nil {
			return probe, err
		}
		defer f.Close()
		stdin = append(stdin, f)
	}
	pr, pw := io.Pipe()
	var final *BootstrapEvent
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			ev := ParseBootstrapLine(sc.Text())
			if ev.Kind == "ready" || ev.Kind == "error" {
				e := ev
				final = &e
			}
			if ev.Kind != "ready" {
				onEvent(ev)
			}
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	stderr, runErr := runSSH(ctx, args, io.MultiReader(stdin...), pw)
	_ = pw.Close()
	<-done
	switch {
	case final != nil && final.Kind == "ready":
		return probe, finishBootstrap(ctx, t, final.Message, onEvent)
	case final != nil:
		return probe, &BootstrapError{Code: final.Code, Detail: final.Message}
	case ctx.Err() != nil:
		return probe, ctx.Err()
	}
	return probe, sshError(stderr, runErr)
}

// finishBootstrap checks that the daemon is reachable the way the app connects, through `ssh -W`, before reporting READY: sshd may forbid TCP forwarding even though commands run (Orca ssh-host-server-setup-failure.ts).
func finishBootstrap(ctx context.Context, t Target, version string, onEvent func(BootstrapEvent)) error {
	onEvent(BootstrapEvent{Kind: "progress", Message: fmt.Sprintf("Checking the tunnel to 127.0.0.1:%d", t.DaemonPort)})
	if err := checkTunnel(ctx, t); err != nil {
		return err
	}
	onEvent(BootstrapEvent{Kind: "ready", Message: version})
	return nil
}

// checkTunnel sends one HTTP request for /health through `ssh -W`; any HTTP response proves the path works.
func checkTunnel(ctx context.Context, t Target) error {
	conn, err := DialContext(ctx, t)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return checkHealth(conn)
}

// checkHealth reads the answer even when the request could not be written: ssh may have answered, or said why it failed, and exited before it.
func checkHealth(conn io.ReadWriter) error {
	_, writeErr := io.WriteString(conn, "GET /health HTTP/1.0\r\nHost: 127.0.0.1\r\n\r\n")
	line, err := bufio.NewReader(conn).ReadString('\n')
	if strings.HasPrefix(line, "HTTP/") {
		return nil
	}
	var be *BootstrapError
	if errors.As(err, &be) {
		return be
	}
	if writeErr != nil {
		return &BootstrapError{Code: ErrSSHFailed, Detail: writeErr.Error()}
	}
	detail := strings.TrimSpace(line)
	if err != nil {
		detail = err.Error()
	}
	return &BootstrapError{Code: ErrDaemonNotRunning, Detail: detail}
}
