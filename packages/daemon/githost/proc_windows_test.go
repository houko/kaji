//go:build windows

package githost

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestStopEndsChildren stops a command that has started another one, as a pull starts a merge.
func TestStopEndsChildren(t *testing.T) {
	const role = "KAJI_GITHOST_TEST_ROLE"
	switch os.Getenv(role) {
	case "child":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "parent":
		// Its own start may be faster than the job object that takes it in.
		time.Sleep(time.Second)
		child := exec.Command(os.Args[0], "-test.run=^TestStopEndsChildren$")
		child.Env = append(os.Environ(), role+"=child")
		if err := child.Start(); err != nil {
			os.Exit(1)
		}
		_, _ = os.Stdout.WriteString(strconv.Itoa(child.Process.Pid) + "\n")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStopEndsChildren$")
	cmd.Env = append(os.Environ(), role+"=parent")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stopWithChildren(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer adoptChildren(cmd)()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(child)
	cancel()
	_ = cmd.Wait()
	if event, err := windows.WaitForSingleObject(child, 20_000); err != nil || event != windows.WAIT_OBJECT_0 {
		t.Fatalf("the child outlived the stopped command: %v, %v", event, err)
	}
}
