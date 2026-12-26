//go:build windows

package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

type conptyRW struct {
	mu      sync.Mutex
	closed  bool
	hpc     windows.Handle
	inPipe  *os.File // write to child's stdin
	outPipe *os.File // read from child's stdout
}

func (c *conptyRW) Read(p []byte) (int, error)  { return c.outPipe.Read(p) }
func (c *conptyRW) Write(p []byte) (int, error) { return c.inPipe.Write(p) }

func (c *conptyRW) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	if c.hpc != 0 {
		windows.ClosePseudoConsole(c.hpc)
		c.hpc = 0
	}
	_ = c.inPipe.Close()
	_ = c.outPipe.Close()
	return nil
}

// resolveDefaultShell returns "": Windows shells get no shell integration, so the default is chosen in startPTY.
func resolveDefaultShell() string { return "" }

func startPTY(shell string, args []string, cwd string, env []string, rows, cols int) (*ptyProcess, error) {
	if shell == "" {
		if p, err := exec.LookPath("pwsh.exe"); err == nil {
			shell = p
		} else if p, err := exec.LookPath("powershell.exe"); err == nil {
			shell = p
		} else if comspec := os.Getenv("COMSPEC"); comspec != "" {
			shell = comspec
		} else {
			shell = "cmd.exe"
		}
	}
	if resolved, err := exec.LookPath(shell); err == nil {
		shell = resolved
	}

	var ptyIn, ptyOut windows.Handle
	var pipeIn, pipeOut windows.Handle
	if err := windows.CreatePipe(&ptyIn, &pipeIn, nil, 0); err != nil {
		return nil, fmt.Errorf("create conpty input pipe: %w", err)
	}
	if err := windows.CreatePipe(&pipeOut, &ptyOut, nil, 0); err != nil {
		_ = windows.CloseHandle(ptyIn)
		_ = windows.CloseHandle(pipeIn)
		return nil, fmt.Errorf("create conpty output pipe: %w", err)
	}

	coord := windows.Coord{
		X: int16(max(cols, 80)),
		Y: int16(max(rows, 24)),
	}
	var hpc windows.Handle
	if err := windows.CreatePseudoConsole(coord, ptyIn, ptyOut, 0, &hpc); err != nil {
		_ = windows.CloseHandle(ptyIn)
		_ = windows.CloseHandle(pipeIn)
		_ = windows.CloseHandle(pipeOut)
		_ = windows.CloseHandle(ptyOut)
		return nil, fmt.Errorf("CreatePseudoConsole: %w", err)
	}
	// Close the child-side ends in our process once handed to ConPTY.
	_ = windows.CloseHandle(ptyIn)
	_ = windows.CloseHandle(ptyOut)

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		_ = windows.CloseHandle(pipeIn)
		_ = windows.CloseHandle(pipeOut)
		return nil, fmt.Errorf("NewProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete()

	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	procUpdateAttr := kernel32.NewProc("UpdateProcThreadAttribute")
	r1, _, callErr := procUpdateAttr.Call(
		uintptr(unsafe.Pointer(attrList.List())),
		0,
		uintptr(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE),
		uintptr(hpc),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if r1 == 0 {
		windows.ClosePseudoConsole(hpc)
		_ = windows.CloseHandle(pipeIn)
		_ = windows.CloseHandle(pipeOut)
		return nil, fmt.Errorf("UpdateProcThreadAttribute: %w", callErr)
	}

	cmdLine := buildWindowsCmdLine(shell, args)
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		_ = windows.CloseHandle(pipeIn)
		_ = windows.CloseHandle(pipeOut)
		return nil, err
	}
	var dirPtr *uint16
	if strings.TrimSpace(cwd) != "" {
		dirPtr, err = windows.UTF16PtrFromString(cwd)
		if err != nil {
			windows.ClosePseudoConsole(hpc)
			_ = windows.CloseHandle(pipeIn)
			_ = windows.CloseHandle(pipeOut)
			return nil, err
		}
	}

	mergedEnv := append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	mergedEnv = append(mergedEnv, env...)
	envBlock := createWindowsEnvBlock(mergedEnv)

	siEx := &windows.StartupInfoEx{
		StartupInfo: windows.StartupInfo{
			Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{})),
		},
		ProcThreadAttributeList: attrList.List(),
	}
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := windows.CreateProcess(
		nil,
		cmdLinePtr,
		nil,
		nil,
		false,
		flags,
		&envBlock[0],
		dirPtr,
		&siEx.StartupInfo,
		&pi,
	); err != nil {
		windows.ClosePseudoConsole(hpc)
		_ = windows.CloseHandle(pipeIn)
		_ = windows.CloseHandle(pipeOut)
		return nil, fmt.Errorf("CreateProcess (ConPTY): %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)

	rw := &conptyRW{
		hpc:     hpc,
		inPipe:  os.NewFile(uintptr(pipeIn), "conpty-in"),
		outPipe: os.NewFile(uintptr(pipeOut), "conpty-out"),
	}

	var procMu sync.Mutex
	procHandle := pi.Process
	closeProc := func() {
		procMu.Lock()
		defer procMu.Unlock()
		if procHandle != 0 {
			_ = windows.CloseHandle(procHandle)
			procHandle = 0
		}
	}

	return &ptyProcess{
		Shell: shell,
		RW:    queueInput(rw),
		PID:   int(pi.ProcessId),
		Resize: func(r, c int) error {
			if r <= 0 || c <= 0 {
				return nil
			}
			rw.mu.Lock()
			defer rw.mu.Unlock()
			if rw.closed || rw.hpc == 0 {
				return nil
			}
			return windows.ResizePseudoConsole(rw.hpc, windows.Coord{X: int16(c), Y: int16(r)})
		},
		Wait: func() int {
			procMu.Lock()
			h := procHandle
			procMu.Unlock()
			if h == 0 {
				return 0
			}
			_, _ = windows.WaitForSingleObject(h, windows.INFINITE)
			var code uint32
			_ = windows.GetExitCodeProcess(h, &code)
			closeProc()
			return int(code)
		},
		Kill: func() error {
			procMu.Lock()
			h := procHandle
			procMu.Unlock()
			if h != 0 {
				_ = windows.TerminateProcess(h, 1)
			}
			return rw.Close()
		},
	}, nil
}

func buildWindowsCmdLine(shell string, args []string) string {
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, syscall.EscapeArg(shell))
	for _, a := range args {
		parts = append(parts, syscall.EscapeArg(a))
	}
	return strings.Join(parts, " ")
}

func createWindowsEnvBlock(env []string) []uint16 {
	var out []uint16
	for _, kv := range env {
		if kv == "" {
			continue
		}
		out = append(out, utf16.Encode([]rune(kv))...)
		out = append(out, 0)
	}
	if len(out) == 0 {
		out = append(out, 0)
	}
	out = append(out, 0)
	return out
}
