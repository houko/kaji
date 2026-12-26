//go:build !js

package server

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
	"time"

	nsterm "github.com/nsgo-dev/nsgo/base/terminal"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Two apps that show a terminal both answer what its program asks; the daemon passes one of the answers on.
func TestTerminalQueryOfTwoAppsGetsOneAnswer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the asking program is a shell script")
	}
	if err := nsterm.Load(); err != nil {
		t.Skipf("libghostty-vt unavailable here: %v", err)
	}
	// The setup of a login shell can take longer than the test waits.
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	// Reads end once nothing came for two seconds.
	script := "stty raw -echo min 0 time 20\nprintf '\\033[6n'\ncat > answer.part\nstty sane\nmv answer.part answer\n"
	if err := os.WriteFile(filepath.Join(dir, "ask.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	d, _, ctx := startCheckoutDaemon(t)
	connect := func() *client.Client {
		t.Helper()
		cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}
	owner := connect()
	info, err := owner.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: dir, Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		conn, err := connect().OpenTerminalConn(ctx, info.ID)
		if err != nil {
			t.Fatal(err)
		}
		term, err := nsterm.New(nsterm.Options{Conn: conn})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = term.Close() }()
	}
	if err := owner.SendTerminalInput(ctx, info.ID, "sh ask.sh\r"); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if got, err = os.ReadFile(filepath.Join(dir, "answer")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the program did not end")
		}
	}
	if !regexp.MustCompile(`^\x1b\[\d+;\d+R$`).Match(got) {
		t.Errorf("the program got %q, want one cursor report", got)
	}
}
