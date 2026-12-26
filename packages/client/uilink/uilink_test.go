//go:build unix

package uilink

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type fakeApp struct{ ran chan Command }

func (fakeApp) Windows() []int { return []int{7, 9} }

func (fakeApp) Screenshot(_ context.Context, window int) ([]byte, error) {
	if window != 7 {
		return nil, errors.New("no such window")
	}
	return []byte("png"), nil
}

func (a fakeApp) Run(_ context.Context, c Command) (Result, error) {
	a.ran <- c
	return Result{Stdout: "out", Stderr: "err", Code: 3}, nil
}

// A socket path has room for about 100 bytes, which t.TempDir can exceed.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kaji-ui-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "ui")
}

func TestRequestsReachTheApp(t *testing.T) {
	dir, app := shortDir(t), fakeApp{make(chan Command, 1)}
	stop, err := Serve(dir, app)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, socket(dir, os.Getpid()): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v (%v)", path, info.Mode().Perm(), want, err)
		}
	}
	cl := Dial(dir, os.Getpid())
	if got, err := cl.Windows(t.Context()); err != nil || !reflect.DeepEqual(got, []int{7, 9}) {
		t.Errorf("windows = %v, %v", got, err)
	}
	if got, err := cl.Screenshot(t.Context(), 7); err != nil || string(got) != "png" {
		t.Errorf("screenshot = %q, %v", got, err)
	}
	if _, err := cl.Screenshot(t.Context(), 8); err == nil || err.Error() != "no such window" {
		t.Errorf("error of the app = %v", err)
	}
	cmd := Command{Window: 7, Op: "type", Flags: []string{"--stdin"}, Stdin: "Grüße"}
	if got, err := cl.Run(t.Context(), cmd); err != nil || got != (Result{"out", "err", 3}) {
		t.Errorf("result = %+v, %v", got, err)
	}
	if got := <-app.ran; !reflect.DeepEqual(got, cmd) {
		t.Errorf("the app got %+v", got)
	}
	stop()
	if _, err := cl.Windows(t.Context()); !errors.Is(err, ErrNoLink) {
		t.Errorf("a stopped app gives %v", err)
	}
}

func TestSocketsOfCrashedAppsAreRemoved(t *testing.T) {
	dir := shortDir(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := socket(dir, 1)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	if _, err := Dial(dir, 1).Windows(t.Context()); !errors.Is(err, ErrNoLink) {
		t.Errorf("a crashed app gives %v", err)
	}
	stop, err := Serve(dir, fakeApp{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the socket of a crashed app is still there: %v", err)
	}
}
