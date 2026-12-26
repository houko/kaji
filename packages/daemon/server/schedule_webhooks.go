//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Inbound webhook route for schedule and workflow triggers (Cindy's webhook-server, T3 Code's webhookRoute.ts). The route sits outside authMiddleware and the Host/Origin checks: senders cannot hold a daemon credential, and every delivery must instead carry the endpoint's signature. It is plain HTTP on the daemon's listener, so the Tailscale node, which only carries the session protocol, never serves it; it is publicly reachable only while the user keeps a tunnel of the daemon open.

// isWebhookPath reports a request for a schedule or bot webhook route; an unclean path is left to the mux, which redirects it to its clean form for a fresh check.
func isWebhookPath(p string) bool {
	if path.Clean(p) != p {
		return false
	}
	return strings.HasPrefix(p, protocol.WebhookPathPrefix) || strings.HasPrefix(p, botWebhookPathPrefix)
}

// webhookReply answers the sender with {"result": ...} or {"error": ...}.
func webhookReply(w http.ResponseWriter, status int, key, value string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{key: value})
}

// handleScheduleWebhook verifies one delivery and dispatches it to the endpoint's schedule or workflow. Order matters: an unknown endpoint, an oversized body (1 MiB, 413) or a bad signature (401) costs no rate-limit token, so unsigned traffic cannot starve a sender; signed deliveries are then admitted by token bucket (429), deduplicated by delivery id, and filtered by event.
func (d *Daemon) handleScheduleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		webhookReply(w, http.StatusMethodNotAllowed, "error", "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, protocol.WebhookPathPrefix)
	if id == "" || strings.Contains(id, "/") {
		webhookReply(w, http.StatusNotFound, "error", "unknown webhook")
		return
	}
	ep, ok, err := d.store.WebhookEndpoint(id)
	if err != nil {
		webhookReply(w, http.StatusInternalServerError, "error", "webhook lookup failed")
		return
	}
	if !ok {
		webhookReply(w, http.StatusNotFound, "error", "unknown webhook")
		return
	}
	now := time.Now()
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, schedule.WebhookMaxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			d.logRefusedWebhook(ep, protocol.WebhookRefusedTooLarge, http.StatusRequestEntityTooLarge, now)
			webhookReply(w, http.StatusRequestEntityTooLarge, "error", "request body is larger than 1 MiB")
			return
		}
		webhookReply(w, http.StatusBadRequest, "error", "could not read the request body")
		return
	}
	if err := schedule.VerifyWebhook(ep.Preset, ep.Secret, r.Header, payload, now); err != nil {
		reason := schedule.WebhookRefusal(err)
		if webhookNeedsSecret(ep) {
			reason = protocol.WebhookRefusedNoSecret
		}
		d.logRefusedWebhook(ep, reason, http.StatusUnauthorized, now)
		webhookReply(w, http.StatusUnauthorized, "error", "invalid signature")
		return
	}
	if !d.webhookAdmission.Allow(ep.ID) {
		d.logRefusedWebhook(ep, protocol.WebhookRefusedRate, http.StatusTooManyRequests, now)
		w.Header().Set("Retry-After", "60")
		webhookReply(w, http.StatusTooManyRequests, "error", "rate limit reached; retry later")
		return
	}
	ev := schedule.ExtractWebhookEvent(ep.Preset, r.Header, payload, now)
	if waiting, ok := d.webhookTests.LoadAndDelete(ev.DeliveryID); ok {
		result, err := d.dispatchWebhook(ep, ev, true)
		if err != nil {
			webhookReply(w, http.StatusInternalServerError, "error", "could not look up the target")
			return
		}
		done := webhookLogLine(ev, result, http.StatusOK, now)
		done.Test = true
		d.logWebhook(ep, done)
		waiting.(chan protocol.WebhookDelivery) <- done
		webhookReply(w, http.StatusOK, "result", result)
		return
	}
	_ = d.store.MarkWebhookDelivery(ep.ID, now)
	if schedule.IsWebhookPing(ep.Preset, ev) {
		d.logWebhook(ep, webhookLogLine(ev, protocol.WebhookResultPing, http.StatusOK, now))
		if challenge := schedule.WebhookChallenge(ep.Preset, ev, payload); challenge != "" {
			webhookReply(w, http.StatusOK, "challenge", challenge)
			return
		}
		webhookReply(w, http.StatusOK, "result", protocol.WebhookResultPing)
		return
	}
	if ev.DeliveryID != "" {
		fresh, err := d.store.ClaimWebhookDelivery(ep.ID, ev.DeliveryID, now, schedule.WebhookReceiptTTL)
		if err != nil {
			webhookReply(w, http.StatusInternalServerError, "error", "could not record the delivery")
			return
		}
		if !fresh {
			d.logWebhook(ep, webhookLogLine(ev, protocol.WebhookResultDuplicate, http.StatusOK, now))
			webhookReply(w, http.StatusOK, "result", protocol.WebhookResultDuplicate)
			return
		}
	}
	result, err := d.dispatchWebhook(ep, ev, false)
	if err != nil {
		if ev.DeliveryID != "" {
			// The sender's retry must not be taken for a duplicate of a delivery that was never accepted.
			_ = d.store.ReleaseWebhookDelivery(ep.ID, ev.DeliveryID)
		}
		refused := webhookLogLine(ev, protocol.WebhookResultRefused, http.StatusInternalServerError, now)
		refused.Reason = protocol.WebhookRefusedFailed
		if errors.Is(err, schedule.ErrTriggerQueueFull) {
			refused.Reason, refused.Status = protocol.WebhookRefusedFull, http.StatusTooManyRequests
			d.logWebhook(ep, refused)
			w.Header().Set("Retry-After", "60")
			webhookReply(w, http.StatusTooManyRequests, "error", err.Error())
			return
		}
		d.logWebhook(ep, refused)
		d.logger().Warn("webhook dispatch failed", "endpoint", ep.ID, "target", ep.TargetKind+":"+ep.TargetID, "err", err)
		webhookReply(w, http.StatusInternalServerError, "error", "could not start the run")
		return
	}
	status := http.StatusOK
	if result == protocol.WebhookResultQueued {
		status = http.StatusAccepted
	}
	d.logWebhook(ep, webhookLogLine(ev, result, status, now))
	webhookReply(w, status, "result", result)
}

