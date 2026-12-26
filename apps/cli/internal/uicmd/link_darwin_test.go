//go:build darwin && !ios

package uicmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client/uilink"
)

type fakeApp struct {
	got    uilink.Command
	result uilink.Result
}

func (*fakeApp) Windows() []int { return []int{21} }
func (*fakeApp) Screenshot(context.Context, int) ([]byte, error) {
	return []byte("png"), nil
}
func (a *fakeApp) Run(_ context.Context, c uilink.Command) (uilink.Result, error) {
	a.got = c
	return a.result, nil
}

func TestTheAppDoesWhatThisProgramMayNot(t *testing.T) {
	// A socket path has room for about 100 bytes, which t.TempDir can exceed.
	tmp, err := os.MkdirTemp("/tmp", "kaji-ui-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	dir, before := filepath.Join(tmp, "ui"), linkDir
	linkDir = func() (string, error) { return dir, nil }
	defer func() { linkDir = before }()

	w := window{PID: os.Getpid(), Window: 21}
	if err := handOver(w, "key", []string{"cmd+k"}, options{}); !errors.Is(err, errOldApp) {
		t.Errorf("an app without the link gives %v", err)
	}
	app := &fakeApp{}
	stop, err := uilink.Serve(dir, app)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if got := appWindows([]int{os.Getpid(), 1}); !reflect.DeepEqual(got, map[int][]int{os.Getpid(): {21}}) {
		t.Errorf("windows = %v", got)
	}
	if got, err := appPicture(t.Context(), w); err != nil || string(got) != "png" {
		t.Errorf("picture = %q, %v", got, err)
	}
	if err := handOver(w, "type", []string{"secret"}, options{flags: []string{"--id=field"}}); err != nil {
		t.Error(err)
	}
	if want := (uilink.Command{Window: 21, Op: "type", Flags: []string{"--id=field", "--stdin"}, Stdin: "secret"}); !reflect.DeepEqual(app.got, want) {
		t.Errorf("the app got %+v", app.got)
	}
	app.result = uilink.Result{Stderr: "control is disabled\n", Code: 1}
	if err := handOver(w, "click", nil, options{}); err == nil || err.Error() != "control is disabled" {
		t.Errorf("a failed command gives %v", err)
	}
	t.Setenv(uilink.DirectEnv, "1")
	if err := handOver(w, "click", nil, options{}); !errors.Is(err, errUntrusted) {
		t.Errorf("a command of the app asks the app again: %v", err)
	}
}

func TestPassedFlags(t *testing.T) {
	root := Command()
	root.PersistentFlags().Bool("json", false, "")
	cmd, args, err := root.Find(strings.Fields("click --json --name Settings --count 2 --pid 5 --window 6"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	if got, want := passedFlags(cmd), []string{"--count=2", "--json=true", "--name=Settings"}; !reflect.DeepEqual(got, want) {
		t.Errorf("flags = %q", got)
	}
}

func TestAScreenshotReplacesNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	if err := writeNew(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(path, []byte("two")); !errors.Is(err, os.ErrExist) {
		t.Errorf("a second screenshot gives %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "one" {
		t.Errorf("file = %q", data)
	}
}
