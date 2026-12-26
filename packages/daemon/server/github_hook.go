//go:build !js

package server

import (
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// gitHubHookMaxBody has room for a push of many commits. GitHub itself stops at 25 MB.
	gitHubHookMaxBody = 4 << 20
	// gitHubHookRefusedEvery is how often refused deliveries are logged. Anyone can cause them.
	gitHubHookRefusedEvery = time.Minute
)

// gitHubHook receives GitHub's webhooks on pull_request_events.webhook.listen. The port is open to the internet, so it has this one route and nothing of the daemon, and a delivery counts for nothing before its signature is checked.
type gitHubHook struct {
	d *Daemon
	// deliver takes what is signed.
	deliver func(event string, payload []byte) (bool, error)

	mu      sync.Mutex
	addr    string // as configured
	srv     *http.Server
	err     error
	refused time.Time
}

// sync opens addr, or closes the port when it is empty, and reports whether the port was opened just now and whether it is open. It is called again and again, because a daemon being replaced still holds the port for a while.
func (h *gitHubHook) sync(addr string) (opened, open bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if addr != h.addr {
		h.closeLocked()
		h.addr = addr
	}
	if addr == "" || h.srv != nil {
		return false, h.srv != nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if h.err == nil || h.err.Error() != err.Error() {
			h.d.logger().Warn("GitHub webhook: listen failed; trying again", "addr", addr, "error", err)
		}
		h.err = err
		return false, false
	}
	mux := http.NewServeMux()
	mux.Handle("POST "+protocol.GitHubHookPath, h)
	h.err = nil
	h.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	go func(srv *http.Server) { _ = srv.Serve(ln) }(h.srv)
	h.d.logger().Info("GitHub webhook listening", "addr", ln.Addr().String())
	return true, true
}

func (h *gitHubHook) close() { h.sync("") }

func (h *gitHubHook) closeLocked() {
	if h.srv != nil {
		_ = h.srv.Close()
	}
	h.srv, h.err = nil, nil
}

// status is nil without a configured address.
func (h *gitHubHook) status() *protocol.GitHubHookStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.addr == "" {
		return nil
	}
	st := &protocol.GitHubHookStatus{Listen: h.addr}
	if h.err != nil {
		st.Error = h.err.Error()
	}
	return st
}

// ServeHTTP answers after the events of a delivery are saved, so what GitHub shows as delivered is not lost.
func (h *gitHubHook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Hub-Signature-256") == "" {
		h.refuse(w, r)
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gitHubHookMaxBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			webhookReply(w, http.StatusRequestEntityTooLarge, "error", "request body is larger than 4 MiB")
			return
		}
		webhookReply(w, http.StatusBadRequest, "error", "could not read the request body")
		return
	}
	secret := h.d.cfgMgr.Config().PullRequestEvents.Webhook.Secret
	if err := schedule.VerifyWebhook(protocol.WebhookPresetGitHub, secret, r.Header, payload, time.Now()); err != nil {
		h.refuse(w, r)
		return
	}
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		webhookReply(w, http.StatusUnsupportedMediaType, "error", "set the content type of the webhook to application/json")
		return
	}
	event := r.Header.Get("X-GitHub-Event")
	if event == "ping" {
		webhookReply(w, http.StatusOK, "result", protocol.WebhookResultPing)
		return
	}
	used, err := h.deliver(event, payload)
	switch {
	case err != nil:
		h.d.logger().Warn("GitHub webhook: delivery not understood", "event", event, "delivery", r.Header.Get("X-GitHub-Delivery"), "error", err)
		webhookReply(w, http.StatusUnprocessableEntity, "error", "could not use the delivery")
	case !used:
		webhookReply(w, http.StatusOK, "result", protocol.WebhookResultIgnored)
	default:
		webhookReply(w, http.StatusOK, "result", "accepted")
	}
}

func (h *gitHubHook) refuse(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	log := time.Since(h.refused) > gitHubHookRefusedEvery
	if log {
		h.refused = time.Now()
	}
	h.mu.Unlock()
	if log {
		h.d.logger().Warn("GitHub webhook: refused a delivery without a valid signature", "remote", remoteHost(r))
	}
	webhookReply(w, http.StatusUnauthorized, "error", "invalid signature")
}
