//go:build !js && !ios && !android

// Package localbuild manages opt-in builds beside the installed app. The CLI's isolated trial homes never become desktop homes.
package localbuild

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

type Manager struct {
	devrelease.Store
	home   string
	daemon devrelease.Store
}
type Target struct{ ID, Revision, Repo, Component string }
type Selection struct {
	Current, Previous Target
	Base, BaseHash    string
}

func Open(home string) (Manager, error) {
	dir, err := config.ResolveHomeDir(home)
	if err != nil {
		return Manager{}, err
	}
	return Manager{
		Store:  devrelease.Store{Desktop: true, Root: filepath.Join(dir, "desktop-builds")},
		home:   dir,
		daemon: devrelease.Store{Root: filepath.Join(dir, "daemon-builds")},
	}, nil
}

func (m Manager) path() string { return filepath.Join(m.Root, "selected.json") }

func (m Manager) Load() (Selection, error) {
	var sel Selection
	data, err := os.ReadFile(m.path())
	if errors.Is(err, os.ErrNotExist) {
		return sel, nil
	}
	if err != nil {
		return sel, err
	}
	err = json.Unmarshal(data, &sel)
	return sel, err
}

func Inspect(ctx context.Context, dir string) (Target, error) {
	repo, rev, err := devrelease.Resolve(ctx, dir, "HEAD")
	if err != nil {
		return Target{}, err
	}
	if err = exec.CommandContext(ctx, "git", "-C", repo, "cat-file", "-e", rev+":apps/kaji/internal/localbuild/desktop.go").Run(); err != nil {
		return Target{}, errors.New("select a Kaji checkout with desktop update support")
	}
	return Target{Repo: repo, Revision: rev}, nil
}

func (m Manager) Build(ctx context.Context, t Target) (Target, error) {
	if err := os.MkdirAll(m.Root, 0700); err != nil {
		return Target{}, err
	}
	id, err := m.Pack(ctx, t.Repo, t.Revision)
	if err != nil {
		return Target{}, err
	}
	if err = m.Probe(ctx, id); err != nil {
		return Target{}, err
	}
	t.ID = id
	t.Component = devrelease.ComponentFull
	return t, nil
}

// BuildDaemon builds and probes only kaji-cli into <home>/daemon-builds without rebuilding the desktop UI.
func (m Manager) BuildDaemon(ctx context.Context, t Target) (Target, error) {
	if err := os.MkdirAll(m.daemon.Root, 0700); err != nil {
		return Target{}, err
	}
	id, err := m.daemon.PackDaemon(ctx, t.Repo, t.Revision)
	if err != nil {
		return Target{}, err
	}
	if err = m.daemon.ProbeDaemon(ctx, id); err != nil {
		return Target{}, err
	}
	t.ID = id
	t.Component = devrelease.ComponentServer
	return t, nil
}

// DaemonTarget verifies a built backend target and returns its DaemonTarget metadata for selection and hot-swap.
func (m Manager) DaemonTarget(t Target) (devrelease.DaemonTarget, error) {
	if t.ID == "" {
		return devrelease.DaemonTarget{}, errors.New("missing backend build id")
	}
	manifest, err := m.daemon.VerifyDaemon(t.ID)
	if err != nil {
		return devrelease.DaemonTarget{}, err
	}
	if t.Revision != "" && manifest.Revision != t.Revision {
		return devrelease.DaemonTarget{}, errors.New("unexpected backend revision")
	}
	return devrelease.DaemonTarget{
		ID:       t.ID,
		Binary:   devrelease.Binary(m.daemon.Release(t.ID), "kaji-cli"),
		SHA256:   manifest.Server,
		Revision: manifest.Revision,
		Version:  devrelease.Version(manifest),
		Repo:     t.Repo,
		Protocol: manifest.Protocol,
	}, nil
}

func (m Manager) LoadDaemonSelection() (devrelease.DaemonSelection, error) {
	return devrelease.LoadDaemonSelection(m.home)
}

func (m Manager) SaveDaemonSelection(sel devrelease.DaemonSelection) error {
	return devrelease.SaveDaemonSelection(m.home, sel)
}

func (m Manager) SelectDaemon(dt devrelease.DaemonTarget) (devrelease.DaemonSelection, error) {
	return devrelease.SelectDaemon(m.home, dt)
}

