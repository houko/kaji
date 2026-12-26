//go:build !js

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// databasePartsTimeout bounds the look at every page of the database.
	databasePartsTimeout = 15 * time.Second
	storageTidyTimeout   = 10 * time.Minute
	// storageTidySpare is what tidying leaves free on the disk.
	storageTidySpare = 512 << 20
)

func (d *Daemon) handleStorageRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgStorageUsageReq:
		usage, err := d.storageUsage(ctx)
		d.sendSessionReply(client, protocol.MsgStorageUsageResp, sm.RequestID, usage, err)
		return true
	case protocol.MsgStorageTidyReq:
		// A client that disconnects does not stop it halfway.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storageTidyTimeout)
		defer cancel()
		tidied, err := d.tidyStorage(ctx)
		d.sendSessionReply(client, protocol.MsgStorageTidyResp, sm.RequestID, tidied, err)
		return true
	}
	return false
}

// storageKinds are the entries of the daemon's home by what they hold. Everything else is StorageOther.
var storageKinds = map[string]protocol.StorageKind{
	"backups":         protocol.StorageCopies,
	"daemon-builds":   protocol.StorageVersions,
	"server":          protocol.StorageVersions,
	"bin":             protocol.StorageVersions,
	"projects":        protocol.StorageProjects,
	"bots":            protocol.StorageBots,
	"studio-releases": protocol.StorageBots,
	"models":          protocol.StorageModels,
	"agent-workers":   protocol.StorageLogs,
}

func storageKind(name string) protocol.StorageKind {
	if strings.HasPrefix(name, config.DaemonLogName) {
		return protocol.StorageLogs
	}
	return cmp.Or(storageKinds[name], protocol.StorageOther)
}

func (d *Daemon) storageUsage(ctx context.Context) (protocol.StorageUsage, error) {
	usage := protocol.StorageUsage{Items: []protocol.StorageItem{}}
	home := d.cfgMgr.HomeDir()
	entries, err := os.ReadDir(home)
	if err != nil {
		return usage, err
	}
	partsCtx, cancel := context.WithTimeout(ctx, databasePartsTimeout)
	defer cancel()
	size, err := d.store.Size(partsCtx)
	if err != nil {
		d.logger().Warn("measure the parts of the database", "err", err)
	}
	usage.Unused = size.Unused
	sizes := map[protocol.StorageKind]int64{
		protocol.StorageConversations: size.Conversations,
		protocol.StorageSearch:        size.Search,
		protocol.StorageDatabase:      max(0, size.Total-size.Conversations-size.Search),
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "kaji.db") {
			continue
		}
		kind := storageKind(e.Name())
		if e.IsDir() {
			space := worktree.MeasureSpace(ctx, filepath.Join(home, e.Name()), worktree.DefaultSpaceBudget)
			sizes[kind] += space.TotalBytes
			usage.Partial = usage.Partial || space.Partial || space.Error != ""
		} else if info, err := e.Info(); err == nil {
			sizes[kind] += info.Size()
		}
	}
	if err := ctx.Err(); err != nil {
		return usage, err
	}
	for kind, bytes := range sizes {
		if bytes > 0 {
			usage.Items = append(usage.Items, protocol.StorageItem{Kind: kind, Bytes: bytes})
			usage.Total += bytes
		}
	}
	slices.SortFunc(usage.Items, func(a, b protocol.StorageItem) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Kind, b.Kind))
	})
	usage.Free, _, err = resources.DiskUsage(home)
	return usage, err
}

func (d *Daemon) tidyStorage(ctx context.Context) (protocol.StorageTidied, error) {
	var out protocol.StorageTidied
	if !d.tidyingStorage.CompareAndSwap(false, true) {
		return out, errors.New("the database is already being tidied")
	}
	defer d.tidyingStorage.Store(false)
	before := d.store.FileSize()
	free, _, err := resources.DiskUsage(d.cfgMgr.HomeDir())
	if err != nil {
		return out, err
	}
	if need := uint64(2*before) + storageTidySpare; free < need {
		return out, fmt.Errorf("tidying the database needs %s of free disk space, and %s are left", protocol.FormatBytes(need), protocol.FormatBytes(free))
	}
	start := time.Now()
	if err := d.store.Compact(ctx); err != nil {
		return out, err
	}
	out.Freed = max(0, before-d.store.FileSize())
	d.logger().Info("tidied the database", "freed", out.Freed, "took", time.Since(start).Round(time.Millisecond))
	out.Usage, err = d.storageUsage(ctx)
	return out, err
}
