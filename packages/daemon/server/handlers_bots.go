//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/bots"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const botWebhookPathPrefix = "/hooks/bots/"

func (d *Daemon) newBotsService() *bots.Service {
	ops := daemonOps{d: d}
	return bots.NewService(bots.Deps{
		StudioPractice: d.opts.StudioPractice,
		HomeDir:        d.cfgMgr.HomeDir(),
		Store:          d.store,
		Sessions:       d.sessions,
		Config:         d.cfgMgr.Config,
		SetPrimaryBotID: func(botID string) error {
			_, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
				c.Bots.PrimaryBotID = botID
			})
			return err
		},
		BaseURL: func() string {
			if addr := d.Addr(); addr != "" {
				return "http://" + addr
			}
			return "http://127.0.0.1:6767"
		},
		CreateWorkspace: ops.CreateWorkspace,
		OpenChangeRequest: func(ctx context.Context, cwd, title, body string) (string, error) {
			if err := d.git.Push(ctx, cwd); err != nil {
				return "", err
			}
			pr, err := d.git.CreateChangeRequest(ctx, cwd, title, body, "", true)
			if err != nil {
				return "", err
			}
			return pr.URL, nil
		},
		WorkspaceEnv:   func(id, cwd string) map[string]string { return d.workspaceProcessEnv(id, cwd) },
		RedactOutput:   func(id, text string) string { return d.secretRedactor(id).Redact(text) },
		CreateSchedule: ops.CreateSchedule,
		OnBotChanged: func(ev protocol.BotChangedEvent) {
			d.broadcastSessionEvent(protocol.MsgBotChangedEvent, ev)
		},
		OnItemChanged: func(item protocol.BotItem) {
			d.broadcastSessionEvent(protocol.MsgBotItemChangedEvent, item)
		},
		OnStudioProfile: func(p protocol.StudioProfile) {
			d.broadcastSessionEvent(protocol.MsgStudioProfileEvent, p)
		},
		OnGroupChanged: func(ev protocol.BotGroupChangedEvent) {
			d.broadcastSessionEvent(protocol.MsgBotGroupChangedEvent, ev)
		},
		OnGroupMessage: func(msg protocol.BotGroupMessage) {
			d.broadcastSessionEvent(protocol.MsgBotGroupMessageEvent, msg)
		},
		OnSuggestion: func(sug protocol.BotSuggestion) {
			d.broadcastSessionEvent(protocol.MsgBotSuggestionChangedEvent, sug)
		},
	})
}