// webhookNeedsSecret reports an endpoint that was not given its sender's secret yet, so no delivery can prove itself.
func webhookNeedsSecret(ep store.WebhookEndpoint) bool {
	return protocol.WebhookSenderSecret(ep.Preset) && !ep.Revealed
}

func webhookLogLine(ev protocol.ScheduleRunTrigger, result string, status int, now time.Time) protocol.WebhookDelivery {
	return protocol.WebhookDelivery{ReceivedAt: now.UTC(), Result: result, Status: status, Event: ev.Event, Action: ev.Action, Repository: ev.Repository, Number: ev.Number, DeliveryID: ev.DeliveryID}
}

// logWebhook adds a delivery to the endpoint's log and tells the clients that show its schedule.
func (d *Daemon) logWebhook(ep store.WebhookEndpoint, line protocol.WebhookDelivery) {
	if err := d.store.AddWebhookLog(ep.ID, line); err != nil {
		d.logger().Warn("webhook delivery not logged", "endpoint", ep.ID, "err", err)
		return
	}
	if ep.TargetKind != protocol.WebhookTargetSchedule {
		return
	}
	if sc, ok, err := d.store.GetSchedule(ep.TargetID); err == nil && ok {
		d.broadcastSessionEvent(protocol.MsgScheduleUpdateEvent, sc)
	}
}

// logRefusedWebhook logs a delivery that did not prove its sender. Nothing it says about itself is kept, and past a rate the refusals are not written down, so that unsigned traffic can neither fill the log with its text nor keep the disk busy.
func (d *Daemon) logRefusedWebhook(ep store.WebhookEndpoint, reason string, status int, now time.Time) {
	if d.webhookRefusals.Allow(ep.ID) {
		d.logWebhook(ep, protocol.WebhookDelivery{ReceivedAt: now.UTC(), Result: protocol.WebhookResultRefused, Reason: reason, Status: status})
	}
}

// webhookTestTimeout bounds a test delivery's way out and back.
const webhookTestTimeout = 10 * time.Second

