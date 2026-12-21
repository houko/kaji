//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/googlework"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
)

type googleWorkState struct {
	mu           sync.Mutex
	activeFlowID string
	activeFlow   *googlework.AuthFlow

	// Optional HTTP client override for unit tests.
	httpClient *http.Client
}

func (g *googleWorkState) replaceFlow(flowID string, flow *googlework.AuthFlow) {
	g.mu.Lock()
	prev := g.activeFlow
	g.activeFlowID = flowID
	g.activeFlow = flow
	g.mu.Unlock()
	if prev != nil {
		prev.Close()
	}
}

func (g *googleWorkState) clearFlow(flowID string) bool {
	g.mu.Lock()
	cleared := false
	if g.activeFlow != nil && g.activeFlowID == flowID {
		g.activeFlowID = ""
		g.activeFlow = nil
		cleared = true
	}
	g.mu.Unlock()
	return cleared
}

func (g *googleWorkState) cancelFlow(flowID string) bool {
	g.mu.Lock()
	var flow *googlework.AuthFlow
	if g.activeFlow != nil && (flowID == "" || g.activeFlowID == flowID) {
		flow = g.activeFlow
		g.activeFlow = nil
		g.activeFlowID = ""
	}
	g.mu.Unlock()
	if flow != nil {
		flow.Close()
		return true
	}
	return false
}

func (g *googleWorkState) activeWork() []protocol.DaemonBusyWork {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.activeFlow == nil {
		return nil
	}
	return []protocol.DaemonBusyWork{{Kind: protocol.BusyWorkOAuth, ID: g.activeFlowID, Title: "Google Workspace OAuth"}}
}

func (g *googleWorkState) closeAll() bool {
	return g.cancelFlow("")
}

type internalSecretStore struct {
	svc *secrets.Service
}

func (s internalSecretStore) Get(key string) (string, bool, error) { return s.svc.GetInternal(key) }
func (s internalSecretStore) Set(key, value string) error          { return s.svc.SetInternal(key, value) }
func (s internalSecretStore) Delete(key string) error              { return s.svc.DeleteInternal(key) }

func (d *Daemon) googleWorkStore() googlework.Store {
	return internalSecretStore{svc: d.secrets}
}

func (d *Daemon) googleWorkContext(ctx context.Context) context.Context {
	if d.googlework.httpClient != nil {
		return context.WithValue(ctx, oauth2.HTTPClient, d.googlework.httpClient)
	}
	return ctx
}

func toProtoGoogleAccess(a googlework.Access) protocol.GoogleWorkAccess {
	return protocol.GoogleWorkAccess{Files: a.Files, Mail: a.Mail, Events: a.Events}
}

func fromProtoGoogleAccess(a protocol.GoogleWorkAccess) googlework.Access {
	return googlework.Access{Files: a.Files, Mail: a.Mail, Events: a.Events}
}

func toProtoGoogleItem(it googlework.Item) protocol.GoogleWorkItem {
	return protocol.GoogleWorkItem{Title: it.Title, Detail: it.Detail, URL: it.URL}
}

func toProtoGoogleDraft(d googlework.Draft) protocol.GoogleWorkDraft {
	return protocol.GoogleWorkDraft{
		ID:      d.ID,
		Version: d.Version,
		Account: d.Account,
		To:      d.To,
		Subject: d.Subject,
		Body:    d.Body,
	}
}

func fromProtoGoogleDraft(d protocol.GoogleWorkDraft) googlework.Draft {
	return googlework.Draft{
		ID:      d.ID,
		Version: d.Version,
		Account: d.Account,
		To:      d.To,
		Subject: d.Subject,
		Body:    d.Body,
	}
}

func classifyGoogleWorkError(err error) (code string, msg string) {
	if err == nil {
		return "", ""
	}
	var ge *protocol.GoogleWorkError
	if errors.As(err, &ge) {
		return ge.Code, ge.Error()
	}
	var api *googleapi.Error
	switch {
	case errors.Is(err, context.Canceled):
		return protocol.GoogleWorkErrCanceled, err.Error()
	case errors.Is(err, googlework.ErrStorage):
		return protocol.GoogleWorkErrStorage, err.Error()
	case errors.Is(err, googlework.ErrClient):
		return protocol.GoogleWorkErrClient, err.Error()
	case errors.Is(err, googlework.ErrInput):
		return protocol.GoogleWorkErrInput, err.Error()
	case errors.Is(err, googlework.ErrChanged):
		return protocol.GoogleWorkErrChanged, err.Error()
	case errors.Is(err, googlework.ErrConsent), errors.As(err, &api) && api.Code == http.StatusUnauthorized:
		return protocol.GoogleWorkErrAuth, err.Error()
	case api != nil && api.Code == http.StatusForbidden:
		return protocol.GoogleWorkErrForbidden, err.Error()
	default:
		return protocol.GoogleWorkErrFailed, err.Error()
	}
}

