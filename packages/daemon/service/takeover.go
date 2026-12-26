//go:build !js && !ios && !android

package service

import (
	"context"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/store"
)

// Takeover hands the daemon for home over to the user service: a running standalone or app-managed daemon is stopped first through requestShutdown (callers keep its terminals, which the service's daemon then adopts), the service is installed, and Takeover waits until its daemon answers /health. spec.Home and spec.LogPath are filled from home.
func Takeover(home string, spec Spec, requestShutdown func(ctx context.Context, inst control.Instance) error) (Status, error) {
	if !Supported() {
		return Status{}, ErrUnsupported
	}
	mgr, err := config.Open(home)
	if err != nil {
		return Status{}, err
	}
	if err := store.CheckReadable(mgr.HomeDir()); err != nil {
		return Status{}, err
	}
	spec.Home, spec.LogPath = mgr.HomeDir(), mgr.LogPath()
	if inst, ok, err := control.Find(home); err != nil {
		return Status{}, err
	} else if ok && !inst.ServiceManaged {
		if _, err := control.Stop(home, control.StopOptions{RequestShutdown: requestShutdown}); err != nil {
			return Status{}, fmt.Errorf("stop the running daemon: %w", err)
		}
	}
	st, err := Install(spec)
	if err != nil {
		return st, err
	}
	deadline := time.Now().Add(control.DefaultStartTimeout)
	for time.Now().Before(deadline) {
		if inst, ok, _ := control.Find(home); ok && inst.Healthy && inst.ServiceManaged {
			return GetStatus(), nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return st, fmt.Errorf("the service did not bring the daemon up within %s; see %s", control.DefaultStartTimeout, mgr.LogPath())
}
