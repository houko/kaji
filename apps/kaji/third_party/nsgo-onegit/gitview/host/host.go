// Package host is the machine the Git view works on: where it runs git,
// git-lfs, gh and glab and reads and writes repository files. The view never
// runs a program or touches a worktree file any other way.
//
// Local runs on this machine. An app whose repositories live elsewhere, such
// as on a server reached over its own protocol, implements Host over that
// protocol: every method takes and returns plain data, honors its context's
// cancellation, and names paths as the target machine does.
package host

import (
	"context"
	"io"
	"io/fs"
	"strconv"
)

// Host runs programs and accesses files on the machine holding the
// repositories. Paths are absolute paths on that machine, in its syntax: a
// Windows host receives paths like C:\src\app or C:/src/app.
//
// Methods may be called from many goroutines at once, never from the UI's.
// File errors for missing paths must satisfy errors.Is(err, fs.ErrNotExist);
// other errors are shown to the user as they are.
type Host interface {
	// OS is the host's operating system as a GOOS value, such as "darwin",
	// "linux" or "windows". It decides path syntax and is called often, so
	// it must answer at once without I/O.
	OS() string

	// Run runs cmd and waits for it to exit, writing its output to
	// cmd.Stdout and cmd.Stderr as it arrives. It returns the program's exit
	// code, or an error when the program could not start, the host could not
	// be reached, or ctx ended; then it stops the program and returns
	// ctx.Err().
	Run(ctx context.Context, cmd Command) (exitCode int, err error)

	// LookPath returns the absolute path of the program name, such as "gh",
	// as Run would find it, or an error wrapping fs.ErrNotExist when the
	// host has no such program.
	LookPath(ctx context.Context, name string) (string, error)

	// ReadFile returns the contents of the file at path, following symbolic
	// links.
	ReadFile(ctx context.Context, path string) ([]byte, error)
	// WriteFile writes data to the file at path, creating it with perm or
	// truncating it. The directory must exist.
	WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error
	// Stat describes the file at path, following symbolic links.
	Stat(ctx context.Context, path string) (FileInfo, error)
	// Lstat describes the file at path without following a symbolic link.
	Lstat(ctx context.Context, path string) (FileInfo, error)
	// Readlink returns the target of the symbolic link at path as stored.
	Readlink(ctx context.Context, path string) (string, error)
	// MkdirAll creates the directory at path and any missing parents with
	// perm; an existing directory is no error.
	MkdirAll(ctx context.Context, path string, perm fs.FileMode) error
	// MkdirTemp creates a new directory in the host's temporary directory,
	// named by pattern with its last "*" replaced by a random string, and
	// returns its path. The view removes it with RemoveAll.
	MkdirTemp(ctx context.Context, pattern string) (string, error)
	// RemoveAll removes path and anything it contains; a missing path is no
	// error.
	RemoveAll(ctx context.Context, path string) error
}

// Command is a program to run on a host.
type Command struct {
	// Name is the program, "git", "git-lfs", "gh" or "glab", looked up as
	// LookPath does, or a path LookPath returned.
	Name string
	Args []string
	// Dir is the working directory, a path on the host; empty uses the
	// host's choice.
	Dir string
	// Env holds "KEY=value" entries added to the host's environment for this
	// command, later entries winning, such as GIT_TERMINAL_PROMPT=0.
	Env []string
	// Stdin is the program's standard input; nil gives it none.
	Stdin []byte
	// Stdout and Stderr receive the program's output as it arrives; nil
	// discards it. Run never writes to one writer from two goroutines at
	// once.
	Stdout, Stderr io.Writer
}

// FileInfo describes a file on a host.
type FileInfo struct {
	// Mode holds the type and permission bits, as fs.FileMode does:
	// fs.ModeDir for a directory, fs.ModeSymlink for a symbolic link and the
	// executable bits on systems that have them.
	Mode fs.FileMode
	Size int64
}

// IsDir reports whether the file is a directory.
func (i FileInfo) IsDir() bool { return i.Mode.IsDir() }

// ExitError is a program that exited with a code other than zero.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string { return "exit status " + strconv.Itoa(e.Code) }

// Run runs cmd on h, or on the local machine when h is nil, and turns a
// non-zero exit code into an *ExitError.
func Run(ctx context.Context, h Host, cmd Command) error {
	code, err := Or(h).Run(ctx, cmd)
	if err == nil && code != 0 {
		err = &ExitError{Code: code}
	}
	return err
}

// Or returns h, or the local machine with the process environment when h
// is nil.
func Or(h Host) Host {
	if h == nil {
		return defaultLocal
	}
	return h
}

var defaultLocal = &Local{}
