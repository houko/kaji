//go:build !js

package server

import (
	"io"
	"log/slog"
	"os"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// openLog points the daemon's structured logger at $KAJI_HOME/daemon.log, which rotates at config.DaemonLogMaxBytes. When the file cannot be opened the daemon logs to stderr instead.
func (d *Daemon) openLog() {
	lf, err := config.OpenLogFile(d.cfgMgr.LogPath(), config.DaemonLogMaxBytes)
	var w io.Writer = os.Stderr
	if err == nil {
		d.logFile = lf
		w = lf
	}
	d.log = slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err != nil {
		d.log.Warn("daemon log file unavailable", "path", d.cfgMgr.LogPath(), "err", err)
	}
}

func (d *Daemon) closeLog() {
	if d.logFile != nil {
		_ = d.logFile.Close()
	}
}

// logger returns the daemon logger, or a discarding one before Start has opened it.
func (d *Daemon) logger() *slog.Logger {
	if d.log == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return d.log
}
