//go:build !js

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrDaemonRunning reports that another live daemon already holds the home directory's instance lock.
var ErrDaemonRunning = errors.New("another kaji daemon is already running for this home directory")

// DaemonRunningError carries the PID record published by the daemon that holds the lock, when readable.
type DaemonRunningError struct {
	HomeDir string
	Record  *PIDRecord
}

func (e *DaemonRunningError) Error() string {
	if e.Record != nil && e.Record.PID > 0 {
		return fmt.Sprintf("%s (pid %d, listening on %s, home %s)", ErrDaemonRunning, e.Record.PID, e.Record.ListenAddr, e.HomeDir)
	}
	return fmt.Sprintf("%s (home %s)", ErrDaemonRunning, e.HomeDir)
}

func (e *DaemonRunningError) Unwrap() error { return ErrDaemonRunning }

// InstanceLock is an exclusive OS-level lock on $KAJI_HOME/kaji.lock. The kernel releases it when the process exits, so a crashed daemon never leaves a stale lock behind.
type InstanceLock struct {
	file *os.File
}

func (m *Manager) lockPath() string { return filepath.Join(m.homeDir, "kaji.lock") }

// AcquireLock takes the single-instance lock for this home directory. It fails with a *DaemonRunningError when another process holds it.
func (m *Manager) AcquireLock() (*InstanceLock, error) {
	f, err := os.OpenFile(m.lockPath(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open instance lock: %w", err)
	}
	locked, err := tryLockFile(f)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", m.lockPath(), err)
	}
	if !locked {
		_ = f.Close()
		runErr := &DaemonRunningError{HomeDir: m.homeDir}
		if rec, rerr := m.ReadPID(); rerr == nil {
			runErr.Record = &rec
		}
		return nil, runErr
	}
	return &InstanceLock{file: f}, nil
}

// LockFile takes an exclusive lock on the file at path, which it creates, and waits up to wait for whoever has it.
func LockFile(path string, wait time.Duration) (*InstanceLock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(20 * time.Millisecond) {
		locked, err := tryLockFile(f)
		if locked {
			return &InstanceLock{file: f}, nil
		}
		if err == nil && time.Now().After(deadline) {
			err = errors.New("another process holds the lock")
		}
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
	}
}

// LockHeld reports whether some process currently holds this home directory's instance lock.
func (m *Manager) LockHeld() bool {
	f, err := os.OpenFile(m.lockPath(), os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	locked, err := tryLockFile(f)
	if err != nil {
		return false
	}
	if locked {
		_ = unlockFile(f)
		return false
	}
	return true
}

// Release drops the lock. It is safe to call on a nil or already released lock.
func (l *InstanceLock) Release() {
	if l == nil || l.file == nil {
		return
	}
	_ = unlockFile(l.file)
	_ = l.file.Close()
	l.file = nil
}

// RunningDaemon reports the PID record of a live daemon holding homeDir's instance lock, without creating any files.
func RunningDaemon(homeDir string) (PIDRecord, bool) {
	m := &Manager{homeDir: homeDir}
	if !m.LockHeld() {
		return PIDRecord{}, false
	}
	rec, err := m.ReadPID()
	if err != nil {
		return PIDRecord{}, false
	}
	return rec, true
}
