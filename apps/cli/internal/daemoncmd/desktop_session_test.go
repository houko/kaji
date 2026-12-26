//go:build unix && !ios && !android

package daemoncmd

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/control"
)

// launchdSessionEnv names the launchd session a process of these tests runs in, and launchdDirEnv the directory the stand-in for launchctl keeps its jobs in.
const (
	launchdSessionEnv = "DESKTOP_TEST_SESSION"
	launchdDirEnv     = "DESKTOP_TEST_LAUNCHD"
)

// runDaemonStartHelper is `kaji daemon start` as a process of its own, which is how launchd runs it.
func runDaemonStartHelper(args []string) int {
	cmd := newDaemonStartCmd()
	cmd.Flags().StringVar(&cmdutil.FlagHome, "home", "", "")
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		return 1
	}
	return 0
}

// runFakeLaunchctl stands in for launchctl on a computer where somebody is logged in, unless nobody is. A job runs at once, in the desktop session, with nothing but the environment its definition has.
func runFakeLaunchctl(args []string) int {
	dir := os.Getenv(launchdDirEnv)
	log, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer log.Close()
	fmt.Fprintln(log, args[0])
	ended := filepath.Join(dir, "ended")
	switch args[0] {
	case "managername":
		fmt.Println(os.Getenv(launchdSessionEnv))
	case "bootstrap":
		if _, err := os.Stat(filepath.Join(dir, "nobody")); err == nil {
			fmt.Println("Bootstrap failed: 125: Domain does not support specified action")
			return 125
		}
		argv, env, err := readJob(args[2])
		if err != nil {
			fmt.Println(err)
			return 1
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = append(env, launchdSessionEnv+"=Aqua")
		_ = cmd.Run()
		if err := os.WriteFile(ended, fmt.Appendf(nil, "\tstate = not running\n\tlast exit code = %d\n", cmd.ProcessState.ExitCode()), 0o600); err != nil {
			return 1
		}
	case "print":
		out, err := os.ReadFile(ended)
		if err != nil {
			return 113
		}
		os.Stdout.Write(out)
	case "bootout":
		return map[bool]int{true: 0, false: 3}[os.Remove(ended) == nil]
	}
	return 0
}

// readJob returns the command and the environment of a launchd job definition.
func readJob(path string) (argv, env []string, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var job struct {
		Dict struct {
			Arguments []string `xml:"array>string"`
			Env       struct {
				Keys   []string `xml:"key"`
				Values []string `xml:"string"`
			} `xml:"dict"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal(b, &job); err != nil {
		return nil, nil, err
	}
	for i, k := range job.Dict.Env.Keys {
		env = append(env, k+"="+job.Dict.Env.Values[i])
	}
	return job.Dict.Arguments, env, nil
}

// A daemon started over SSH on a Mac runs in the desktop session, where its agents can read the login keychain, and nothing stays installed. Without anyone logged in it starts where it is.
func TestDaemonStartOverSSHRunsInTheDesktopSession(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, session string
		nobody        bool
		want          string
		calls         []string
	}{
		{name: "over SSH", session: "Background", want: "Aqua", calls: []string{"managername", "bootstrap", "managername", "print", "bootout"}},
		{name: "over SSH with nobody logged in", session: "Background", nobody: true, want: "Background", calls: []string{"managername", "bootstrap"}},
		{name: "in a terminal of the desktop", session: "Aqua", want: "Aqua", calls: []string{"managername"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, launchd, bin, tmp := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
			if err := os.Symlink(self, filepath.Join(bin, "launchctl")); err != nil {
				t.Fatal(err)
			}
			if c.nobody {
				if err := os.WriteFile(filepath.Join(launchd, "nobody"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
			cmd := exec.Command(self, "daemon", "start", "--home", home, "--listen", "127.0.0.1:0", "--timeout", "20")
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+tmp, "KAJI_HOME=", swapHelperEnv+"=1", launchdDirEnv+"="+launchd, launchdSessionEnv+"="+c.session, "SSH_AUTH_SOCK=/forwarded", "SHOP_NAME=Tea & <Co>")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("start: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), "Started: PID") {
				t.Errorf("said %q", out)
			}
			env, err := os.ReadFile(filepath.Join(home, "started-in"))
			if err != nil {
				t.Fatal(err)
			}
			socket := "/forwarded"
			if c.want != c.session {
				socket = ""
			}
			if want := c.want + "|" + socket + "|Tea & <Co>"; string(env) != want {
				t.Errorf("the daemon runs in %q, want %q", env, want)
			}
			calls, _ := os.ReadFile(filepath.Join(launchd, "calls"))
			if got := strings.Fields(string(calls)); strings.Join(got, " ") != strings.Join(c.calls, " ") {
				t.Errorf("launchctl was asked %v, want %v", got, c.calls)
			}
			if left, _ := filepath.Glob(filepath.Join(tmp, "kaji-start-*")); len(left) > 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}
