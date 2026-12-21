package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// KilnStatus checks whether the kiln and kaji-stage binaries are available on the daemon host.
func (c *Client) KilnStatus(ctx context.Context) (protocol.KilnStatusResponse, error) {
	var out protocol.KilnStatusResponse
	return out, c.Call(ctx, protocol.MsgKilnStatusReq, nil, &out)
}

// KilnBuild runs a Kiln template or source file build on the daemon host.
func (c *Client) KilnBuild(ctx context.Context, req protocol.KilnBuildRequest) (protocol.KilnBuildResponse, error) {
	var out protocol.KilnBuildResponse
	return out, c.Call(ctx, protocol.MsgKilnBuildReq, req, &out)
}

// KilnCancel cancels an active Kiln build or movie export job on the daemon host.
func (c *Client) KilnCancel(ctx context.Context, jobID string) (protocol.KilnCancelResponse, error) {
	var out protocol.KilnCancelResponse
	return out, c.Call(ctx, protocol.MsgKilnCancelReq, protocol.KilnCancelRequest{JobID: jobID}, &out)
}

// KilnExportMovie exports a turntable MP4 and cover PNG via kaji-stage on the daemon host.
func (c *Client) KilnExportMovie(ctx context.Context, req protocol.KilnExportMovieRequest) (protocol.KilnExportMovieResponse, error) {
	var out protocol.KilnExportMovieResponse
	return out, c.Call(ctx, protocol.MsgKilnExportMovieReq, req, &out)
}

// KilnReadModel streams a GLB model file from the daemon host in bounded chunks (enforcing protocol.MaxKilnModelBytes).
func (c *Client) KilnReadModel(ctx context.Context, path string) ([]byte, error) {
	var buf []byte
	var offset int64
	for {
		var chunk protocol.KilnReadModelResponse
		err := c.Call(ctx, protocol.MsgKilnReadModelReq, protocol.KilnReadModelRequest{
			Path:   path,
			Offset: offset,
			Limit:  protocol.DefaultKilnModelChunkBytes,
		}, &chunk)
		if err != nil {
			return nil, err
		}
		if chunk.TotalSize > protocol.MaxKilnModelBytes {
			return nil, protocol.ErrKilnModelTooLarge
		}
		if buf == nil && chunk.TotalSize > 0 {
			buf = make([]byte, 0, chunk.TotalSize)
		}
		if len(buf)+len(chunk.Data) > protocol.MaxKilnModelBytes {
			return nil, protocol.ErrKilnModelTooLarge
		}
		buf = append(buf, chunk.Data...)
		if chunk.EOF || len(chunk.Data) == 0 {
			return buf, nil
		}
		offset = chunk.NextOffset
	}
}
