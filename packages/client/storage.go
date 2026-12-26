package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// StorageUsage measures what the daemon keeps on the disk.
func (c *Client) StorageUsage(ctx context.Context) (protocol.StorageUsage, error) {
	var out protocol.StorageUsage
	return out, c.Call(ctx, protocol.MsgStorageUsageReq, nil, &out)
}

// TidyStorage gives back the room the daemon's database no longer uses. It can take minutes for a large one.
func (c *Client) TidyStorage(ctx context.Context) (protocol.StorageTidied, error) {
	var out protocol.StorageTidied
	return out, c.Call(ctx, protocol.MsgStorageTidyReq, nil, &out)
}
