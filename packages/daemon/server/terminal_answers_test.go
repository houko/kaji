//go:build !js

package server

import (
	"context"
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

// A program that asks its terminal where the cursor is gets one answer, however many apps show the terminal.
func TestTerminalQueriesGetOneAnswer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the asking program is a shell script")
	}
	if err := nsterm.Load(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// Reads end once nothing came for two seconds.
	script := "stty raw -echo min 0 time 20\nprintf '\\033[6n'\ncat > \"$1.part\"\nstty sane\nmv \"$1.part\" \"$1\"\n"
	if err := os.WriteFile(filepath.Join(dir, "ask.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	d, _, ctx := startCheckoutDaemon(t)
	connect := func(ctx context.Context) *client.Client {
		t.Helper()
		cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}
	report := regexp.MustCompile(`\x1b\[\d+;\d+R`)
	for _, c := range []struct {
		name string
		apps int
	}{{"no-app", 0}, {"one-app", 1}, {"two-apps", 2}} {
		t.Run(c.name, func(t *testing.T) {
			owner := connect(ctx)
			info, err := owner.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: dir, Rows: 24, Cols: 80})
			if err != nil {
				t.Fatal(err)
			}
			for range c.apps {
				conn, err := connect(ctx).OpenTerminalConn(ctx, info.ID)
				if err != nil {
					t.Fatal(err)
				}
				term, err := nsterm.New(nsterm.Options{Conn: conn})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = term.Close() }()
			}
			out := filepath.Join(dir, c.name)
			if err := owner.SendTerminalInput(ctx, info.ID, "sh ask.sh "+c.name+"\r"); err != nil {
				t.Fatal(err)
			}
			var got []byte
			for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				if got, err = os.ReadFile(out); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the program did not end")
				}
			}
			if n := len(report.FindAll(got, -1)); n != 1 {
				t.Errorf("the program got %d answers, want 1: %q", n, got)
			}
		})
	}
}
