//go:build windows

package githost

import (
	"os/exec"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

// jobs holds the job object of each running command, by its *exec.Cmd.
var jobs sync.Map

// stopWithChildren makes the end of cmd's context end git and what it started, such as the merge of a pull, its ssh or a hook. Windows can ask only programs on its own console to stop, so git does not get to remove its lock. No console window appears.
func stopWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Cancel = func() error {
		killChildren(cmd)
		return cmd.Process.Kill()
	}
}

// adoptChildren puts cmd, which has just started, in a job object that whatever it starts from then on belongs to as well. release forgets the job and leaves its processes alone: one that a hook means to keep running outlives a command that was not stopped.
func adoptChildren(cmd *exec.Cmd) (release func()) {
	none := func() {}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return none
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		_ = windows.CloseHandle(process)
	}
	if err != nil {
		_ = windows.CloseHandle(job)
		return none
	}
	jobs.Store(cmd, job)
	return func() {
		jobs.Delete(cmd)
		_ = windows.CloseHandle(job)
	}
}

// killChildren ends what is left of a cmd that adoptChildren took in, so it writes nothing more.
func killChildren(cmd *exec.Cmd) {
	if job, ok := jobs.Load(cmd); ok {
		_ = windows.TerminateJobObject(job.(windows.Handle), 1)
	}
}