// handleBotsRPC serves all Orca Bots session RPCs.
func (d *Daemon) handleBotsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	if d.bots == nil {
		return false
	}
	var respType string
	var run func() (any, error)
	decode := func(v any) error {
		if len(sm.Data) == 0 {
			return nil
		}
		return json.Unmarshal(sm.Data, v)
	}

	switch sm.Type {
	case protocol.MsgBotListReq:
		respType = protocol.MsgBotListResp
		run = func() (any, error) {
			list, err := d.bots.ListBots()
			return map[string]any{"bots": list}, err
		}
	case protocol.MsgBotGetReq:
		respType = protocol.MsgBotGetResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.GetBot(req.BotID)
		}
	case protocol.MsgBotCreateReq:
		respType = protocol.MsgBotCreateResp
		run = func() (any, error) {
			var req protocol.BotCreateRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.CreateBot(req)
		}
	case protocol.MsgBotUpdateReq:
		respType = protocol.MsgBotUpdateResp
		run = func() (any, error) {
			var req protocol.BotUpdateRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.UpdateBot(req)
		}
	case protocol.MsgBotDeleteReq:
		respType = protocol.MsgBotDeleteResp
		run = func() (any, error) {
			var req struct {
				BotID       string `json:"botId"`
				RemoveFiles bool   `json:"removeFiles"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.bots.DeleteBot(req.BotID, req.RemoveFiles)
		}
	case protocol.MsgBotSetPrimaryReq:
		respType = protocol.MsgBotSetPrimaryResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			bot, err := d.bots.SetPrimaryBot(req.BotID)
			if err != nil {
				return nil, err
			}
			id := ""
			if bot != nil {
				id = bot.ID
			}
			return map[string]any{"bot": bot, "primaryBotId": id}, nil
		}
	case protocol.MsgBotTemplatesReq:
		respType = protocol.MsgBotTemplatesResp
		run = func() (any, error) {
			return map[string]any{"templates": d.bots.Templates()}, nil
		}
	case protocol.MsgBotChatReq:
		respType = protocol.MsgBotChatResp
		run = func() (any, error) {
			var req protocol.BotChatRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.Chat(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgStudioPackageReq:
		respType = protocol.MsgStudioPackageResp
		run = func() (any, error) {
			var req protocol.StudioControl
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.StudioPackage(ctx, req)
		}
	case protocol.MsgStudioOperationsReq:
		respType = protocol.MsgStudioOperationsResp
		run = func() (any, error) { return d.bots.StudioOperations() }
	case protocol.MsgStudioLimitsReq:
		respType = protocol.MsgStudioLimitsResp
		run = func() (any, error) {
			var limits protocol.StudioLimits
			if err := decode(&limits); err != nil {
				return nil, err
			}
			return d.bots.SetStudioLimits(limits)
		}
	case protocol.MsgStudioProfileReq:
		respType = protocol.MsgStudioProfileResp
		run = func() (any, error) {
			var profile protocol.StudioProfile
			if err := decode(&profile); err != nil {
				return nil, err
			}
			return d.bots.SetStudioProfile(profile)
		}
	case protocol.MsgStudioReportsReq:
		respType = protocol.MsgStudioReportsResp
		run = func() (any, error) { return d.bots.StudioReports() }
	case protocol.MsgStudioStaffReq:
		respType = protocol.MsgStudioStaffResp
		run = func() (any, error) { return d.bots.StudioStaff() }
	case protocol.MsgStudioEmployReq:
		respType = protocol.MsgStudioEmployResp
		run = func() (any, error) {
			var req protocol.StudioEmployee
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.Employ(req)
		}
	case protocol.MsgStudioControlReq:
		respType = protocol.MsgStudioControlResp
		run = func() (any, error) {
			var req protocol.StudioControl
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.StudioControl(req)
		}
	case protocol.MsgStudioOrderReq:
		respType = protocol.MsgStudioOrderResp
		run = func() (any, error) {
			var req protocol.StudioOrder
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.StudioOrder(ctx, req)
		}
	case protocol.MsgBotWorkerSpawnReq:
		respType = protocol.MsgBotWorkerSpawnResp
		run = func() (any, error) {
			var req protocol.BotWorkerSpawnRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.SpawnWorker(context.WithoutCancel(ctx), req)
		}

	case protocol.MsgBotMemoryGetReq:
		respType = protocol.MsgBotMemoryGetResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.GetMemory(req.BotID)
		}
	case protocol.MsgBotSoulSetReq:
		respType = protocol.MsgBotSoulSetResp
		run = func() (any, error) {
			var req protocol.BotTextUpdateRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.SetSoul(req)
		}
	case protocol.MsgBotMemorySetReq:
		respType = protocol.MsgBotMemorySetResp
		run = func() (any, error) {
			var req protocol.BotTextUpdateRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.SetMemory(req)
		}
	case protocol.MsgBotMemoryTopicSetReq:
		respType = protocol.MsgBotMemoryTopicSetResp
		run = func() (any, error) {
			var req protocol.BotTextUpdateRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.SetMemoryTopic(req)
		}
	case protocol.MsgBotSkillSetReq:
		respType = protocol.MsgBotSkillSetResp
		run = func() (any, error) {
			var req protocol.BotTextUpdateRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.SetSkill(req)
		}
	case protocol.MsgBotMemoryUpkeepReq:
		respType = protocol.MsgBotMemoryUpkeepResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.RunMemoryUpkeep(context.WithoutCancel(ctx), req.BotID)
		}
	case protocol.MsgBotMemoryUndoReq:
		respType = protocol.MsgBotMemoryUndoResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.UndoMemory(req.BotID)
		}

	case protocol.MsgBotItemListReq:
		respType = protocol.MsgBotItemListResp
		run = func() (any, error) {
			var req protocol.BotItemListRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			list, err := d.bots.ListItems(req)
			return map[string]any{"items": list}, err
		}
	case protocol.MsgBotItemUpsertReq:
		respType = protocol.MsgBotItemUpsertResp
		run = func() (any, error) {
			var req protocol.BotItem
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.UpsertItem(req)
		}
	case protocol.MsgBotItemReplyReq:
		respType = protocol.MsgBotItemReplyResp
		run = func() (any, error) {
			var req protocol.BotItemReplyRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.ReplyItem(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotItemReassignReq:
		respType = protocol.MsgBotItemReassignResp
		run = func() (any, error) {
			var req protocol.BotItemReassignRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.ReassignItem(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotItemDeleteReq:
		respType = protocol.MsgBotItemDeleteResp
		run = func() (any, error) {
			var req struct {
				ItemID string `json:"itemId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.bots.DeleteItem(req.ItemID)
		}

	case protocol.MsgBotLookAroundReq:
		respType = protocol.MsgBotLookAroundResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.RunLookAround(context.WithoutCancel(ctx), req.BotID)
		}
	case protocol.MsgBotSuggestionListReq:
		respType = protocol.MsgBotSuggestionListResp
		run = func() (any, error) {
			var req struct {
				BotID           string `json:"botId"`
				IncludeResolved bool   `json:"includeResolved"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			list, err := d.bots.ListSuggestions(req.BotID, req.IncludeResolved)
			return map[string]any{"suggestions": list}, err
		}
	case protocol.MsgBotSuggestionAcceptReq:
		respType = protocol.MsgBotSuggestionAcceptResp
		run = func() (any, error) {
			var req struct {
				SuggestionID string `json:"suggestionId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.AcceptSuggestion(context.WithoutCancel(ctx), req.SuggestionID)
		}
	case protocol.MsgBotSuggestionDismissReq:
		respType = protocol.MsgBotSuggestionDismissResp
		run = func() (any, error) {
			var req struct {
				SuggestionID string `json:"suggestionId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.DismissSuggestion(req.SuggestionID)
		}

	case protocol.MsgBotGroupListReq:
		respType = protocol.MsgBotGroupListResp
		run = func() (any, error) {
			list, err := d.bots.ListGroups()
			return map[string]any{"groups": list}, err
		}
	case protocol.MsgBotGroupUpsertReq:
		respType = protocol.MsgBotGroupUpsertResp
		run = func() (any, error) {
			var req protocol.BotGroup
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.UpsertGroup(req)
		}
	case protocol.MsgBotGroupDeleteReq:
		respType = protocol.MsgBotGroupDeleteResp
		run = func() (any, error) {
			var req struct {
				GroupID string `json:"groupId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.bots.DeleteGroup(req.GroupID)
		}
	case protocol.MsgBotGroupMessagesReq:
		respType = protocol.MsgBotGroupMessagesResp
		run = func() (any, error) {
			var req struct {
				GroupID string `json:"groupId"`
				Limit   int    `json:"limit"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			list, err := d.bots.ListGroupMessages(req.GroupID, req.Limit)
			return map[string]any{"messages": list}, err
		}
	case protocol.MsgBotGroupSendReq:
		respType = protocol.MsgBotGroupSendResp
		run = func() (any, error) {
			var req protocol.BotGroupSendRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.SendGroupMessage(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotGroupStopReq:
		respType = protocol.MsgBotGroupStopResp
		run = func() (any, error) {
			var req struct {
				GroupID string `json:"groupId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			stopped, err := d.bots.StopGroup(req.GroupID)
			return map[string]any{"stopped": stopped}, err
		}
	case protocol.MsgBotGroupClearReq:
		respType = protocol.MsgBotGroupClearResp
		run = func() (any, error) {
			var req struct {
				GroupID string `json:"groupId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.ClearGroupMessages(req.GroupID)
		}
	case protocol.MsgBotGroupContinueReq:
		respType = protocol.MsgBotGroupContinueResp
		run = func() (any, error) {
			var req protocol.BotGroupContinueRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.ContinueWithBot(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotGroupMemoryGetReq:
		respType = protocol.MsgBotGroupMemoryGetResp
		run = func() (any, error) {
			var req struct {
				GroupID string `json:"groupId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.GetGroupMemory(req.GroupID)
		}
	case protocol.MsgBotGroupMemorySetReq:
		respType = protocol.MsgBotGroupMemorySetResp
		run = func() (any, error) {
			var req protocol.BotGroupMemoryUpdateRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.SetGroupMemory(req)
		}
	case protocol.MsgBotGroupFileWriteReq:
		respType = protocol.MsgBotGroupFileWriteResp
		run = func() (any, error) {
			var req protocol.BotGroupFileWriteRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.WriteGroupFile(req)
		}
	case protocol.MsgBotGroupFileDeleteReq:
		respType = protocol.MsgBotGroupFileDeleteResp
		run = func() (any, error) {
			var req protocol.BotGroupFileDeleteRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.DeleteGroupFile(req)
		}

	case protocol.MsgBotAccessListReq:
		respType = protocol.MsgBotAccessListResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			list, err := d.bots.ListAccessRules(req.BotID)
			return map[string]any{"rules": list}, err
		}
	case protocol.MsgBotAccessAddReq:
		respType = protocol.MsgBotAccessAddResp
		run = func() (any, error) {
			var req protocol.BotAccessRule
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.AddAccessRule(req)
		}
	case protocol.MsgBotAccessRemoveReq:
		respType = protocol.MsgBotAccessRemoveResp
		run = func() (any, error) {
			var req struct {
				RuleID string `json:"ruleId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.bots.RemoveAccessRule(req.RuleID)
		}
	case protocol.MsgBotAccessOwnerOnlyReq:
		respType = protocol.MsgBotAccessOwnerOnlyResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.bots.KeepOnlyMe(req.BotID)
		}

	case protocol.MsgBotConnectorListReq:
		respType = protocol.MsgBotConnectorListResp
		run = func() (any, error) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			list, err := d.bots.ListConnectors(req.BotID)
			return map[string]any{"connectors": list}, err
		}
	case protocol.MsgBotConnectorUpsertReq:
		respType = protocol.MsgBotConnectorUpsertResp
		run = func() (any, error) {
			var req protocol.BotConnector
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.UpsertConnector(req)
		}
	case protocol.MsgBotConnectorRotateKeyReq:
		respType = protocol.MsgBotConnectorRotateKeyResp
		run = func() (any, error) {
			var req struct {
				ConnectorID string `json:"connectorId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.RotateConnectorKey(req.ConnectorID)
		}
	case protocol.MsgBotConnectorDeleteReq:
		respType = protocol.MsgBotConnectorDeleteResp
		run = func() (any, error) {
			var req struct {
				ConnectorID string `json:"connectorId"`
			}
			if err := decode(&req); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.bots.DeleteConnector(req.ConnectorID)
		}

	case protocol.MsgBotImportScanReq:
		respType = protocol.MsgBotImportScanResp
		run = func() (any, error) {
			var req protocol.BotImportScanRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.ScanImport(req)
		}
	case protocol.MsgBotImportApplyReq:
		respType = protocol.MsgBotImportApplyResp
		run = func() (any, error) {
			var req protocol.BotImportApplyRequest
			if err := decode(&req); err != nil {
				return nil, err
			}
			return d.bots.ApplyImport(req)
		}

	default:
		return false
	}

	out, err := run()
	if err != nil {
		d.sendSessionReply(client, respType, sm.RequestID, nil, err)
		return true
	}
	d.sendSessionReply(client, respType, sm.RequestID, out, nil)
	return true
}

// handleBotWebhook serves POST /hooks/bots/<botId>/<connectorId> with HMAC-SHA256 verification.
func (d *Daemon) handleBotWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		webhookReply(w, http.StatusMethodNotAllowed, "error", "method not allowed")
		return
	}
	if d.bots == nil {
		webhookReply(w, http.StatusServiceUnavailable, "error", "bots subsystem unavailable")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, botWebhookPathPrefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		webhookReply(w, http.StatusNotFound, "error", "unknown bot webhook")
		return
	}
	botID, connectorID := parts[0], parts[1]

	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, schedule.WebhookMaxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			webhookReply(w, http.StatusRequestEntityTooLarge, "error", "request body is larger than 1 MiB")
			return
		}
		webhookReply(w, http.StatusBadRequest, "error", "could not read request body")
		return
	}

	if _, err := d.bots.VerifyConnectorDelivery(botID, connectorID, r.Header, payload); err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, bots.ErrConnectorNotFound):
			webhookReply(w, http.StatusNotFound, "error", msg)
		case errors.Is(err, bots.ErrInvalidSignature), errors.Is(err, bots.ErrConnectorNoKey):
			webhookReply(w, http.StatusUnauthorized, "error", msg)
		case errors.Is(err, bots.ErrConnectorPaused), errors.Is(err, bots.ErrCallerNotAllowed):
			webhookReply(w, http.StatusForbidden, "error", msg)
		default:
			webhookReply(w, http.StatusBadRequest, "error", msg)
		}
		return
	}

	if d.webhookAdmission != nil && !d.webhookAdmission.Allow("bot:"+connectorID) {
		w.Header().Set("Retry-After", "60")
		webhookReply(w, http.StatusTooManyRequests, "error", "rate limit reached; retry later")
		return
	}

	res, err := d.bots.HandleConnectorDelivery(r.Context(), botID, connectorID, r.Header, payload)
	if err != nil {
		switch {
		case errors.Is(err, bots.ErrCallerNotAllowed), errors.Is(err, bots.ErrConnectorPaused):
			webhookReply(w, http.StatusForbidden, "error", err.Error())
		case errors.Is(err, bots.ErrInvalidSignature), errors.Is(err, bots.ErrConnectorNoKey):
			webhookReply(w, http.StatusUnauthorized, "error", err.Error())
		case errors.Is(err, bots.ErrConnectorNotFound):
			webhookReply(w, http.StatusNotFound, "error", err.Error())
		default:
			webhookReply(w, http.StatusBadRequest, "error", err.Error())
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if res.ChallengeResponse != nil {
		_ = json.NewEncoder(w).Encode(res.ChallengeResponse)
		return
	}
	if res.Ignored {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "ignored": true, "reason": res.Reason})
		return
	}
	if res.Chat != nil {
		_ = json.NewEncoder(w).Encode(res.Chat)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}