// testWebhook posts a signed delivery to the endpoint's own URL, through the tunnel when one is open, and says what a real one would have done. The receiving side knows it by its random delivery id and starts nothing.
func (d *Daemon) testWebhook(ctx context.Context, req protocol.WebhookTestRequest) (protocol.WebhookTest, error) {
	ep, ok, err := d.store.WebhookEndpoint(req.EndpointID)
	if err != nil {
		return protocol.WebhookTest{}, err
	}
	if !ok {
		return protocol.WebhookTest{}, errors.New("webhook endpoint not found")
	}
	filters, err := d.webhookFilters(ep)
	if err != nil {
		return protocol.WebhookTest{}, err
	}
	out := protocol.WebhookTest{Event: strings.TrimSpace(req.Event)}
	if out.Event == "" {
		out.Event = schedule.WebhookTestEvent(ep.Preset, filters)
	}
	local, public := d.webhookBaseURLs()
	info := buildWebhookEndpointInfo(ep, local, public)
	out.URL = info.URL()
	if webhookNeedsSecret(ep) {
		out.Result, out.Reason = protocol.WebhookResultRefused, protocol.WebhookRefusedNoSecret
		return out, nil
	}
	id := schedule.NewTestDeliveryID()
	header, payload := schedule.WebhookTestDelivery(ep.Preset, ep.Secret, out.Event, id, time.Now())
	arrived := make(chan protocol.WebhookDelivery, 1)
	d.webhookTests.Store(id, arrived)
	defer d.webhookTests.Delete(id)
	ctx, cancel := context.WithTimeout(ctx, webhookTestTimeout)
	defer cancel()
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, out.URL, bytes.NewReader(payload))
	if err != nil {
		return protocol.WebhookTest{}, err
	}
	post.Header = header
	// A redirect is not followed: a sender would not either, and the signature is for this address only.
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(post)
	if err != nil {
		out.Error = err.Error()
	} else {
		out.Status = resp.StatusCode
		_ = resp.Body.Close()
	}
	select {
	case line := <-arrived:
		out.Arrived, out.Result, out.Reason = true, line.Result, line.Reason
	default:
	}
	return out, nil
}

// webhookFilters returns the events the endpoint's target accepts.
func (d *Daemon) webhookFilters(ep store.WebhookEndpoint) ([]string, error) {
	switch ep.TargetKind {
	case protocol.WebhookTargetSchedule:
		sc, ok, err := d.store.GetSchedule(ep.TargetID)
		if err == nil && ok && sc.Webhook != nil {
			return sc.Webhook.Events, nil
		}
		return nil, err
	case protocol.WebhookTargetWorkflow:
		wf, _, err := d.store.GetWorkflow(ep.TargetID)
		_, events, _ := protocol.ParseWorkflowWebhookTrigger(wf.Trigger)
		return events, err
	}
	return nil, nil
}

// dispatchWebhook hands a verified event to the schedule or workflow the endpoint targets and returns its outcome; preview only tells the outcome.
func (d *Daemon) dispatchWebhook(ep store.WebhookEndpoint, ev protocol.ScheduleRunTrigger, preview bool) (string, error) {
	switch ep.TargetKind {
	case protocol.WebhookTargetSchedule:
		if preview {
			return d.schedules.PreviewWebhook(ep.TargetID, ev)
		}
		return d.schedules.TriggerWebhook(ep.TargetID, ev)
	case protocol.WebhookTargetWorkflow:
		wf, ok, err := d.store.GetWorkflow(ep.TargetID)
		if err != nil {
			return "", err
		}
		if !ok {
			return protocol.WebhookResultIgnored, nil
		}
		_, events, isWebhook := protocol.ParseWorkflowWebhookTrigger(wf.Trigger)
		if !isWebhook {
			return protocol.WebhookResultIgnored, nil
		}
		if !protocol.WebhookEventMatches(events, ev.Event, ev.Action) {
			return protocol.WebhookResultFiltered, nil
		}
		if preview {
			return protocol.WebhookResultQueued, nil
		}
		if _, err := d.workflows.Run(wf.ID, "", schedule.WorkflowTriggerVariables(ev)); err != nil {
			return "", err
		}
		return protocol.WebhookResultQueued, nil
	}
	return protocol.WebhookResultIgnored, nil
}

// webhookBaseURLs returns the daemon's local base URL and, while a tunnel of the daemon is running, its public one.
func (d *Daemon) webhookBaseURLs() (local, public string) {
	local = "http://" + d.listenAddr
	if d.tunnels == nil {
		return local, ""
	}
	for _, st := range d.tunnels.Status() {
		if st.Running && st.PublicURL != "" && d.forwardsToDaemon(st.LocalAddr) {
			return local, strings.TrimRight(st.PublicURL, "/")
		}
	}
	return local, ""
}

