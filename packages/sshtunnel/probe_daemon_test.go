//go:build unix && !ios && !android

package sshtunnel

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// writeProgram writes the shell script content to dir/name.
func writeProgram(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// homeKaji is a kaji of version whose daemon runs in the home that has a file named running.
func homeKaji(version string) string {
	return fmt.Sprintf(`cat >/dev/null
case "$1 $2" in
  "version --json") echo '{"version":"%[1]s"}' ;;
  "daemon status")
    if [ -e "$KAJI_HOME/running" ] && [ -z "$KAJI_HOST" ]; then echo '{"process":{"running":true,"healthy":true},"rpc":{"version":"%[1]s"}}'
    else echo '{"process":{"running":false}}'; fi ;;
esac
`, version)
}

func setupProbe(t *testing.T) string {
	home, _ := setupFakeSSH(t)
	t.Setenv("KAJI_HOST", "somewhere:1")
	// Neither the shell nor the services nor an installed kaji of the computer that runs the test take part.
	t.Setenv("SHELL", writeProgram(t, t.TempDir(), "shell", "echo 'Welcome!'\n"))
	path := slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, "kaji"))
		return err == nil
	})
	path = append([]string{filepath.Dir(writeProgram(t, t.TempDir(), "systemctl", "exit 1\n"))}, path...)
	t.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
	return home
}

func running(t *testing.T, home string) string {
	t.Helper()
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "running"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestProbeDaemonFindsKajiWhereverItRuns(t *testing.T) {
	expect := func(t *testing.T, version, home string, daemon bool) {
		t.Helper()
		got, err := ProbeDaemon(t.Context(), Target{Host: "box"})
		if err != nil {
			t.Fatal(err)
		}
		if got.Platform != (Platform{runtime.GOOS, runtime.GOARCH}) || got.Installed != (version != "") || got.Version != version || got.Home != home || got.DaemonRunning != daemon {
			t.Fatalf("got %+v, want version %q in %q, daemon %v", got, version, home, daemon)
		}
	}
	t.Run("nothing", func(t *testing.T) {
		setupProbe(t)
		expect(t, "", "", false)
	})
	t.Run("installed over SSH", func(t *testing.T) {
		home := setupProbe(t)
		writeProgram(t, filepath.Join(home, ".kaji", "bin"), "kaji", homeKaji("1"))
		expect(t, "1", filepath.Join(home, ".kaji"), false)
		running(t, filepath.Join(home, ".kaji"))
		expect(t, "1", filepath.Join(home, ".kaji"), true)
	})
	t.Run("in ~/.local/bin", func(t *testing.T) {
		home := setupProbe(t)
		writeProgram(t, filepath.Join(home, ".local", "bin"), "kaji", homeKaji("2"))
		expect(t, "2", running(t, filepath.Join(home, ".kaji")), true)
	})
	t.Run("on the PATH of the login shell, with its home", func(t *testing.T) {
		home := setupProbe(t)
		tools, own := filepath.Join(home, "my tools"), running(t, filepath.Join(home, "my home"))
		writeProgram(t, tools, "kaji", homeKaji("3"))
		t.Setenv("SHELL", writeProgram(t, t.TempDir(), "shell", fmt.Sprintf("echo Welcome!\nPATH='%s':$PATH KAJI_HOME='%s' exec /bin/sh -c \"$2\"\n", tools, own)))
		expect(t, "3", own, true)
	})
	t.Run("a service", func(t *testing.T) {
		home := setupProbe(t)
		own := running(t, filepath.Join(home, "dog food", "home"))
		// What is installed over SSH does not run, so it is not the one that gets the build.
		writeProgram(t, filepath.Join(home, ".kaji", "bin"), "kaji", homeKaji("1"))
		program := writeProgram(t, filepath.Join(home, "dog food"), "kaji-latest", homeKaji("4"))
		fakeService(t, home, program, "daemon", "run", "--home", own, "--service-managed")
		expect(t, "4", own, true)
	})
}

// fakeService makes the daemon's service run with args.
func fakeService(t *testing.T, home string, args ...string) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		dir := filepath.Join(home, "Library", "LaunchAgents")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		list := ""
		for _, a := range args {
			list += "<string>" + a + "</string>"
		}
		plist := `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>ProgramArguments</key><array>` + list + `</array></dict></plist>`
		if err := os.WriteFile(filepath.Join(dir, "dev.yldm.kaji.daemon.plist"), []byte(plist), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	// The process has the arguments of the service; it does nothing but wait.
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	wait := exec.Command("/bin/sh", append([]string{"-c", sleep + " 60; :"}, args...)...)
	wait.Args = append(args[:1:1], append([]string{"-c", sleep + " 60; :"}, args[1:]...)...)
	if err := wait.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wait.Process.Kill(); _ = wait.Wait() })
	t.Setenv("PATH", filepath.Dir(writeProgram(t, t.TempDir(), "systemctl", fmt.Sprintf("echo MainPID=%d\n", wait.Process.Pid)))+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestProbeDaemonFailsWithoutAnAnswer(t *testing.T) {
	setupProbe(t)
	var be *BootstrapError
	if _, err := ProbeDaemon(t.Context(), Target{Host: "locked-box"}); !errors.As(err, &be) || be.Code != ErrAuthFailed {
		t.Fatalf("error %v", err)
	}
	if _, err := parseDaemonProbe("Welcome!\n"); err == nil {
		t.Fatal("a host without an answer was accepted")
	}
}

func TestRunDeliveredUsesTheHomeOfTheDaemon(t *testing.T) {
	_, kaji := setupFakeSSH(t)
	if err := os.WriteFile(kaji, []byte("#!/bin/sh\necho \"$*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin, err := LocalCLI(kaji, "1")
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(t.TempDir(), "own home")
	if out, err := RunDelivered(t.Context(), Target{Host: "box"}, *bin, own, "1-abc", nil, "apply"); err != nil || out != "--home "+own+" apply\n" {
		t.Fatalf("%q, %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(own, "daemon-builds", "versions", "1-abc", "kaji-cli")); err != nil {
		t.Fatal(err)
	}
}
