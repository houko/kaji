//go:build !js

package server

import (
	"bytes"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const hookSecret = "a secret that only GitHub has"

// postHook delivers payload as GitHub does and returns the status code.
func postHook(t *testing.T, url, secret, event string, payload []byte, header ...string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	if secret != "" {
		req.Header.Set(schedule.SignWebhook(protocol.WebhookPresetGitHub, secret, payload, 0))
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// What GitHub delivers with a valid signature reaches the webhook of the control center, and nothing else does.
func TestGitHubDeliveriesReachTheControlCenter(t *testing.T) {
	isolateGit(t)
	gh := githubtest.New(t)
	centerURL, events := hookReceiver(t)
	addr := freeAddr(t, "127.0.0.1")
	d := startOnGitHub(t, gh, t.TempDir(), "control_center:\n  enabled: true\n  webhook_url: "+centerURL+"\npull_request_events:\n  webhook:\n    listen: "+addr+"\n    secret: "+hookSecret+"\n")
	d.signIn(t, t.Context(), gh)
	id := sessionOn(t, d.cl, "feat/x")
	status := func() protocol.ControlStatus {
		st, err := d.cl.ControlStatus(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	waitFor(t, 30*time.Second, "the repository to be read and the port to be open", func() bool {
		st := status()
		return len(st.Repositories) == 1 && st.Repositories[0].ReadAt != nil && st.GitHubHook != nil && st.GitHubHook.Error == ""
	})
	url := "http://" + addr + protocol.GitHubHookPath
	pull := appPull(713, "feat/x", "open")
	gh.SetPull(pull)
	opened := githubtest.Delivery("opened", pull)

	for name, got := range map[string]int{
		"no signature":      postHook(t, url, "", "pull_request", opened),
		"another secret":    postHook(t, url, "guessed", "pull_request", opened),
		"a changed payload": postHook(t, url, "", "pull_request", opened, "X-Hub-Signature-256", signature(append(opened, ' '))),
		"SHA-1 only":        postHook(t, url, "", "pull_request", opened, "X-Hub-Signature", "sha1=da39a3ee5e6b4b0d3255bfef95601890afd80709"),
	} {
		if got != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, got)
		}
	}
	if got := postHook(t, url, hookSecret, "pull_request", opened, "Content-Type", "application/x-www-form-urlencoded"); got != http.StatusUnsupportedMediaType {
		t.Errorf("a form: %d", got)
	}
	if got := postHook(t, url, hookSecret, "push", bytes.Repeat([]byte(" "), gitHubHookMaxBody+1)); got != http.StatusRequestEntityTooLarge {
		t.Errorf("a huge body: %d", got)
	}
	if got := postHook(t, url, hookSecret, "ping", []byte(`{"zen":"Design for failure."}`)); got != http.StatusOK {
		t.Errorf("ping: %d", got)
	}
	for _, path := range []string{"/", protocol.ControlPath, protocol.FleetDataPath, "/ws", protocol.WebhookPathPrefix + "x"} {
		if got := postHook(t, "http://"+addr+path, hookSecret, "ping", []byte(`{}`)); got != http.StatusNotFound {
			t.Errorf("%s on the open port: %d, want 404", path, got)
		}
	}
	if st := status(); st.Repositories[0].DeliveredAt != nil {
		t.Errorf("repository = %+v, want no delivery yet", st.Repositories[0])
	}

	isPull := func(ev protocol.HookEvent) bool { return strings.HasPrefix(ev.Type, "pr.") }
	next := func(typ string) protocol.HookEvent {
		t.Helper()
		ev := nextControlEvent(t, events, typ, isPull)
		if ev.Type != typ || ev.PullRequest == nil || ev.PullRequest.Number != 713 || ev.Session == nil || ev.Session.ID != id {
			t.Fatalf("event = %+v, want %s of session %s", ev, typ, id)
		}
		return ev
	}
	if got := postHook(t, url, hookSecret, "pull_request", opened); got != http.StatusOK {
		t.Fatalf("opened: %d", got)
	}
	next(protocol.HookPROpened)
	pull.Conflict = true
	gh.SetPull(pull)
	postHook(t, url, hookSecret, "push", []byte(`{"ref":"refs/heads/main","repository":{"full_name":"acme/app"}}`))
	next(protocol.HookPRConflict)
	gh.SetChecks(pull.SHA, githubtest.Check{Name: "test", Conclusion: "failure", At: time.Now().UTC().Add(time.Second)})
	postHook(t, url, hookSecret, "check_run", []byte(`{"action":"completed","check_run":{"head_sha":"sha-feat/x"},"repository":{"full_name":"acme/app"}}`))
	if ev := next(protocol.HookPRChecksFailed); len(ev.PullRequest.FailedChecks) != 1 {
		t.Errorf("failed checks = %+v", ev.PullRequest.FailedChecks)
	}
	merged := appPull(713, "feat/x", "merged")
	gh.SetPull(merged)
	postHook(t, url, hookSecret, "pull_request", githubtest.Delivery("closed", merged))
	next(protocol.HookPRMerged)

	if _, err := d.cfgMgr.SetConfigValue("pull_request_events.webhook.listen", ""); err != nil {
		t.Fatal(err)
	}
	// A sync that read the settings before this change can open the port once more.
	waitFor(t, 30*time.Second, "the port to close without a configured address", func() bool {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			conn.Close()
		}
		return err != nil && d.pulls.hook.status() == nil
	})
}

func signature(payload []byte) string {
	_, v := schedule.SignWebhook(protocol.WebhookPresetGitHub, hookSecret, payload, 0)
	return v
}

// The port can be taken for a while by the daemon that is being replaced.
func TestGitHubHookWaitsForItsPort(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &gitHubHook{d: d}
	t.Cleanup(h.close)
	addr := ln.Addr().String()
	if opened, open := h.sync(addr); opened || open || h.status().Error == "" {
		t.Errorf("a taken port: opened %v, open %v, %+v", opened, open, h.status())
	}
	ln.Close()
	if opened, open := h.sync(addr); !opened || !open || h.status().Error != "" {
		t.Errorf("a free port: opened %v, open %v, %+v", opened, open, h.status())
	}
	if opened, open := h.sync(addr); opened || !open {
		t.Errorf("an open port: opened %v, open %v", opened, open)
	}
}
