//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/kiln"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type kilnState struct {
	mu     sync.Mutex
	active map[string]context.CancelFunc

	// Optional overrides for unit tests.
	kilnBinary  func() string
	stageBinary func() string
	outputRoot  func() (string, error)
}

func (k *kilnState) register(jobID string, cancel context.CancelFunc) {
	k.mu.Lock()
	if k.active == nil {
		k.active = make(map[string]context.CancelFunc)
	}
	if prev, ok := k.active[jobID]; ok {
		prev()
	}
	k.active[jobID] = cancel
	k.mu.Unlock()
}

func (k *kilnState) unregister(jobID string) {
	k.mu.Lock()
	delete(k.active, jobID)
	k.mu.Unlock()
}

func (k *kilnState) cancel(jobID string) bool {
	k.mu.Lock()
	fn, ok := k.active[jobID]
	if ok {
		delete(k.active, jobID)
	}
	k.mu.Unlock()
	if ok && fn != nil {
		fn()
	}
	return ok
}

func (k *kilnState) cancelAll() {
	k.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(k.active))
	for id, fn := range k.active {
		cancels = append(cancels, fn)
		delete(k.active, id)
	}
	k.mu.Unlock()
	for _, fn := range cancels {
		if fn != nil {
			fn()
		}
	}
}

func (d *Daemon) resolveKilnBinary() string {
	if d.kiln.kilnBinary != nil {
		return d.kiln.kilnBinary()
	}
	return kiln.Binary()
}

func (d *Daemon) resolveStageBinary() string {
	if d.kiln.stageBinary != nil {
		return d.kiln.stageBinary()
	}
	return kiln.StageBinary()
}

func (d *Daemon) resolveKilnOutputRoot() (string, error) {
	if d.kiln.outputRoot != nil {
		return d.kiln.outputRoot()
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(d.cfgMgr.HomeDir(), "kiln"), nil
	}
	return filepath.Join(home, "Downloads", "Kaji-Kiln"), nil
}

func wrapKilnError(err error) error {
	if err == nil {
		return nil
	}
	var ke *protocol.KilnError
	if errors.As(err, &ke) {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled):
		return &protocol.KilnError{Code: protocol.KilnErrCanceled, Message: err.Error()}
	case errors.Is(err, context.DeadlineExceeded):
		return &protocol.KilnError{Code: protocol.KilnErrTimeout, Message: err.Error()}
	case errors.Is(err, kiln.ErrStageMissing):
		return &protocol.KilnError{Code: protocol.KilnErrStageMissing, Message: err.Error()}
	case errors.Is(err, kiln.ErrMissing):
		return &protocol.KilnError{Code: protocol.KilnErrMissing, Message: err.Error()}
	case errors.Is(err, protocol.ErrKilnModelTooLarge):
		return &protocol.KilnError{Code: protocol.KilnErrModelTooLarge, Message: protocol.ErrKilnModelTooLarge.Error()}
	case errors.Is(err, kiln.ErrInput):
		return &protocol.KilnError{Code: protocol.KilnErrInput, Message: err.Error()}
	default:
		return err
	}
}

