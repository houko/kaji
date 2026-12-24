package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Local is this machine. Programs run hidden, without a console window on
// Windows.
type Local struct {
	// Env is the environment every program starts from, such as a login
	// shell's. Nil uses the process environment without its GIT_* variables,
	// which a launcher or development shell may set to describe another
	// repository.
	Env []string
	// FallbackDirs are searched for programs after Env's PATH; nil searches
	// where Homebrew installs them, as apps opened from the Finder get a
	// PATH without it.
	FallbackDirs []string
}

var defaultFallbackDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

// OS returns runtime.GOOS.
func (l *Local) OS() string { return runtime.GOOS }

// Run runs cmd with Env, as LookPath finds its program.
func (l *Local) Run(ctx context.Context, c Command) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	name := c.Name
	if p, err := l.LookPath(ctx, name); err == nil {
		name = p
	}
	cmd := exec.CommandContext(ctx, name, c.Args...)
	hideConsole(cmd)
	cmd.Dir = c.Dir
	cmd.Env = append(l.environ(), c.Env...)
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	cmd.Stdout, cmd.Stderr = c.Stdout, c.Stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.Exited() {
		return exit.ExitCode(), nil
	}
	return -1, err
}

// LookPath finds name on Env's PATH, then in FallbackDirs.
func (l *Local) LookPath(_ context.Context, name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("no program named: %w", fs.ErrNotExist)
	}
	if strings.ContainsAny(name, `/\`) {
		return exec.LookPath(name)
	}
	fallback := l.FallbackDirs
	if fallback == nil {
		fallback = defaultFallbackDirs
	}
	for _, dir := range append(l.pathDirs(), fallback...) {
		if dir == "" {
			continue
		}
		if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found: %w", name, fs.ErrNotExist)
}

// environ returns Env, or the process environment without GIT_* variables.
func (l *Local) environ() []string {
	if l.Env != nil {
		return slices.Clone(l.Env)
	}
	var env []string
	for _, entry := range os.Environ() {
		if k, _, _ := strings.Cut(entry, "="); !strings.HasPrefix(strings.ToUpper(k), "GIT_") {
			env = append(env, entry)
		}
	}
	return env
}

// pathDirs lists the directories of Env's PATH, or the process's.
func (l *Local) pathDirs() []string {
	if l.Env == nil {
		return filepath.SplitList(os.Getenv("PATH"))
	}
	var dirs []string
	for _, entry := range l.Env {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, "PATH") {
			dirs = filepath.SplitList(v)
		}
	}
	return dirs
}

func (l *Local) ReadFile(_ context.Context, path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (l *Local) WriteFile(_ context.Context, path string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(path, data, perm)
}

func (l *Local) Stat(_ context.Context, path string) (FileInfo, error) {
	return fileInfo(os.Stat(path))
}

func (l *Local) Lstat(_ context.Context, path string) (FileInfo, error) {
	return fileInfo(os.Lstat(path))
}

func fileInfo(info fs.FileInfo, err error) (FileInfo, error) {
	if err != nil {
		return FileInfo{}, err
	}
	return FileInfo{Mode: info.Mode(), Size: info.Size()}, nil
}

func (l *Local) Readlink(_ context.Context, path string) (string, error) {
	return os.Readlink(path)
}

func (l *Local) MkdirAll(_ context.Context, path string, perm fs.FileMode) error {
	return os.MkdirAll(path, perm)
}

func (l *Local) MkdirTemp(_ context.Context, pattern string) (string, error) {
	return os.MkdirTemp("", pattern)
}

func (l *Local) RemoveAll(_ context.Context, path string) error {
	return os.RemoveAll(path)
}
