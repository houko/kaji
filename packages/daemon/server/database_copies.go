//go:build !js

package server

import (
	"log/slog"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/daemon/store"
)

const (
	// databaseCopyDelay keeps the first look away from the work of a daemon that just started.
	databaseCopyDelay = 5 * time.Minute
	databaseCopyCheck = time.Hour
	// databaseCopySpare is what a copy leaves free on the disk.
	databaseCopySpare = 2 << 30
)

// startDatabaseCopies makes the daily copies of the database (store.CopyDaily) until the returned function is called.
func startDatabaseCopies(homeDir string) (stop func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTimer(databaseCopyDelay)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
			}
			if _, err := store.CopyDaily(homeDir, func(bytes int64) bool {
				free, _, err := resources.DiskUsage(homeDir)
				return err == nil && free > uint64(bytes)+databaseCopySpare
			}); err != nil {
				slog.Warn("no daily copy of the database", "err", err)
			}
			t.Reset(databaseCopyCheck)
		}
	}()
	return func() { close(done) }
}