func (m Manager) check(sel Selection, t Target) (string, error) {
	if t.ID == "" {
		sum, err := devrelease.Digest(sel.Base)
		if err != nil {
			return "", err
		}
		if sum != sel.BaseHash {
			return "", errors.New("original application changed")
		}
		return sel.Base, nil
	}
	manifest, err := m.Verify(t.ID)
	if err != nil {
		return "", err
	}
	if manifest.Revision != t.Revision {
		return "", errors.New("unexpected desktop revision")
	}
	return devrelease.Binary(m.Release(t.ID), "kaji"), nil
}

func (m Manager) next(sel Selection, t Target, exe string) (Selection, error) {
	if sel.Current.ID == t.ID {
		return sel, nil
	}
	if sel.Current.ID == "" {
		sum, err := devrelease.Digest(exe)
		if err != nil {
			return sel, err
		}
		sel.Base, sel.BaseHash = exe, sum
	}
	sel.Previous, sel.Current = sel.Current, t
	return sel, nil
}

type Switch struct {
	before, after Selection
	executable    string
}

func (m Manager) Prepare(sel Selection, t Target) (Switch, error) {
	exe, err := os.Executable()
	if err != nil {
		return Switch{}, err
	}
	path, err := m.check(sel, t)
	if err != nil {
		return Switch{}, err
	}
	next, err := m.next(sel, t, exe)
	if err != nil {
		return Switch{}, err
	}
	return Switch{sel, next, path}, nil
}

// Start is called only while the local daemon holds its restart gate. The child waits for the old process to release its window and daemon.
func (m Manager) Start(plan Switch, server, session string) error {
	lock, err := m.PublicationLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	sel, err := m.Load()
	if err != nil {
		return err
	}
	if sel != plan.before {
		return errors.New("another window changed the selected version")
	}
	if err = devrelease.WriteJSON(m.path(), plan.after); err != nil {
		return err
	}
	cmd := exec.Command(plan.executable)
	cmd.Env = append(os.Environ(), "KAJI_RESTART_PARENT="+strconv.Itoa(os.Getpid()), "KAJI_RESTART_SERVER="+server, "KAJI_RESTART_SESSION="+session)
	if err = cmd.Start(); err != nil {
		return errors.Join(err, devrelease.WriteJSON(m.path(), sel))
	}
	_ = cmd.Process.Release()
	return nil
}

// Forward honors a verified selection on later launches through the original executable. Invalid selections fall back to the installed app.
func Forward() bool {
	if os.Getenv("KAJI_DAEMON_URL") != "" || os.Getenv("KAJI_DISABLE_LOCAL_UPDATE") == "1" {
		return false
	}
	if pid, err := strconv.Atoi(os.Getenv("KAJI_RESTART_PARENT")); err == nil && pid > 0 {
		_ = os.Unsetenv("KAJI_RESTART_PARENT")
		deadline := time.Now().Add(time.Minute)
		wait := 10 * time.Millisecond
		for control.ProcessAlive(pid) {
			if time.Now().After(deadline) {
				return true
			}
			time.Sleep(wait)
			if wait < 100*time.Millisecond {
				wait = min(wait*2, 100*time.Millisecond)
			}
		}
	}
	m, err := Open("")
	if err != nil {
		return false
	}
	sel, err := m.Load()
	if err != nil || sel.Current.ID == "" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	here, err := os.Stat(exe)
	if err != nil {
		return false
	}
	// Fast path: if this process is already the selected local build, skip re-hashing both binaries.
	if isValidReleaseID(sel.Current.ID) {
		expected := devrelease.Binary(m.Release(sel.Current.ID), "kaji")
		if there, err := os.Stat(expected); err == nil && os.SameFile(here, there) {
			_ = os.Unsetenv("KAJI_CLI_PATH")
			return false
		}
	}
	path, err := m.check(sel, sel.Current)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return false
	}
	there, err := os.Stat(path)
	if err != nil {
		return false
	}
	if os.SameFile(here, there) {
		_ = os.Unsetenv("KAJI_CLI_PATH")
		return false
	}
	cmd := exec.Command(path, os.Args[1:]...)
	if err = cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return false
	}
	_ = cmd.Process.Release()
	return true
}

func isValidReleaseID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
