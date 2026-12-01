//go:build !js && !ios && !android

package localdaemon

import (
	"github.com/yldm/kaji/pkg/daemon/server"
)

// Handle wraps a desktop-managed in-process Kaji daemon.
type Handle struct {
	daemon *server.Daemon
}

// Start launches an in-process Kaji daemon listening on listenAddr (e.g. "127.0.0.1:6767" or "127.0.0.1:0").
func Start(homeDir, listenAddr string) (*Handle, error) {
	d, err := server.Start(server.Options{
		HomeDir:        homeDir,
		ListenAddr:     listenAddr,
		DesktopManaged: true,
	})
	if err != nil {
		return nil, err
	}
	return &Handle{daemon: d}, nil
}

func (h *Handle) WSURL() string {
	if h == nil || h.daemon == nil {
		return ""
	}
	return h.daemon.WSURL()
}

func (h *Handle) Addr() string {
	if h == nil || h.daemon == nil {
		return ""
	}
	return h.daemon.Addr()
}

func (h *Handle) Close() {
	if h != nil && h.daemon != nil {
		h.daemon.Close()
	}
}

func Supported() bool { return true }
