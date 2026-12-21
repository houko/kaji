//go:build unix && !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type webhookResponse struct {
	status int
	result string
	header http.Header
}

func postWebhook(t *testing.T, url string, payload []byte, h http.Header) webhookResponse {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range h {
		req.Header[k] = v
	}
	if host := h.Get("Host"); host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return webhookResponse{status: resp.StatusCode, result: out["result"], header: resp.Header}
}

func githubDelivery(secret, delivery, event string, payload []byte) http.Header {
	h := http.Header{}
	name, value := schedule.SignWebhook(protocol.WebhookPresetGitHub, secret, payload, 0)
	h.Set(name, value)
	h.Set("X-GitHub-Event", event)
	if delivery != "" {
		h.Set("X-GitHub-Delivery", delivery)
	}
	return h
}

func TestScheduleWebhookRoute(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d := startTestDaemon(t, t.TempDir())
	sc, err := d.schedules.Create(protocol.Schedule{
		Name: "PR opened", Prompt: "Review the new pull request", Provider: "demo", Cwd: t.TempDir(),
		Webhook: &protocol.ScheduleWebhookTrigger{Preset: protocol.WebhookPresetGitHub, Events: []string{"pull_request.opened"}},
		PreRun:  &protocol.ScheduleHook{Command: "exit 2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	hooks, err := cl.ScheduleHooks(ctx)
	if err != nil || len(hooks) != 1 {
		t.Fatalf("hooks: %+v %v", hooks, err)
	}
	ep := hooks[0]
	if ep.ID != sc.Webhook.EndpointID || ep.TargetName != "PR opened" || ep.LocalURL != "http://"+d.Addr()+protocol.WebhookPathPrefix+ep.ID || ep.SecretRevealed || ep.PublicURL != "" {
		t.Fatalf("endpoint: %+v", ep)
	}
	secret, err := cl.WebhookSecret(ctx, ep.ID, false)
	if err != nil || secret.Secret == "" {
		t.Fatalf("reveal: %+v %v", secret, err)
	}
	if _, err := cl.WebhookSecret(ctx, ep.ID, false); err == nil {
		t.Fatal("secret revealed twice")
	}
	url := ep.LocalURL
	opened := []byte(`{"action":"opened","number":5,"pull_request":{"number":5,"head":{"sha":"abc"}},"repository":{"full_name":"acme/widgets"},"sender":{"login":"octocat"}}`)

	if r := postWebhook(t, url, opened, http.Header{"X-Github-Event": {"pull_request"}}); r.status != http.StatusUnauthorized {
		t.Fatalf("unsigned: %+v", r)
	}
	if r := postWebhook(t, url, opened, githubDelivery("not-the-secret", "d1", "pull_request", opened)); r.status != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %+v", r)
	}
	// Senders arrive under any Host (a tunnel's) and are no browser page: the Host and Origin checks do not apply to this route.
	h := githubDelivery(secret.Secret, "d1", "pull_request", opened)
	h.Set("Host", "hooks.example.test")
	h.Set("Origin", "https://sender.example")
	if r := postWebhook(t, url, opened, h); r.status != http.StatusAccepted || r.result != protocol.WebhookResultQueued {
		t.Fatalf("signed delivery: %+v", r)
	}
	if r := postWebhook(t, url, opened, githubDelivery(secret.Secret, "d1", "pull_request", opened)); r.status != http.StatusOK || r.result != protocol.WebhookResultDuplicate {
		t.Fatalf("redelivery: %+v", r)
	}
	closed := bytes.Replace(opened, []byte(`"opened"`), []byte(`"closed"`), 1)
	if r := postWebhook(t, url, closed, githubDelivery(secret.Secret, "d2", "pull_request", closed)); r.status != http.StatusOK || r.result != protocol.WebhookResultFiltered {
		t.Fatalf("filtered event: %+v", r)
	}
	if r := postWebhook(t, url, []byte(`{"zen":"hi"}`), githubDelivery(secret.Secret, "d3", "ping", []byte(`{"zen":"hi"}`))); r.status != http.StatusOK || r.result != protocol.WebhookResultPing {
		t.Fatalf("ping: %+v", r)
	}
	big := []byte(`{"pad":"` + strings.Repeat("x", schedule.WebhookMaxBody) + `"}`)
	if r := postWebhook(t, url, big, githubDelivery(secret.Secret, "d4", "pull_request", big)); r.status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %+v", r)
	}
	if r := postWebhook(t, "http://"+d.Addr()+protocol.WebhookPathPrefix+"wh-unknown", opened, githubDelivery(secret.Secret, "d5", "pull_request", opened)); r.status != http.StatusNotFound {
		t.Fatalf("unknown endpoint: %+v", r)
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", resp.StatusCode)
	}
	// The Host check still guards every other route.
	req, _ := http.NewRequest(http.MethodGet, "http://"+d.Addr()+"/health", nil)
	req.Host = "hooks.example.test"
	if resp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign Host on /health: %d", resp.StatusCode)
	}

	// The accepted delivery ran with its flat metadata and nothing else.
	var runs []protocol.ScheduleRun
	deadline := time.Now().Add(20 * time.Second)
	for {
		runs, err = cl.ScheduleLogs(ctx, sc.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) == 1 && runs[0].Status != protocol.ScheduleRunRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runs: %+v", runs)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if tr := runs[0].Trigger; tr == nil || tr.Name() != "pull_request.opened" || tr.Repository != "acme/widgets" || tr.Number != 5 || tr.Sender != "octocat" || tr.DeliveryID != "d1" {
		t.Fatalf("run trigger: %+v", runs[0].Trigger)
	}

	// Signed deliveries past 60 a minute are refused with 429 until the bucket refills.
	limited := false
	for i := 0; i < schedule.WebhookEndpointPerMinute+1 && !limited; i++ {
		r := postWebhook(t, url, closed, githubDelivery(secret.Secret, "rl-"+strconv.Itoa(i), "pull_request", closed))
		limited = r.status == http.StatusTooManyRequests && r.header.Get("Retry-After") != ""
	}
	if !limited {
		t.Fatal("rate limit never applied")
	}
}

