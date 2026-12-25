//go:build unix && !ios && !android

package agentworker

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const detachSupported = true

// detach puts cmd in a session of its own, so signals to the daemon's process group and terminal do not reach it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// killGroup kills the worker pid with the harness processes it started; detach made it the leader of its process group.
func killGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

// workerNice is the priority of agents and of the builds and tests they start: low enough that the other work on the machine goes first when both want the CPU, and without effect while cores are free.
const workerNice = 5

// lowPriority is the command that runs name with workerNice. nice replaces itself with the command, so the worker keeps the PID and its whole process has the priority from the start.
func lowPriority(name string, args []string) *exec.Cmd {
	nice, err := exec.LookPath("nice")
	if err != nil {
		return exec.Command(name, args...)
	}
	return exec.Command(nice, append([]string{"-n", strconv.Itoa(workerNice), name}, args...)...)
}

// lowerSession gives the worker's session the same priority on a Linux that schedules by session (autogroup), where nice only counts within one. Other systems do not have the file.
func lowerSession() {
	_ = os.WriteFile("/proc/self/autogroup", []byte(strconv.Itoa(workerNice)), 0)
}