func (d *Daemon) handleKilnRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgKilnStatusReq:
		kilnBin := d.resolveKilnBinary()
		stageBin := d.resolveStageBinary()
		d.sendSessionReply(client, protocol.MsgKilnStatusResp, sm.RequestID, protocol.KilnStatusResponse{
			KilnAvailable:  kilnBin != "",
			KilnBinary:     kilnBin,
			StageAvailable: stageBin != "",
			StageBinary:    stageBin,
		}, nil)
		return true

	case protocol.MsgKilnBuildReq:
		var req protocol.KilnBuildRequest
		if len(sm.Data) > 0 {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				d.sendSessionReply(client, protocol.MsgKilnBuildResp, sm.RequestID, nil, wrapKilnError(err))
				return true
			}
		}
		jobID := req.JobID
		if jobID == "" {
			jobID = "kiln-" + uuid.NewString()[:8]
		}
		root, err := d.resolveKilnOutputRoot()
		if err != nil {
			d.sendSessionReply(client, protocol.MsgKilnBuildResp, sm.RequestID, nil, wrapKilnError(err))
			return true
		}
		jobCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		d.kiln.register(jobID, cancel)
		defer func() {
			d.kiln.unregister(jobID)
			cancel()
		}()
		res, err := kiln.Build(jobCtx, d.resolveKilnBinary(), root, kiln.Job{
			Template: req.Template,
			Source:   req.Source,
		}, func(stage string) {
			d.broadcastSessionEvent(protocol.MsgKilnProgressEvent, protocol.KilnProgressEvent{
				JobID: jobID,
				Kind:  "build",
				Stage: stage,
			})
		})
		if err != nil {
			d.sendSessionReply(client, protocol.MsgKilnBuildResp, sm.RequestID, nil, wrapKilnError(err))
			return true
		}
		var sheetData []byte
		if res.Sheet != "" {
			sheetData, err = os.ReadFile(res.Sheet)
			if err != nil {
				d.sendSessionReply(client, protocol.MsgKilnBuildResp, sm.RequestID, nil, wrapKilnError(err))
				return true
			}
		}
		d.sendSessionReply(client, protocol.MsgKilnBuildResp, sm.RequestID, protocol.KilnBuildResponse{
			JobID:     jobID,
			Dir:       res.Dir,
			Source:    res.Source,
			Model:     res.Model,
			Sheet:     res.Sheet,
			SheetData: sheetData,
			Asset: protocol.KilnAsset{
				Triangles: res.Asset.Triangles,
				Materials: res.Asset.Materials,
				DrawCalls: res.Asset.DrawCalls,
			},
		}, nil)
		return true

	case protocol.MsgKilnCancelReq:
		var req protocol.KilnCancelRequest
		if len(sm.Data) > 0 {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				d.sendSessionReply(client, protocol.MsgKilnCancelResp, sm.RequestID, nil, err)
				return true
			}
		}
		d.sendSessionReply(client, protocol.MsgKilnCancelResp, sm.RequestID, protocol.KilnCancelResponse{
			Canceled: d.kiln.cancel(req.JobID),
		}, nil)
		return true

	case protocol.MsgKilnExportMovieReq:
		var req protocol.KilnExportMovieRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgKilnExportMovieResp, sm.RequestID, nil, wrapKilnError(err))
			return true
		}
		jobID := req.JobID
		if jobID == "" {
			jobID = "stage-" + uuid.NewString()[:8]
		}
		jobCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		d.kiln.register(jobID, cancel)
		defer func() {
			d.kiln.unregister(jobID)
			cancel()
		}()
		movie, err := kiln.ExportMovie(jobCtx, d.resolveStageBinary(), kiln.Result{
			Dir:   req.Dir,
			Model: req.Model,
		}, func(pct int) {
			d.broadcastSessionEvent(protocol.MsgKilnProgressEvent, protocol.KilnProgressEvent{
				JobID:   jobID,
				Kind:    "movie",
				Percent: pct,
			})
		})
		if err != nil {
			d.sendSessionReply(client, protocol.MsgKilnExportMovieResp, sm.RequestID, nil, wrapKilnError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgKilnExportMovieResp, sm.RequestID, protocol.KilnExportMovieResponse{
			JobID: jobID,
			Path:  movie.Path,
			Cover: movie.Cover,
		}, nil)
		return true

	case protocol.MsgKilnReadModelReq:
		var req protocol.KilnReadModelRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgKilnReadModelResp, sm.RequestID, nil, wrapKilnError(err))
			return true
		}
		data, totalSize, eof, err := kiln.ReadModelChunk(req.Path, req.Offset, req.Limit)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgKilnReadModelResp, sm.RequestID, nil, wrapKilnError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgKilnReadModelResp, sm.RequestID, protocol.KilnReadModelResponse{
			Data:       data,
			TotalSize:  totalSize,
			Offset:     req.Offset,
			NextOffset: req.Offset + int64(len(data)),
			EOF:        eof,
		}, nil)
		return true
	}
	return false
}
