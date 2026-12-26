//go:build unix && !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	send := func(event, id, repository string) webhookResponse {
		body := []byte(`{"event":"` + event + `","id":"` + id + `","repository":"` + repository + `"}`)
		now := time.Now().Unix()
		name, value := schedule.SignWebhook(protocol.WebhookPresetGenericHMAC, ep.Secret, body, now)
		h := http.Header{}
		h.Set(name, value)
		h.Set(schedule.WebhookTimestampHeader(protocol.WebhookPresetGenericHMAC), strconv.FormatInt(now, 10))
		return postWebhook(t, "http://"+d.Addr()+protocol.WebhookPathPrefix+ep.ID, body, h)
	}
	deliver := func(event, id string) webhookResponse { return send(event, id, "acme/site") }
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
	// A signed payload still carries what strangers wrote, and it must not become a command.
	planted := filepath.Join(wf.Cwd, "planted")
	if r := send("deploy.finished", "evt-3", "acme/site'; touch planted; '"); r.status != http.StatusAccepted {
		t.Fatalf("workflow delivery: %+v", r)
	}
	for deadline = time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		runs, err := d.workflows.ListRuns(wf.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) == 2 && !slices.ContainsFunc(runs, func(r protocol.WorkflowRun) bool { return r.Status != "completed" }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("workflow runs: %+v", runs)
		}
	}
	if _, err := os.Stat(planted); err == nil {
		t.Fatal("a value of the payload ran as a command")
	}
	if err := d.workflows.Delete(wf.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.store.WebhookEndpoint(ep.ID); ok {
		t.Fatal("deleted workflow kept its endpoint")
	}
}

func TestWebhookLogAndTestDelivery(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d := startTestDaemon(t, t.TempDir())
	sc, err := d.schedules.Create(protocol.Schedule{
		Name: "Paid", Prompt: "Thank the customer", Provider: "demo", Cwd: t.TempDir(),
		Webhook: &protocol.ScheduleWebhookTrigger{Preset: protocol.WebhookPresetStripe, Events: []string{"invoice.paid"}},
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
	id := sc.Webhook.EndpointID
	url := "http://" + d.Addr() + protocol.WebhookPathPrefix + id
	const secret = "whsec_stripe_example"
	post := func(secret, event, delivery string) webhookResponse {
		t.Helper()
		h, body := schedule.WebhookTestDelivery(protocol.WebhookPresetStripe, secret, event, delivery, time.Now())
		return postWebhook(t, url, body, h)
	}
	last := func() protocol.HookDelivery {
		t.Helper()
		list, err := cl.WebhookLog(ctx, id)
		if err != nil || len(list) == 0 {
			t.Fatalf("log %+v %v", list, err)
		}
		return list[0]
	}

	// Until the endpoint has Stripe's secret no delivery passes, whatever signed it, and the log says why.
	if r := post(secret, "invoice.paid", "evt_0"); r.status != http.StatusUnauthorized {
		t.Fatalf("no secret yet: %+v", r)
	}
	if got := last(); got.Result != protocol.WebhookResultRefused || got.Reason != protocol.WebhookRefusedNoSecret {
		t.Fatalf("logged %+v", got)
	}
	if res, err := cl.TestWebhook(ctx, id, ""); err != nil || res.Arrived || res.Reason != protocol.WebhookRefusedNoSecret {
		t.Fatalf("test %+v %v", res, err)
	}
	if _, err := cl.WebhookSecret(ctx, id, true); err == nil {
		t.Fatal("the daemon made a secret for Stripe")
	}
	if err := cl.SetWebhookSecret(ctx, id, secret); err != nil {
		t.Fatal(err)
	}

	res, err := cl.TestWebhook(ctx, id, "")
	if err != nil || !res.Arrived || res.Event != "invoice.paid" || res.Status != http.StatusOK || res.Result != protocol.WebhookResultQueued || res.URL != url {
		t.Fatalf("test %+v %v", res, err)
	}
	if got := last(); !got.Test || got.Label() != "invoice.paid" {
		t.Fatalf("logged %+v", got)
	}
	if res, err = cl.TestWebhook(ctx, id, "charge.failed"); err != nil || res.Result != protocol.WebhookResultFiltered {
		t.Fatalf("test of another event %+v %v", res, err)
	}
	if runs, err := cl.ScheduleLogs(ctx, sc.ID, 10); err != nil || len(runs) != 0 {
		t.Fatalf("a test started something: %+v %v", runs, err)
	}

	for range 2 {
		if r := post("whsec_wrong", "sk-secretsecretsecret", "evt_1"); r.status != http.StatusUnauthorized {
			t.Fatalf("wrong secret: %+v", r)
		}
	}
	// A delivery that did not prove its sender leaves nothing of what it said.
	if got := last(); got.Reason != protocol.WebhookRefusedSignature || got.Count != 2 || got.Event != "" || got.DeliveryID != "" {
		t.Fatalf("logged %+v", got)
	}
	if r := post(secret, "invoice.paid", "evt_2"); r.status != http.StatusAccepted {
		t.Fatalf("signed: %+v", r)
	}
	if got := last(); got.Result != protocol.WebhookResultQueued || got.DeliveryID != "evt_2" || got.Status != http.StatusAccepted || got.Test {
		t.Fatalf("logged %+v", got)
	}
	if r := post(secret, "invoice.paid", "evt_2"); r.result != protocol.WebhookResultDuplicate || last().Result != protocol.WebhookResultDuplicate {
		t.Fatalf("again: %+v, logged %+v", r, last())
	}
	if _, err := d.schedules.SetPaused(sc.ID, true); err != nil {
		t.Fatal(err)
	}
	if res, err = cl.TestWebhook(ctx, id, ""); err != nil || !res.Arrived || res.Result != protocol.WebhookResultIgnored {
		t.Fatalf("test of a paused schedule %+v %v", res, err)
	}
}
