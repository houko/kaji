//go:build !js && !ios && !android

package remotevideo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const workerEnv = "KAJI_TEST_VIDEO_WORKER"

func TestMain(m *testing.M) {
	if os.Getenv(workerEnv) == "" {
		os.Exit(m.Run())
	}
	out := os.Stdout
	os.Stdout = os.Stderr
	if err := Serve(stdio{os.Stdin, out}, workerSession); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type stdio struct{ in, out *os.File }

func (s stdio) Read(p []byte) (int, error)  { return s.in.Read(p) }
func (s stdio) Write(p []byte) (int, error) { return s.out.Write(p) }
func (s stdio) Close() error                { return errors.Join(s.in.Close(), s.out.Close()) }

// workerSession answers each line with the process's ID and the line, and does what some lines ask for.
func workerSession(ctx context.Context, st io.ReadWriteCloser) error {
	in := bufio.NewScanner(st)
	for in.Scan() {
		switch line := in.Text(); line {
		case "fail":
			return errors.New("no picture here")
		case "crash":
			fmt.Fprintln(os.Stderr, "the encoder crashed")
			os.Exit(3)
		case "hang":
			select {}
		case "flood":
			_, _ = st.Write(make([]byte, 64<<20))
		default:
			fmt.Fprintf(st, "%d %s\n", os.Getpid(), line)
		}
	}
	return in.Err()
}

func testHost(t *testing.T, share bool) *Host {
	h := &Host{Share: share, Command: func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0])
		cmd.Env = append(os.Environ(), workerEnv+"=1")
		return cmd
	}}
	t.Cleanup(h.Close)
	return h
}

// viewer is a client of a session.
type viewer struct {
	net.Conn
	in     *bufio.Reader
	served chan error
}

func view(t *testing.T, h *Host) *viewer {
	t.Helper()
	near, far := net.Pipe()
	v := &viewer{Conn: near, in: bufio.NewReader(near), served: make(chan error, 1)}
	go func() { v.served <- h.Serve(t.Context(), far) }()
	t.Cleanup(func() { near.Close() })
	return v
}

// pid is the process that serves v.
func (v *viewer) pid(t *testing.T) string {
	t.Helper()
	_ = v.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.WriteString(v, "hello\n"); err != nil {
		t.Fatal(err)
	}
	line, err := v.in.ReadString('\n')
	pid, rest, _ := strings.Cut(line, " ")
	if err != nil || rest != "hello\n" {
		t.Fatalf("the session answered %q, %v", line, err)
	}
	return pid
}

func (v *viewer) say(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(v, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func (v *viewer) result(t *testing.T) error {
	t.Helper()
	select {
	case err := <-v.served:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the session does not end")
		return nil
	}
}

func set[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func TestSessionsShareAProcess(t *testing.T) {
	h := testHost(t, true)
	a, b := view(t, h), view(t, h)
	pid := a.pid(t)
	if got := b.pid(t); got != pid {
		t.Fatalf("two sessions run in the processes %s and %s", pid, got)
	}
	a.Close()
	if err := a.result(t); err != nil {
		t.Fatalf("a client that left ended its session with %v", err)
	}
	if got := b.pid(t); got != pid {
		t.Fatal("the end of one session moved the other")
	}
	b.Close()
	if err := b.result(t); err != nil {
		t.Fatal(err)
	}
	// One that connects again soon finds the process it left.
	if got := view(t, h).pid(t); got != pid {
		t.Fatalf("the next session runs in %s, not in %s", got, pid)
	}
}

func TestSessionsApart(t *testing.T) {
	h := testHost(t, false)
	a, b := view(t, h), view(t, h)
	if a.pid(t) == b.pid(t) {
		t.Fatal("two sessions share a process")
	}
}

func TestIdleProcessEnds(t *testing.T) {
	set(t, &linger, 50*time.Millisecond)
	h := testHost(t, true)
	v := view(t, h)
	v.pid(t)
	h.mu.Lock()
	w := h.shared
	h.mu.Unlock()
	v.Close()
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the process stays without a session")
	}
}

func TestFailedSessionGetsANewProcess(t *testing.T) {
	h := testHost(t, true)
	a, b := view(t, h), view(t, h)
	pid := a.pid(t)
	b.pid(t)
	a.say(t, "fail")
	if err := a.result(t); err == nil || err.Error() != "no picture here" {
		t.Fatalf("the session ended with %v", err)
	}
	if got := b.pid(t); got != pid {
		t.Fatal("the failure of one session moved the other")
	}
	if view(t, h).pid(t) == pid {
		t.Fatal("the next session runs in the process one failed in")
	}
}

func TestCrashEndsAllAndTheNextStartsAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after time.Duration
		want  string
	}{
		{"an accident", 0, protocol.RemoteDesktopRestarts},
		{"at once", time.Hour, "the encoder crashed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set(t, &restartAfter, tc.after)
			h := testHost(t, true)
			a, b := view(t, h), view(t, h)
			pid := a.pid(t)
			b.pid(t)
			a.say(t, "crash")
			for _, v := range []*viewer{a, b} {
				if err := v.result(t); err == nil || err.Error() != tc.want {
					t.Fatalf("a session ended with %v, want %q", err, tc.want)
				}
			}
			if view(t, h).pid(t) == pid {
				t.Fatal("the process that crashed answers")
			}
		})
	}
}

func TestHangingSessionLeavesTheOthers(t *testing.T) {
	set(t, &stopWait, 100*time.Millisecond)
	h := testHost(t, true)
	a, b := view(t, h), view(t, h)
	pid := a.pid(t)
	b.pid(t)
	h.mu.Lock()
	w := h.shared
	h.mu.Unlock()
	a.say(t, "hang")
	a.Close()
	if err := a.result(t); err != nil {
		t.Fatal(err)
	}
	if got := b.pid(t); got != pid {
		t.Fatal("the hanging session took the other along")
	}
	b.Close()
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the process with the hanging session stays")
	}
}

func TestSlowClientHoldsUpNobody(t *testing.T) {
	h := testHost(t, true)
	slow, other := view(t, h), view(t, h)
	slow.pid(t)
	slow.say(t, "flood") // which nobody reads
	time.Sleep(100 * time.Millisecond)
	other.pid(t)
}
