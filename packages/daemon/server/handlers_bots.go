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
		Admit:          func(key string) bool { return d.webhookAdmission == nil || d.webhookAdmission.Allow(key) },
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

func decodeOptionalJSON(data json.RawMessage, v any) error {
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, v)
}

// handleBotsRPC serves all Orca Bots session RPCs.
func (d *Daemon) handleBotsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	if d.bots == nil {
		return false
	}
	var (
		respType string
		out      any
		err      error
	)

	switch sm.Type {
	case protocol.MsgBotListReq:
		respType = protocol.MsgBotListResp
		var list []protocol.Bot
		list, err = d.bots.ListBots()
		out = struct {
			Bots []protocol.Bot `json:"bots"`
		}{Bots: list}
	case protocol.MsgBotGetReq:
		respType = protocol.MsgBotGetResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.GetBot(req.BotID)
		}
	case protocol.MsgBotCreateReq:
		respType = protocol.MsgBotCreateResp
		var req protocol.BotCreateRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.CreateBot(req)
		}
	case protocol.MsgBotUpdateReq:
		respType = protocol.MsgBotUpdateResp
		var req protocol.BotUpdateRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.UpdateBot(req)
		}
	case protocol.MsgBotDeleteReq:
		respType = protocol.MsgBotDeleteResp
		var req struct {
			BotID       string `json:"botId"`
			RemoveFiles bool   `json:"removeFiles"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.bots.DeleteBot(req.BotID, req.RemoveFiles)
		}
	case protocol.MsgBotSetPrimaryReq:
		respType = protocol.MsgBotSetPrimaryResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			var bot *protocol.Bot
			if bot, err = d.bots.SetPrimaryBot(req.BotID); err == nil {
				id := ""
				if bot != nil {
					id = bot.ID
				}
				out = struct {
					Bot          *protocol.Bot `json:"bot"`
					PrimaryBotID string        `json:"primaryBotId"`
				}{Bot: bot, PrimaryBotID: id}
			}
		}
	case protocol.MsgBotTemplatesReq:
		respType = protocol.MsgBotTemplatesResp
		d.botTemplatesOnce.Do(func() {
			b, _ := json.Marshal(struct {
				Templates []protocol.BotTemplate `json:"templates"`
			}{Templates: d.bots.Templates()})
			d.botTemplatesRaw = json.RawMessage(b)
		})
		out = d.botTemplatesRaw
	case protocol.MsgBotChatReq:
		respType = protocol.MsgBotChatResp
		var req protocol.BotChatRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.Chat(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgStudioPackageReq:
		respType = protocol.MsgStudioPackageResp
		var req protocol.StudioControl
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.StudioPackage(ctx, req)
		}
	case protocol.MsgStudioOperationsReq:
		respType = protocol.MsgStudioOperationsResp
		out, err = d.bots.StudioOperations()
	case protocol.MsgStudioLimitsReq:
		respType = protocol.MsgStudioLimitsResp
		var limits protocol.StudioLimits
		if err = decodeOptionalJSON(sm.Data, &limits); err == nil {
			out, err = d.bots.SetStudioLimits(limits)
		}
	case protocol.MsgStudioProfileReq:
		respType = protocol.MsgStudioProfileResp
		var profile protocol.StudioProfile
		if err = decodeOptionalJSON(sm.Data, &profile); err == nil {
			out, err = d.bots.SetStudioProfile(profile)
		}
	case protocol.MsgStudioReportsReq:
		respType = protocol.MsgStudioReportsResp
		out, err = d.bots.StudioReports()
	case protocol.MsgStudioStaffReq:
		respType = protocol.MsgStudioStaffResp
		out, err = d.bots.StudioStaff()
	case protocol.MsgStudioEmployReq:
		respType = protocol.MsgStudioEmployResp
		var req protocol.StudioEmployee
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.Employ(req)
		}
	case protocol.MsgStudioControlReq:
		respType = protocol.MsgStudioControlResp
		var req protocol.StudioControl
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.StudioControl(req)
		}
	case protocol.MsgStudioOrderReq:
		respType = protocol.MsgStudioOrderResp
		var req protocol.StudioOrder
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.StudioOrder(ctx, req)
		}
	case protocol.MsgBotWorkerSpawnReq:
		respType = protocol.MsgBotWorkerSpawnResp
		var req protocol.BotWorkerSpawnRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.SpawnWorker(context.WithoutCancel(ctx), req)
		}

	case protocol.MsgBotMemoryGetReq:
		respType = protocol.MsgBotMemoryGetResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.GetMemory(req.BotID)
		}
	case protocol.MsgBotSoulSetReq:
		respType = protocol.MsgBotSoulSetResp
		var req protocol.BotTextUpdateRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.SetSoul(req)
		}
	case protocol.MsgBotMemorySetReq:
		respType = protocol.MsgBotMemorySetResp
		var req protocol.BotTextUpdateRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.SetMemory(req)
		}
	case protocol.MsgBotMemoryTopicSetReq:
		respType = protocol.MsgBotMemoryTopicSetResp
		var req protocol.BotTextUpdateRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.SetMemoryTopic(req)
		}
	case protocol.MsgBotSkillSetReq:
		respType = protocol.MsgBotSkillSetResp
		var req protocol.BotTextUpdateRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.SetSkill(req)
		}
	case protocol.MsgBotMemoryUpkeepReq:
		respType = protocol.MsgBotMemoryUpkeepResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.RunMemoryUpkeep(context.WithoutCancel(ctx), req.BotID)
		}
	case protocol.MsgBotMemoryUndoReq:
		respType = protocol.MsgBotMemoryUndoResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.UndoMemory(req.BotID)
		}

	case protocol.MsgBotItemListReq:
		respType = protocol.MsgBotItemListResp
		var req protocol.BotItemListRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			var list []protocol.BotItem
			list, err = d.bots.ListItems(req)
			out = struct {
				Items []protocol.BotItem `json:"items"`
			}{Items: list}
		}
	case protocol.MsgBotItemUpsertReq:
		respType = protocol.MsgBotItemUpsertResp
		var req protocol.BotItem
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.UpsertItem(req)
		}
	case protocol.MsgBotItemReplyReq:
		respType = protocol.MsgBotItemReplyResp
		var req protocol.BotItemReplyRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.ReplyItem(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotItemReassignReq:
		respType = protocol.MsgBotItemReassignResp
		var req protocol.BotItemReassignRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.ReassignItem(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotItemDeleteReq:
		respType = protocol.MsgBotItemDeleteResp
		var req struct {
			ItemID string `json:"itemId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.bots.DeleteItem(req.ItemID)
		}

	case protocol.MsgBotLookAroundReq:
		respType = protocol.MsgBotLookAroundResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.RunLookAround(context.WithoutCancel(ctx), req.BotID)
		}
	case protocol.MsgBotSuggestionListReq:
		respType = protocol.MsgBotSuggestionListResp
		var req struct {
			BotID           string `json:"botId"`
			IncludeResolved bool   `json:"includeResolved"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			var list []protocol.BotSuggestion
			list, err = d.bots.ListSuggestions(req.BotID, req.IncludeResolved)
			out = struct {
				Suggestions []protocol.BotSuggestion `json:"suggestions"`
			}{Suggestions: list}
		}
	case protocol.MsgBotSuggestionAcceptReq:
		respType = protocol.MsgBotSuggestionAcceptResp
		var req struct {
			SuggestionID string `json:"suggestionId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.AcceptSuggestion(context.WithoutCancel(ctx), req.SuggestionID)
		}
	case protocol.MsgBotSuggestionDismissReq:
		respType = protocol.MsgBotSuggestionDismissResp
		var req struct {
			SuggestionID string `json:"suggestionId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.DismissSuggestion(req.SuggestionID)
		}

	case protocol.MsgBotGroupListReq:
		respType = protocol.MsgBotGroupListResp
		var list []protocol.BotGroup
		list, err = d.bots.ListGroups()
		out = struct {
			Groups []protocol.BotGroup `json:"groups"`
		}{Groups: list}
	case protocol.MsgBotGroupUpsertReq:
		respType = protocol.MsgBotGroupUpsertResp
		var req protocol.BotGroup
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.UpsertGroup(req)
		}
	case protocol.MsgBotGroupDeleteReq:
		respType = protocol.MsgBotGroupDeleteResp
		var req struct {
			GroupID string `json:"groupId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.bots.DeleteGroup(req.GroupID)
		}
	case protocol.MsgBotGroupMessagesReq:
		respType = protocol.MsgBotGroupMessagesResp
		var req struct {
			GroupID string `json:"groupId"`
			Limit   int    `json:"limit"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			var list []protocol.BotGroupMessage
			list, err = d.bots.ListGroupMessages(req.GroupID, req.Limit)
			out = struct {
				Messages []protocol.BotGroupMessage `json:"messages"`
			}{Messages: list}
		}
	case protocol.MsgBotGroupSendReq:
		respType = protocol.MsgBotGroupSendResp
		var req protocol.BotGroupSendRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.SendGroupMessage(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotGroupStopReq:
		respType = protocol.MsgBotGroupStopResp
		var req struct {
			GroupID string `json:"groupId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			var stopped int
			stopped, err = d.bots.StopGroup(req.GroupID)
			out = struct {
				Stopped int `json:"stopped"`
			}{Stopped: stopped}
		}
	case protocol.MsgBotGroupClearReq:
		respType = protocol.MsgBotGroupClearResp
		var req struct {
			GroupID string `json:"groupId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.ClearGroupMessages(req.GroupID)
		}
	case protocol.MsgBotGroupContinueReq:
		respType = protocol.MsgBotGroupContinueResp
		var req protocol.BotGroupContinueRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.ContinueWithBot(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBotGroupMemoryGetReq:
		respType = protocol.MsgBotGroupMemoryGetResp
		var req struct {
			GroupID string `json:"groupId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.GetGroupMemory(req.GroupID)
		}
	case protocol.MsgBotGroupMemorySetReq:
		respType = protocol.MsgBotGroupMemorySetResp
		var req protocol.BotGroupMemoryUpdateRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.SetGroupMemory(req)
		}
	case protocol.MsgBotGroupFileWriteReq:
		respType = protocol.MsgBotGroupFileWriteResp
		var req protocol.BotGroupFileWriteRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.WriteGroupFile(req)
		}
	case protocol.MsgBotGroupFileDeleteReq:
		respType = protocol.MsgBotGroupFileDeleteResp
		var req protocol.BotGroupFileDeleteRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.DeleteGroupFile(req)
		}

	case protocol.MsgBotAccessListReq:
		respType = protocol.MsgBotAccessListResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			var list []protocol.BotAccessRule
			list, err = d.bots.ListAccessRules(req.BotID)
			out = struct {
				Rules []protocol.BotAccessRule `json:"rules"`
			}{Rules: list}
		}
	case protocol.MsgBotAccessAddReq:
		respType = protocol.MsgBotAccessAddResp
		var req protocol.BotAccessRule
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.AddAccessRule(req)
		}
	case protocol.MsgBotAccessRemoveReq:
		respType = protocol.MsgBotAccessRemoveResp
		var req struct {
			RuleID string `json:"ruleId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.bots.RemoveAccessRule(req.RuleID)
		}
	case protocol.MsgBotAccessOwnerOnlyReq:
		respType = protocol.MsgBotAccessOwnerOnlyResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.bots.KeepOnlyMe(req.BotID)
		}

	case protocol.MsgBotConnectorListReq:
		respType = protocol.MsgBotConnectorListResp
		var req struct {
			BotID string `json:"botId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			var list []protocol.BotConnector
			list, err = d.bots.ListConnectors(req.BotID)
			out = struct {
				Connectors []protocol.BotConnector `json:"connectors"`
			}{Connectors: list}
		}
	case protocol.MsgBotConnectorUpsertReq:
		respType = protocol.MsgBotConnectorUpsertResp
		var req protocol.BotConnector
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.UpsertConnector(req)
		}
	case protocol.MsgBotConnectorRotateKeyReq:
		respType = protocol.MsgBotConnectorRotateKeyResp
		var req struct {
			ConnectorID string `json:"connectorId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.RotateConnectorKey(req.ConnectorID)
		}
	case protocol.MsgBotConnectorDeleteReq:
		respType = protocol.MsgBotConnectorDeleteResp
		var req struct {
			ConnectorID string `json:"connectorId"`
		}
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.bots.DeleteConnector(req.ConnectorID)
		}

	case protocol.MsgBotImportScanReq:
		respType = protocol.MsgBotImportScanResp
		var req protocol.BotImportScanRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.ScanImport(req)
		}
	case protocol.MsgBotImportApplyReq:
		respType = protocol.MsgBotImportApplyResp
		var req protocol.BotImportApplyRequest
		if err = decodeOptionalJSON(sm.Data, &req); err == nil {
			out, err = d.bots.ApplyImport(req)
		}

	default:
		return false
	}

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
