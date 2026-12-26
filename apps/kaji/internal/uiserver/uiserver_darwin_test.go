//go:build darwin && !ios

package uiserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

func TestCommandLineStaysKajiUI(t *testing.T) {
	got, err := commandLine(uilink.Command{Window: 42, Op: "click", Flags: []string{"--count=2"}, Args: []string{"--help", "5"}}, 7)
	if want := []string{"ui", "click", "--count=2", "--pid=7", "--window=42", "--", "--help", "5"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("command line = %q, %v", got, err)
	}
	for _, c := range []uilink.Command{{Op: "daemon"}, {Op: "screenshot"}, {Op: ""}, {Op: "key", Flags: []string{"stop"}}, {Op: "key", Flags: []string{"--"}}} {
		if got, err := commandLine(c, 7); err == nil {
			t.Errorf("%+v became %q", c, got)
		}
	}
}

func TestRunUsesTheCommandOfTheApp(t *testing.T) {
	cli := filepath.Join(t.TempDir(), "kaji-cli")
	script := "#!/bin/sh\necho \"$KAJI_UI_DIRECT $KAJI_NO_FORWARD $*\"\ncat\necho no >&2\nexit 4\n"
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	s, allowed := newServer(), false
	s.cli = func() string { return cli }
	s.allowed = func(context.Context, *core.Scope) (bool, error) { return allowed, nil }
	c := uilink.Command{Window: 42, Op: "type", Flags: []string{"--stdin"}, Stdin: "text\n"}
	if _, err := s.Run(t.Context(), c); !errors.Is(err, errNoWindow) {
		t.Errorf("a window of another app gives %v", err)
	}
	remove := s.add(42, new(core.Scope))
	if _, err := s.Run(t.Context(), c); !errors.Is(err, errNotGiven) {
		t.Errorf("without the permission: %v", err)
	}
	allowed = true
	res, err := s.Run(t.Context(), c)
	if err != nil || res.Code != 4 || res.Stderr != "no\n" || !strings.HasPrefix(res.Stdout, "1 1 ui type --stdin --pid=") || !strings.HasSuffix(res.Stdout, "\ntext\n") {
		t.Errorf("result = %+v, %v", res, err)
	}
	if got := s.Windows(); !reflect.DeepEqual(got, []int{42}) {
		t.Errorf("windows = %v", got)
	}
	remove()
	if got := s.Windows(); len(got) != 0 {
		t.Errorf("a closed window is still offered: %v", got)
	}
}

func TestTheUserIsAskedOnceInAWhile(t *testing.T) {
	s := newServer()
	if !s.ask() || s.ask() {
		t.Error("expected to ask the first time only")
	}
	s.asked = time.Now().Add(-askAgain)
	if !s.ask() {
		t.Error("expected to ask again later")
	}
}
