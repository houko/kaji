//go:build !js && !ios && !android

package server

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/gc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func buildCaches(ctx context.Context) []string { return gc.BuildCaches(ctx) }

// collectFiles removes unused daemon versions and old temporary files.
func collectFiles(ctx context.Context, home string, cfg protocol.GCConfig, dryRun bool) ([]protocol.GCItem, error) {
	var items []protocol.GCItem
	versions, err := devrelease.PruneVersions(ctx, home, Version, dryRun)
	for _, v := range versions {
		kind := protocol.GCDaemonBuild
		if v.Download {
			kind = protocol.GCDownload
		}
		items = append(items, protocol.GCItem{Kind: kind, Path: v.Dir, Bytes: v.Bytes})
	}
	if cfg.TempHours == 0 {
		return items, err
	}
	inUse := func(dir string) ([]fs.FileInfo, error) { return devrelease.RunningIn(ctx, dir) }
	temps, tempErr := gc.PruneTemp(ctx, gc.TempPlaces(filepath.Join(home, "daemon-builds")), time.Duration(cfg.TempHours)*time.Hour, time.Now(), inUse, dryRun)
	for _, t := range temps {
		items = append(items, protocol.GCItem{Kind: protocol.GCTemp, Path: t.Path, Bytes: t.Bytes})
	}
	return items, errors.Join(err, tempErr)
}

func collectCache(ctx context.Context, dir string, limit, free int64, dryRun bool) ([]protocol.GCItem, error) {
	res, err := gc.PruneCache(ctx, dir, limit, free, time.Now(), dryRun)
	if res.Files == 0 {
		return nil, err
	}
	return []protocol.GCItem{{Kind: protocol.GCBuildCache, Path: dir, Bytes: res.Bytes, Files: res.Files, TotalBytes: res.Total, ShortBytes: res.Short}}, err
}
