//go:build !js && !ios && !android

package localdaemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/service"
)

const (
	// slowAnswer is how long a daemon whose process exists may take to answer: on a computer full of building sessions a healthy one needs longer than control.Find gives it.
	slowAnswer = 10 * time.Second
	// serviceStart is how long the app waits for the daemon of a service that is starting, as at login, before it runs one of its own.
	serviceStart = 15 * time.Second
)

// serviceRunning asks launchd or systemd whether the service's process is up; tests replace it.
var serviceRunning = func() bool { return service.GetStatus().Running }

// HasOwnHome reports whether $KAJI_HOME or $PASEO_HOME gives the app a Kaji home of its own, as the bundle of an app variant such as Kaji Studio does.
func HasOwnHome() bool {
	return strings.TrimSpace(os.Getenv("KAJI_HOME")) != "" || strings.TrimSpace(os.Getenv("PASEO_HOME")) != ""
}

// PublishShown tells the CLI, which finds a running app by its environment (kaji --app), which home's daemon this app shows.
func PublishShown(h *Handle) {
	own, err := config.ResolveHomeDir("")
	if err != nil {
		return
	}
	shown := ""
	if h.Foreign() {
		shown = h.Home()
	}
	if err := service.PublishShownHome(own, os.Getpid(), shown); err != nil {
		slog.Warn("kaji --app does not find the daemon this app shows", "err", err)
	}
}

// Elsewhere returns the home of this computer's daemon, the one its service runs and the CLI talks to, while the app shows the daemon of another home, attached. It is "" when they are the same or this computer's daemon does not answer.
func Elsewhere(attached string) string {
	home, running := service.HostHome()
	if !running || sameHome(home, attached) {
		return ""
	}
	if inst, ok, err := control.Find(home); err != nil || !ok || !inst.Healthy {
		return ""
	}
	return home
}

// ServiceElsewhere reports whether the installed user service runs the daemon of another home than home, so that an app on home must neither replace nor remove it.
func ServiceElsewhere(home string) bool {
	installed := service.InstalledHome()
	return installed != "" && !sameHome(installed, home)
}

// attachHost returns this computer's daemon when that is one of another home than own, waiting for a service that is starting; nil leaves the app to the daemon of own.
func attachHost(own string) *Handle {
	home, running := service.HostHome()
	if !running && service.InstalledHome() != "" && serviceRunning() {
		for deadline := time.Now().Add(serviceStart); !running && time.Now().Before(deadline); {
			time.Sleep(200 * time.Millisecond)
			home, running = service.HostHome()
		}
	}
	if !running || sameHome(home, own) {
		return nil
	}
	inst, ok, err := control.Find(home)
	if err != nil || !ok || !answers(inst) {
		return nil
	}
	return &Handle{mode: ModeExternal, foreign: true, home: home, addr: inst.ListenAddr, pid: inst.PID}
}

func answers(inst control.Instance) bool { return inst.Healthy || inst.Answers(slowAnswer) }

// external is the handle of a daemon that answers on addr although own has no record of it. When it is this computer's, the handle names its home, whose credential the app then presents.
func external(own, addr string) *Handle {
	h := &Handle{mode: ModeExternal, home: own, addr: addr}
	home, running := service.HostHome()
	if !running || sameHome(home, own) {
		return h
	}
	if inst, ok, err := control.Find(home); err == nil && ok && inst.ListenAddr == addr {
		h.home, h.pid, h.foreign = home, inst.PID, true
	}
	return h
}

// sameHome reports whether two home directories, "" being the one the environment names, are the same.
func sameHome(a, b string) bool {
	ra, errA := config.ResolveHomeDir(a)
	rb, errB := config.ResolveHomeDir(b)
	if errA != nil || errB != nil {
		return false
	}
	if filepath.Clean(ra) == filepath.Clean(rb) {
		return true
	}
	ia, errA := os.Stat(ra)
	ib, errB := os.Stat(rb)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}
