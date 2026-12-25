//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxFileSubscriptionsPerClient bounds the watches one connection can hold open.
const maxFileSubscriptionsPerClient = 256

// contentSearchTimeout bounds one file content search.
const contentSearchTimeout = 30 * time.Second

// handleFileObservationRPC implements file versions, optimistic-concurrency saves, per-file change subscriptions, explorer entry creation and duplication, and workspace-wide file name and content search, plus cursor-based directory sync.
func (d *Daemon) handleFileObservationRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgFileVersionReq:
		var req protocol.FileVersionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgFileVersionResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgFileVersionResp, sm.RequestID, d.files.Version(req.Cwd, req.Path), nil)
		return true

	case protocol.MsgFileSaveReq:
		var req protocol.FileSaveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgFileSaveResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgFileSaveResp, sm.RequestID, d.files.Save(req.Cwd, req.Path, req.Content, req.ExpectedRevision), nil)
		return true

	case protocol.MsgFileSubscribeReq:
		var req protocol.FileSubscribeRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgFileSubscribeResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.subscribeFile(client, req)
		d.sendSessionReply(client, protocol.MsgFileSubscribeResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgFileUnsubscribeReq:
		var req protocol.FileUnsubscribeRequest
		_ = json.Unmarshal(sm.Data, &req)
		client.mu.Lock()
		unsub := client.fileSubs[req.SubscriptionID]
		delete(client.fileSubs, req.SubscriptionID)
		client.mu.Unlock()
		if unsub != nil {
			unsub()
		}
		d.sendSessionReply(client, protocol.MsgFileUnsubscribeResp, sm.RequestID, struct {
			SubscriptionID string `json:"subscriptionId"`
		}{SubscriptionID: req.SubscriptionID}, nil)
		return true

	case protocol.MsgFileEntryCreateReq:
		var req protocol.FileEntryCreateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgFileEntryCreateResp, sm.RequestID, nil, err)
			return true
		}
		path, err := d.files.CreateEntry(req.Cwd, req.ParentPath, req.Name, req.Kind)
		d.sendSessionReply(client, protocol.MsgFileEntryCreateResp, sm.RequestID, protocol.FileEntryMutationResponse{Path: path}, err)
		return true

	case protocol.MsgFileEntryDuplicateReq:
		var req protocol.FileEntryDuplicateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgFileEntryDuplicateResp, sm.RequestID, nil, err)
			return true
		}
		path, err := d.files.Duplicate(req.Cwd, req.Path)
		d.sendSessionReply(client, protocol.MsgFileEntryDuplicateResp, sm.RequestID, protocol.FileEntryMutationResponse{Path: path}, err)
		return true

	case protocol.MsgFileSearchReq:
		var req protocol.FileSearchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgFileSearchResp, sm.RequestID, nil, err)
			return true
		}
		list, err := d.files.Search(req.Cwd, req.Query, req.Limit)
		d.sendSessionReply(client, protocol.MsgFileSearchResp, sm.RequestID, list, err)
		return true

	case protocol.MsgFileContentSearchReq:
		var req protocol.FileContentSearchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgFileContentSearchResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.contentSearch(ctx, req)
		d.sendSessionReply(client, protocol.MsgFileContentSearchResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgDirectoryChangesReq:
		var req protocol.DirectoryChangesRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.directoryChanges(req)
		d.sendSessionReply(client, protocol.MsgDirectoryChangesResp, sm.RequestID, resp, err)
		return true
	}
	return false
}

// contentSearch resolves the request's workspace to its checkout and searches it, bounded so a huge tree answers within contentSearchTimeout and stops when the connection goes.
func (d *Daemon) contentSearch(ctx context.Context, req protocol.FileContentSearchRequest) (protocol.FileContentSearchResponse, error) {
	cwd := req.Cwd
	if cwd == "" && req.WorkspaceID != "" {
		ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return protocol.FileContentSearchResponse{}, err
		}
		if !ok {
			return protocol.FileContentSearchResponse{}, errors.New("workspace not found")
		}
		cwd = ws.Cwd
	}
	ctx, cancel := context.WithTimeout(ctx, contentSearchTimeout)
	defer cancel()
	return d.files.ContentSearch(ctx, cwd, req)
}

func (d *Daemon) subscribeFile(client *wsClient, req protocol.FileSubscribeRequest) (protocol.FileSubscribeResponse, error) {
	subID := req.SubscriptionID
	if subID == "" {
		subID = "fsub-" + uuid.NewString()
	}
	client.mu.Lock()
	closed := client.closed
	_, replacing := client.fileSubs[subID]
	count := len(client.fileSubs)
	client.mu.Unlock()
	if closed {
		return protocol.FileSubscribeResponse{}, errors.New("connection closed")
	}
	if !replacing && count >= maxFileSubscriptionsPerClient {
		return protocol.FileSubscribeResponse{}, errors.New("too many file subscriptions")
	}

	initial, unsub, err := d.files.Observer().Subscribe(req.Cwd, req.Path, func(v protocol.FileVersion) {
		d.sendSessionReply(client, protocol.MsgFileUpdateEvent, "", protocol.FileUpdatePayload{SubscriptionID: subID, Version: v}, nil)
	})
	if err != nil {
		return protocol.FileSubscribeResponse{}, err
	}

	client.mu.Lock()
	if client.closed {
		client.mu.Unlock()
		unsub()
		return protocol.FileSubscribeResponse{}, errors.New("connection closed")
	}
	if client.fileSubs == nil {
		client.fileSubs = make(map[string]func())
	}
	prev := client.fileSubs[subID]
	client.fileSubs[subID] = unsub
	client.mu.Unlock()
	if prev != nil {
		prev()
	}
	return protocol.FileSubscribeResponse{SubscriptionID: subID, Initial: initial}, nil
}