// webhookEndpoints lists every inbound endpoint with its target's name, event filters and URLs.
func (d *Daemon) webhookEndpoints() ([]protocol.WebhookEndpoint, error) {
	stored, err := d.store.ListWebhookEndpoints()
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return []protocol.WebhookEndpoint{}, nil
	}
	hasSchedules := false
	for i := range stored {
		if stored[i].TargetKind == protocol.WebhookTargetSchedule {
			hasSchedules = true
			break
		}
	}
	var byID map[string]protocol.Schedule
	if hasSchedules {
		schedules, err := d.store.ListSchedules()
		if err != nil {
			return nil, err
		}
		byID = make(map[string]protocol.Schedule, len(schedules))
		for _, sc := range schedules {
			byID[sc.ID] = sc
		}
	}
	local, public := d.webhookBaseURLs()
	out := make([]protocol.WebhookEndpoint, 0, len(stored))
	for _, e := range stored {
		info := buildWebhookEndpointInfo(e, local, public)
		switch e.TargetKind {
		case protocol.WebhookTargetSchedule:
			if sc, ok := byID[e.TargetID]; ok {
				info.TargetName = sc.Name
				if sc.Webhook != nil {
					info.Events = sc.Webhook.Events
				}
			}
		case protocol.WebhookTargetWorkflow:
			if wf, ok, err := d.store.GetWorkflow(e.TargetID); err == nil && ok {
				info.TargetName = wf.Name
				_, info.Events, _ = protocol.ParseWorkflowWebhookTrigger(wf.Trigger)
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func buildWebhookEndpointInfo(e store.WebhookEndpoint, local, public string) protocol.WebhookEndpoint {
	info := protocol.WebhookEndpoint{
		ID:             e.ID,
		TargetKind:     e.TargetKind,
		TargetID:       e.TargetID,
		Preset:         e.Preset,
		Path:           protocol.WebhookPathPrefix + e.ID,
		SecretRevealed: e.Revealed,
		CreatedAt:      e.CreatedAt,
	}
	info.LocalURL = local + info.Path
	if public != "" {
		info.PublicURL = public + info.Path
	}
	if !e.LastDeliveryAt.IsZero() {
		last := e.LastDeliveryAt
		info.LastDeliveryAt = &last
	}
	return info
}

// scheduleWebhookEndpoint returns the endpoint of one schedule, for inspect_schedule.
func (d *Daemon) scheduleWebhookEndpoint(scheduleID string) (protocol.WebhookEndpoint, bool, error) {
	e, ok, err := d.store.WebhookEndpointFor(protocol.WebhookTargetSchedule, scheduleID)
	if err != nil || !ok {
		return protocol.WebhookEndpoint{}, false, err
	}
	local, public := d.webhookBaseURLs()
	info := buildWebhookEndpointInfo(e, local, public)
	if sc, ok, err := d.store.GetSchedule(scheduleID); err == nil && ok {
		info.TargetName = sc.Name
		if sc.Webhook != nil {
			info.Events = sc.Webhook.Events
		}
	}
	return info, true, nil
}

// setWebhookSecret stores the secret an endpoint's sender made.
func (d *Daemon) setWebhookSecret(req protocol.WebhookSecretRequest) error {
	ep, ok, err := d.store.WebhookEndpoint(req.EndpointID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("webhook endpoint not found")
	}
	secret := strings.TrimSpace(req.Secret)
	if err := schedule.CheckSenderSecret(ep.Preset, secret); err != nil {
		return err
	}
	return d.store.SetWebhookSecret(ep.ID, secret)
}

// handleScheduleWebhookRPC serves the webhook endpoint list, the secrets, the delivery log and test deliveries.
func (d *Daemon) handleScheduleWebhookRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgScheduleHooksReq:
		list, err := d.webhookEndpoints()
		d.sendSessionReply(client, protocol.MsgScheduleHooksResp, sm.RequestID, list, err)
		return true

	case protocol.MsgScheduleHookSecretReq:
		var req protocol.WebhookSecretRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgScheduleHookSecretResp, sm.RequestID, nil, err)
			return true
		}
		if req.Secret != "" {
			d.sendSessionReply(client, protocol.MsgScheduleHookSecretResp, sm.RequestID, protocol.WebhookSecret{EndpointID: req.EndpointID}, d.setWebhookSecret(req))
			return true
		}
		secret, err := d.store.RevealWebhookSecret(req.EndpointID, req.Rotate)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgScheduleHookSecretResp, sm.RequestID, nil, fmt.Errorf("webhook %s: %w", req.EndpointID, err))
			return true
		}
		d.sendSessionReply(client, protocol.MsgScheduleHookSecretResp, sm.RequestID, protocol.WebhookSecret{EndpointID: req.EndpointID, Secret: secret}, nil)
		return true

	case protocol.MsgScheduleHookLogReq:
		var req protocol.WebhookEndpointRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgScheduleHookLogResp, sm.RequestID, nil, err)
			return true
		}
		list, err := d.store.WebhookLog(req.EndpointID, time.Now())
		d.sendSessionReply(client, protocol.MsgScheduleHookLogResp, sm.RequestID, list, err)
		return true

	case protocol.MsgScheduleHookTestReq:
		var req protocol.WebhookTestRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgScheduleHookTestResp, sm.RequestID, nil, err)
			return true
		}
		// The delivery goes out and comes back through this daemon, so it does not hold up the client's other requests.
		go func() {
			out, err := d.testWebhook(context.Background(), req)
			d.sendSessionReply(client, protocol.MsgScheduleHookTestResp, sm.RequestID, out, err)
		}()
		return true
	}
	return false
}