func wrapGoogleWorkError(err error) error {
	if err == nil {
		return nil
	}
	code, msg := classifyGoogleWorkError(err)
	return &protocol.GoogleWorkError{Code: code, Message: msg}
}

func (d *Daemon) googleWorkService(ctx context.Context) (googlework.Service, error) {
	store := d.googleWorkStore()
	acct, err := googlework.Load(store)
	if err != nil {
		return googlework.Service{}, wrapGoogleWorkError(err)
	}
	if acct.Email == "" {
		return googlework.Service{}, wrapGoogleWorkError(googlework.ErrConsent)
	}
	httpClient, err := acct.HTTP(d.googleWorkContext(ctx), store)
	if err != nil {
		return googlework.Service{}, wrapGoogleWorkError(err)
	}
	return googlework.Service{Client: httpClient, Access: acct.Access, Email: acct.Email}, nil
}

func (d *Daemon) handleGoogleWorkRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgGoogleWorkStatusReq:
		store := d.googleWorkStore()
		acct, err := googlework.Load(store)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkStatusResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		if acct.Email != "" {
			d.sendSessionReply(client, protocol.MsgGoogleWorkStatusResp, sm.RequestID, protocol.GoogleWorkStatusResponse{
				Connected: true,
				Email:     acct.Email,
				Access:    toProtoGoogleAccess(acct.Access),
			}, nil)
			return true
		}
		pending, err := googlework.LoadClient(store)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkStatusResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkStatusResp, sm.RequestID, protocol.GoogleWorkStatusResponse{
			Connected: false,
			ClientID:  pending.ID,
		}, nil)
		return true

	case protocol.MsgGoogleWorkImportClientReq:
		var req protocol.GoogleWorkImportClientRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkImportClientResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrClient))
			return true
		}
		c, err := googlework.Import(bytes.NewReader(req.RawJSON))
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkImportClientResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		if err := c.Save(d.googleWorkStore()); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkImportClientResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkImportClientResp, sm.RequestID, protocol.GoogleWorkImportClientResponse{ClientID: c.ID}, nil)
		return true

	case protocol.MsgGoogleWorkConnectStartReq:
		if d.restartHeld() {
			d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, nil, errRestartHold)
			return true
		}
		var req protocol.GoogleWorkConnectStartRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrInput))
			return true
		}
		access := fromProtoGoogleAccess(req.Access)
		if access == (googlework.Access{}) {
			d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrInput))
			return true
		}
		store := d.googleWorkStore()
		c, err := googlework.LoadClient(store)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		if c.ID == "" {
			d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrClient))
			return true
		}
		flowCtx, cancel := context.WithTimeout(d.googleWorkContext(context.Background()), 4*time.Minute)
		flow, err := c.StartConnect(flowCtx, access)
		if err != nil {
			cancel()
			d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		flowID := "gw-" + uuid.NewString()[:8]
		d.googlework.replaceFlow(flowID, flow)
		if d.restartHeld() {
			if d.googlework.cancelFlow(flowID) {
				d.busyChanged()
			}
			cancel()
			d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, nil, errRestartHold)
			return true
		}
		d.busyChanged()
		go func() {
			defer func() {
				if d.googlework.clearFlow(flowID) {
					d.busyChanged()
				}
				cancel()
			}()
			acct, waitErr := flow.Wait(flowCtx)
			if waitErr != nil {
				code, msg := classifyGoogleWorkError(waitErr)
				d.broadcastSessionEvent(protocol.MsgGoogleWorkConnectDoneEvent, protocol.GoogleWorkConnectDoneEvent{
					FlowID:    flowID,
					OK:        false,
					ErrorCode: code,
					Error:     msg,
				})
				return
			}
			if saveErr := acct.Save(store); saveErr != nil {
				code, msg := classifyGoogleWorkError(saveErr)
				d.broadcastSessionEvent(protocol.MsgGoogleWorkConnectDoneEvent, protocol.GoogleWorkConnectDoneEvent{
					FlowID:    flowID,
					OK:        false,
					ErrorCode: code,
					Error:     msg,
				})
				return
			}
			_ = store.Delete(googlework.PendingClientKey)
			d.broadcastSessionEvent(protocol.MsgGoogleWorkConnectDoneEvent, protocol.GoogleWorkConnectDoneEvent{
				FlowID: flowID,
				OK:     true,
				Email:  acct.Email,
				Access: toProtoGoogleAccess(acct.Access),
			})
		}()
		d.sendSessionReply(client, protocol.MsgGoogleWorkConnectStartResp, sm.RequestID, protocol.GoogleWorkConnectStartResponse{
			FlowID:  flowID,
			AuthURL: flow.AuthURL,
		}, nil)
		return true

	case protocol.MsgGoogleWorkConnectCancelReq:
		var req protocol.GoogleWorkConnectCancelRequest
		if len(sm.Data) > 0 {
			_ = json.Unmarshal(sm.Data, &req)
		}
		canceled := d.googlework.cancelFlow(req.FlowID)
		if canceled {
			d.busyChanged()
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkConnectCancelResp, sm.RequestID, protocol.GoogleWorkConnectCancelResponse{
			Canceled: canceled,
		}, nil)
		return true

	case protocol.MsgGoogleWorkDisconnectReq:
		if d.googlework.closeAll() {
			d.busyChanged()
		}
		store := d.googleWorkStore()
		if err := store.Delete(googlework.Key); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkDisconnectResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrStorage))
			return true
		}
		_ = store.Delete(googlework.PendingClientKey)
		d.sendSessionReply(client, protocol.MsgGoogleWorkDisconnectResp, sm.RequestID, protocol.GoogleWorkDisconnectResponse{Disconnected: true}, nil)
		return true

	case protocol.MsgGoogleWorkRecentReq:
		var req protocol.GoogleWorkRecentRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkRecentResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrInput))
			return true
		}
		svc, err := d.googleWorkService(ctx)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkRecentResp, sm.RequestID, nil, err)
			return true
		}
		items, err := svc.Recent(ctx, googlework.Product(req.Product))
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkRecentResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		out := make([]protocol.GoogleWorkItem, 0, len(items))
		for _, it := range items {
			out = append(out, toProtoGoogleItem(it))
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkRecentResp, sm.RequestID, protocol.GoogleWorkRecentResponse{Items: out}, nil)
		return true

	case protocol.MsgGoogleWorkCreateReq:
		var req protocol.GoogleWorkCreateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkCreateResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrInput))
			return true
		}
		svc, err := d.googleWorkService(ctx)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkCreateResp, sm.RequestID, nil, err)
			return true
		}
		item, err := svc.Create(ctx, googlework.Product(req.Product), req.Title, req.Start, time.Duration(req.DurationSec)*time.Second)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkCreateResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkCreateResp, sm.RequestID, protocol.GoogleWorkCreateResponse{Item: toProtoGoogleItem(item)}, nil)
		return true

	case protocol.MsgGoogleWorkMailDraftReq:
		var req protocol.GoogleWorkMailDraftRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailDraftResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrInput))
			return true
		}
		svc, err := d.googleWorkService(ctx)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailDraftResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := svc.Draft(ctx, googlework.Draft{To: req.To, Subject: req.Subject, Body: req.Body})
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailDraftResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkMailDraftResp, sm.RequestID, protocol.GoogleWorkMailDraftResponse{Draft: toProtoGoogleDraft(saved)}, nil)
		return true

	case protocol.MsgGoogleWorkMailReviewReq:
		var req protocol.GoogleWorkMailReviewRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailReviewResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrInput))
			return true
		}
		svc, err := d.googleWorkService(ctx)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailReviewResp, sm.RequestID, nil, err)
			return true
		}
		if err := svc.Review(ctx, fromProtoGoogleDraft(req.Draft)); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailReviewResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkMailReviewResp, sm.RequestID, protocol.GoogleWorkMailReviewResponse{OK: true}, nil)
		return true

	case protocol.MsgGoogleWorkMailSendReq:
		var req protocol.GoogleWorkMailSendRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailSendResp, sm.RequestID, nil, wrapGoogleWorkError(googlework.ErrInput))
			return true
		}
		svc, err := d.googleWorkService(ctx)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailSendResp, sm.RequestID, nil, err)
			return true
		}
		if err := svc.SendConfirmed(ctx, fromProtoGoogleDraft(req.Draft)); err != nil {
			d.sendSessionReply(client, protocol.MsgGoogleWorkMailSendResp, sm.RequestID, nil, wrapGoogleWorkError(err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgGoogleWorkMailSendResp, sm.RequestID, protocol.GoogleWorkMailSendResponse{Sent: true}, nil)
		return true
	}
	return false
}