func TestWorkflowWebhookTrigger(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	wf, err := d.workflows.Save(protocol.WorkflowSpec{
		Name:    "Deploy check",
		Cwd:     t.TempDir(),
		Trigger: "webhook:generic-hmac:deploy.finished",
		Steps:   []protocol.WorkflowStep{{ID: "note", Kind: "shell", Command: "printf '%s' '{{webhook_repository}}'"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.workflows.Save(protocol.WorkflowSpec{Name: "bad", Trigger: "webhook:nope", Steps: []protocol.WorkflowStep{{ID: "s", Kind: "shell", Command: "true"}}}); err == nil {
		t.Fatal("unknown webhook preset accepted")
	}
	ep, ok, err := d.store.WebhookEndpointFor(protocol.WebhookTargetWorkflow, wf.ID)
	if err != nil || !ok || ep.Preset != protocol.WebhookPresetGenericHMAC {
		t.Fatalf("workflow endpoint: %+v %v %v", ep, ok, err)
	}
	deliver := func(event, id string) webhookResponse {
		body := []byte(`{"event":"` + event + `","id":"` + id + `","repository":"acme/site"}`)
		now := time.Now().Unix()
		name, value := schedule.SignWebhook(protocol.WebhookPresetGenericHMAC, ep.Secret, body, now)
		h := http.Header{}
		h.Set(name, value)
		h.Set(schedule.WebhookTimestampHeader(protocol.WebhookPresetGenericHMAC), strconv.FormatInt(now, 10))
		return postWebhook(t, "http://"+d.Addr()+protocol.WebhookPathPrefix+ep.ID, body, h)
	}
	if r := deliver("deploy.started", "evt-1"); r.result != protocol.WebhookResultFiltered {
		t.Fatalf("filtered workflow event: %+v", r)
	}
	if r := deliver("deploy.finished", "evt-2"); r.status != http.StatusAccepted {
		t.Fatalf("workflow delivery: %+v", r)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		runs, err := d.workflows.ListRuns(wf.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) == 1 && runs[0].Status == "completed" {
			if out := runs[0].Steps[0].Output; out != "acme/site" {
				t.Fatalf("step output %q", out)
			}
			if !strings.Contains(runs[0].Variables["webhook"], "untrusted data") {
				t.Fatalf("framed variable: %q", runs[0].Variables["webhook"])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("workflow runs: %+v", runs)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := d.workflows.Delete(wf.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.store.WebhookEndpoint(ep.ID); ok {
		t.Fatal("deleted workflow kept its endpoint")
	}
}
