package server

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hideWorkerWindow keeps a console worker from opening a window.
func hideWorkerWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
