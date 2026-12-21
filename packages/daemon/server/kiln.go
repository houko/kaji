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

type kilnActiveJob struct {
	cancel context.CancelFunc
	title  string
}

type kilnState struct {
	mu     sync.Mutex
	active map[string]kilnActiveJob

	// Optional overrides for unit tests.
	kilnBinary  func() string
	stageBinary func() string
	outputRoot  func() (string, error)
}

func (k *kilnState) register(jobID, title string, cancel context.CancelFunc) {
	k.mu.Lock()
	if k.active == nil {
		k.active = make(map[string]kilnActiveJob)
	}
	if prev, ok := k.active[jobID]; ok && prev.cancel != nil {
		prev.cancel()
	}
	k.active[jobID] = kilnActiveJob{cancel: cancel, title: title}
	k.mu.Unlock()
}

func (k *kilnState) unregister(jobID string) bool {
	k.mu.Lock()
	_, ok := k.active[jobID]
	delete(k.active, jobID)
	k.mu.Unlock()
	return ok
}

func (k *kilnState) cancel(jobID string) bool {
	k.mu.Lock()
	job, ok := k.active[jobID]
	if ok {
		delete(k.active, jobID)
	}
	k.mu.Unlock()
	if ok && job.cancel != nil {
		job.cancel()
	}
	return ok
}

func (k *kilnState) activeWork() []protocol.DaemonBusyWork {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.active) == 0 {
		return nil
	}
	out := make([]protocol.DaemonBusyWork, 0, len(k.active))
	for id, job := range k.active {
		out = append(out, protocol.DaemonBusyWork{Kind: protocol.BusyWorkKiln, ID: id, Title: job.title})
	}
	return out
}

func (k *kilnState) cancelAll() {
	k.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(k.active))
	for id, job := range k.active {
		cancels = append(cancels, job.cancel)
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
		if d.restartHeld() {
			d.sendSessionReply(client, protocol.MsgKilnBuildResp, sm.RequestID, nil, errRestartHold)
			return true
		}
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
		title := "Kiln build"
		if req.Template != "" {
			title = "Kiln " + req.Template
		} else if req.Source != "" {
			title = filepath.Base(req.Source)
		}
		jobCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		d.kiln.register(jobID, title, cancel)
		if d.restartHeld() {
			d.kiln.unregister(jobID)
			cancel()
			d.busyChanged()
			d.sendSessionReply(client, protocol.MsgKilnBuildResp, sm.RequestID, nil, errRestartHold)
			return true
		}
		d.busyChanged()
		defer func() {
			if d.kiln.unregister(jobID) {
				d.busyChanged()
			}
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
		canceled := d.kiln.cancel(req.JobID)
		if canceled {
			d.busyChanged()
		}
		d.sendSessionReply(client, protocol.MsgKilnCancelResp, sm.RequestID, protocol.KilnCancelResponse{
			Canceled: canceled,
		}, nil)
		return true

	case protocol.MsgKilnExportMovieReq:
		if d.restartHeld() {
			d.sendSessionReply(client, protocol.MsgKilnExportMovieResp, sm.RequestID, nil, errRestartHold)
			return true
		}
		var req protocol.KilnExportMovieRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgKilnExportMovieResp, sm.RequestID, nil, wrapKilnError(err))
			return true
		}
		jobID := req.JobID
		if jobID == "" {
			jobID = "stage-" + uuid.NewString()[:8]
		}
		title := "Stage export"
		if req.Model != "" {
			title = filepath.Base(req.Model)
		}
		jobCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		d.kiln.register(jobID, title, cancel)
		if d.restartHeld() {
			d.kiln.unregister(jobID)
			cancel()
			d.busyChanged()
			d.sendSessionReply(client, protocol.MsgKilnExportMovieResp, sm.RequestID, nil, errRestartHold)
			return true
		}
		d.busyChanged()
		defer func() {
			if d.kiln.unregister(jobID) {
				d.busyChanged()
			}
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
