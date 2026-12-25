// Package browsertools brokers session browser_* tool commands to the UI clients that host browser tabs, ported from Paseo's server/browser-tools broker.
package browsertools

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DefaultTimeout is how long the broker waits for a browser host to answer, as Paseo's DEFAULT_BROWSER_TOOLS_TIMEOUT_MS.
const DefaultTimeout = 15 * time.Second

var (
	prefixInstance   = []byte("instance:")
	prefixConnection = []byte("connection:")
)

// HostClient is a UI connection that registered as a browser host.
type HostClient struct {
	// ConnectionID identifies the daemon connection the host registered on; responses are only accepted from it.
	ConnectionID      string
	HostKind          string
	Label             string
	InstanceID        string
	SupportedCommands []string
	Send              func(protocol.BrowserAutomationRequest) error
}

// ExecuteInput is one browser command from a session tool call.
type ExecuteInput struct {
	Command       protocol.BrowserAutomationCommand
	SessionID     string
	Cwd           string
	WorkspaceID   string
	RequestID     string
	Timeout       time.Duration
	BrowserHostID string
}

type registeredHost struct {
	client    HostClient
	target    protocol.BrowserHostTarget
	seq       int
	supported map[string]bool
}

type pendingRequest struct {
	host     *registeredHost
	remember bool
	ch       chan protocol.BrowserAutomationResponse
}

// Broker tracks registered browser hosts, tab-to-host affinity and in-flight requests.
type Broker struct {
	defaultTimeout time.Duration
	newRequestID   func() string
	hostIDKey      []byte

	mu              sync.Mutex
	seq             int
	hosts           map[string]*registeredHost
	order           []string
	pending         map[string]*pendingRequest
	hostByBrowserID map[string]string
}

func defaultRequestID() string {
	u := uuid.New()
	var buf [8 + 36]byte
	copy(buf[:8], "browser_")
	hex.Encode(buf[8:16], u[0:4])
	buf[16] = '-'
	hex.Encode(buf[17:21], u[4:6])
	buf[21] = '-'
	hex.Encode(buf[22:26], u[6:8])
	buf[26] = '-'
	hex.Encode(buf[27:31], u[8:10])
	buf[31] = '-'
	hex.Encode(buf[32:44], u[10:16])
	return string(buf[:])
}

// NewBroker creates a broker; a zero timeout uses DefaultTimeout.
func NewBroker(defaultTimeout time.Duration) *Broker {
	if defaultTimeout <= 0 {
		defaultTimeout = DefaultTimeout
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	return &Broker{
		defaultTimeout:  defaultTimeout,
		newRequestID:    defaultRequestID,
		hostIDKey:       key,
		hosts:           make(map[string]*registeredHost),
		pending:         make(map[string]*pendingRequest),
		hostByBrowserID: make(map[string]string),
	}
}

// Register adds a browser host and returns its target plus a function that removes this registration. Registering the same instance again replaces the earlier registration.
func (b *Broker) Register(client HostClient) (protocol.BrowserHostTarget, func()) {
	// The discovery ID is keyed so another connection cannot claim this window by guessing it.
	mac := hmac.New(sha256.New, b.hostIDKey)
	if client.InstanceID != "" {
		_, _ = mac.Write(prefixInstance)
		_, _ = io.WriteString(mac, client.InstanceID)
	} else {
		_, _ = mac.Write(prefixConnection)
		_, _ = io.WriteString(mac, client.ConnectionID)
	}
	var sum [sha256.Size]byte
	var hexBuf [sha256.Size * 2]byte
	hex.Encode(hexBuf[:], mac.Sum(sum[:0]))
	hostID := string(hexBuf[:])

	supported := make(map[string]bool, len(client.SupportedCommands))
	for _, c := range client.SupportedCommands {
		supported[c] = true
	}
	trimmedLabel := strings.TrimSpace(client.Label)

	b.mu.Lock()
	b.unregisterLocked(hostID, 0)
	b.seq++
	seq := b.seq
	label := trimmedLabel
	if label == "" {
		label = hostKindOrDefault(client.HostKind) + " · Connection " + strconv.Itoa(seq)
	}
	target := protocol.BrowserHostTarget{BrowserHostID: hostID, Label: label, CanOpenTabs: supported[protocol.BrowserCmdNewTab]}
	b.hosts[hostID] = &registeredHost{client: client, target: target, seq: seq, supported: supported}
	b.order = append(b.order, hostID)
	b.mu.Unlock()

	return target, func() {
		b.mu.Lock()
		b.unregisterLocked(hostID, seq)
		b.mu.Unlock()
	}
}

// UnregisterConnection removes every host registered on a closed connection.
func (b *Broker) UnregisterConnection(connectionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, h := range b.hosts {
		if h.client.ConnectionID == connectionID {
			b.unregisterLocked(id, 0)
		}
	}
}

func (b *Broker) unregisterLocked(hostID string, seq int) {
	h := b.hosts[hostID]
	if h == nil || (seq != 0 && h.seq != seq) {
		return
	}
	delete(b.hosts, hostID)
	for i, id := range b.order {
		if id == hostID {
			b.order = append(b.order[:i:i], b.order[i+1:]...)
			break
		}
	}
	for reqID, p := range b.pending {
		if p.host != h {
			continue
		}
		delete(b.pending, reqID)
		p.ch <- protocol.BrowserFailure(reqID, protocol.BrowserErrNoHost, "The browser automation host disconnected before responding.", true)
	}
}

// ListHosts returns the registered hosts in registration order.
func (b *Broker) ListHosts() []protocol.BrowserHostTarget {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]protocol.BrowserHostTarget, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, b.hosts[id].target)
	}
	return out
}

// PendingCount reports in-flight requests.
func (b *Broker) PendingCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pending)
}

// Execute validates the command, picks the host and waits for its answer. It always returns a response; failures are structured, never Go errors.
func (b *Broker) Execute(ctx context.Context, in ExecuteInput) protocol.BrowserAutomationResponse {
	reqID := in.RequestID
	if reqID == "" {
		reqID = b.newRequestID()
	}
	cmd := in.Command
	if err := protocol.ValidateBrowserCommand(&cmd); err != nil {
		return protocol.BrowserFailure(reqID, protocol.BrowserErrUnknown, "Browser automation request is invalid: "+err.Error()+".", false)
	}
	req := protocol.BrowserAutomationRequest{RequestID: reqID, SessionID: in.SessionID, Cwd: in.Cwd, WorkspaceID: in.WorkspaceID, Command: cmd}
	timeout := in.Timeout
	if timeout <= 0 {
		timeout = b.defaultTimeout
	}
	if cmd.Command == protocol.BrowserCmdListTabs {
		return b.executeListTabs(ctx, req, timeout)
	}

	b.mu.Lock()
	var host *registeredHost
	var fail *protocol.BrowserAutomationResponse
	if cmd.Command == protocol.BrowserCmdNewTab {
		host, fail = b.selectHostForNewTabLocked(reqID, in.BrowserHostID)
	} else {
		host, fail = b.selectHostForTabLocked(reqID, cmd.BrowserID)
	}
	if fail == nil {
		fail = unsupportedFailure(host, cmd.Command, reqID)
	}
	if fail != nil {
		b.mu.Unlock()
		return *fail
	}
	ch := make(chan protocol.BrowserAutomationResponse, 1)
	b.pending[req.RequestID] = &pendingRequest{host: host, remember: true, ch: ch}
	b.mu.Unlock()
	return b.sendPending(ctx, host, req, ch, timeout)
}

// Receive delivers a host's response to its waiting request. It reports false when no request from that connection is waiting.
func (b *Broker) Receive(resp protocol.BrowserAutomationResponse, connectionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pending[resp.RequestID]
	if p == nil || (connectionID != "" && p.host.client.ConnectionID != connectionID) {
		return false
	}
	delete(b.pending, resp.RequestID)
	if resp.OK && resp.Result == nil {
		resp = protocol.BrowserFailure(resp.RequestID, protocol.BrowserErrUnknown, "Browser automation response is invalid: missing result.", false)
	} else if !resp.OK && resp.Error == nil {
		resp = protocol.BrowserFailure(resp.RequestID, protocol.BrowserErrUnknown, "Browser automation response is invalid: missing error.", false)
	}
	if resp.OK {
		if p.remember {
			b.rememberLocked(p.host.target.BrowserHostID, resp.Result)
		}
		attachHost(resp.Result, p.host.target)
	}
	p.ch <- resp
	return true
}

func (b *Broker) executeListTabs(ctx context.Context, req protocol.BrowserAutomationRequest, timeout time.Duration) protocol.BrowserAutomationResponse {
	b.mu.Lock()
	n := len(b.order)
	if n == 0 {
		b.mu.Unlock()
		return noHostFailure(req.RequestID)
	}
	if n == 1 {
		h := b.hosts[b.order[0]]
		if f := unsupportedFailure(h, protocol.BrowserCmdListTabs, req.RequestID); f != nil {
			b.mu.Unlock()
			return *f
		}
		ch := make(chan protocol.BrowserAutomationResponse, 1)
		b.pending[req.RequestID] = &pendingRequest{host: h, remember: true, ch: ch}
		b.mu.Unlock()
		return b.sendPending(ctx, h, req, ch, timeout)
	}
	hosts := make([]*registeredHost, n)
	for i, id := range b.order {
		h := b.hosts[id]
		if f := unsupportedFailure(h, protocol.BrowserCmdListTabs, req.RequestID); f != nil {
			b.mu.Unlock()
			return *f
		}
		hosts[i] = h
	}
	b.mu.Unlock()

	responses := make([]protocol.BrowserAutomationResponse, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i, h := range hosts {
		go func(i int, h *registeredHost) {
			defer wg.Done()
			sub := req
			sub.RequestID = req.RequestID + ":" + h.client.ConnectionID
			responses[i] = b.send(ctx, h, sub, false, timeout)
		}(i, h)
	}
	wg.Wait()

	totalTabs := 0
	for i := range responses {
		if !responses[i].OK {
			resp := responses[i]
			resp.RequestID = req.RequestID
			return resp
		}
		totalTabs += len(responses[i].Result.Tabs)
	}

	b.mu.Lock()
	for i := range responses {
		hid := hosts[i].target.BrowserHostID
		if b.hosts[hid] == hosts[i] {
			b.rememberLocked(hid, responses[i].Result)
		}
	}
	b.mu.Unlock()

	tabs := make([]protocol.BrowserTabInfo, 0, totalTabs)
	for i := range responses {
		tabs = append(tabs, responses[i].Result.Tabs...)
	}
	return protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: protocol.BrowserCmdListTabs, Tabs: tabs})
}

func (b *Broker) selectHostForNewTabLocked(reqID, hostID string) (*registeredHost, *protocol.BrowserAutomationResponse) {
	if hostID != "" {
		if h := b.hosts[hostID]; h != nil {
			return h, nil
		}
		f := protocol.BrowserFailure(reqID, protocol.BrowserErrNoHost, "The selected browser host is not connected. Call browser_list_hosts to choose a connected host.", false)
		return nil, &f
	}
	if len(b.hosts) == 0 {
		f := noHostFailure(reqID)
		return nil, &f
	}
	var first *registeredHost
	eligibleCount := 0
	for _, id := range b.order {
		if h := b.hosts[id]; h.target.CanOpenTabs {
			if eligibleCount == 0 {
				first = h
			}
			eligibleCount++
		}
	}
	switch eligibleCount {
	case 1:
		return first, nil
	case 0:
		f := protocol.BrowserFailure(reqID, protocol.BrowserErrUnsupported, "None of the connected browser hosts support opening tabs.", false)
		return nil, &f
	}
	targets := make([]protocol.BrowserHostTarget, 0, eligibleCount)
	for _, id := range b.order {
		if h := b.hosts[id]; h.target.CanOpenTabs {
			targets = append(targets, h.target)
		}
	}
	f := protocol.BrowserFailure(reqID, protocol.BrowserErrHostAmbiguous, "Choose a browser host and retry with its browserHostId.", false)
	f.Error.BrowserHosts = targets
	return nil, &f
}

func (b *Broker) selectHostForTabLocked(reqID, browserID string) (*registeredHost, *protocol.BrowserAutomationResponse) {
	if hostID, ok := b.hostByBrowserID[browserID]; ok {
		if h := b.hosts[hostID]; h != nil {
			return h, nil
		}
		f := protocol.BrowserFailure(reqID, protocol.BrowserErrNoHost, "The app hosting browser tab "+browserID+" disconnected.", true)
		return nil, &f
	}
	if len(b.order) == 0 {
		f := noHostFailure(reqID)
		return nil, &f
	}
	if len(b.order) == 1 {
		return b.hosts[b.order[0]], nil
	}
	f := protocol.BrowserFailure(reqID, protocol.BrowserErrTabNotFound, "Browser tab "+browserID+" is not associated with a connected browser automation host. Call browser_list_tabs and use one of the returned browserId values.", false)
	return nil, &f
}

func (b *Broker) rememberLocked(hostID string, res *protocol.BrowserAutomationResult) {
	if res == nil {
		return
	}
	switch res.Command {
	case protocol.BrowserCmdListTabs:
		for _, t := range res.Tabs {
			b.hostByBrowserID[t.BrowserID] = hostID
		}
	case protocol.BrowserCmdCloseTab:
		delete(b.hostByBrowserID, res.BrowserID)
	default:
		if res.BrowserID != "" {
			b.hostByBrowserID[res.BrowserID] = hostID
		}
	}
}

func (b *Broker) send(ctx context.Context, h *registeredHost, req protocol.BrowserAutomationRequest, remember bool, timeout time.Duration) protocol.BrowserAutomationResponse {
	ch := make(chan protocol.BrowserAutomationResponse, 1)
	b.mu.Lock()
	if b.hosts[h.target.BrowserHostID] != h {
		b.mu.Unlock()
		return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrNoHost, "The browser automation host disconnected before responding.", true)
	}
	b.pending[req.RequestID] = &pendingRequest{host: h, remember: remember, ch: ch}
	b.mu.Unlock()
	return b.sendPending(ctx, h, req, ch, timeout)
}

func (b *Broker) sendPending(ctx context.Context, h *registeredHost, req protocol.BrowserAutomationRequest, ch chan protocol.BrowserAutomationResponse, timeout time.Duration) protocol.BrowserAutomationResponse {
	if err := h.client.Send(req); err != nil {
		b.mu.Lock()
		_, still := b.pending[req.RequestID]
		delete(b.pending, req.RequestID)
		b.mu.Unlock()
		if still {
			return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrUnknown, "Browser automation request failed to send: "+err.Error(), false)
		}
		return <-ch
	}

	// Fast path when the host already answered before we need a timer.
	select {
	case resp := <-ch:
		return resp
	default:
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		return resp
	case <-timer.C:
		if b.drop(req.RequestID) {
			return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrTimeout, fmt.Sprintf("The browser host did not respond within %dms. Try again or check the browser host.", timeout.Milliseconds()), true)
		}
		return <-ch
	case <-ctx.Done():
		if b.drop(req.RequestID) {
			return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrTimeout, "The browser tool call was cancelled: "+ctx.Err().Error(), true)
		}
		return <-ch
	}
}

// drop removes a pending request and reports whether it was still waiting; false means a response is already on its channel.
func (b *Broker) drop(reqID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.pending[reqID]; !ok {
		return false
	}
	delete(b.pending, reqID)
	return true
}

func attachHost(res *protocol.BrowserAutomationResult, target protocol.BrowserHostTarget) {
	switch res.Command {
	case protocol.BrowserCmdNewTab:
		t := target
		res.BrowserHost = &t
	case protocol.BrowserCmdListTabs:
		for i := range res.Tabs {
			t := target
			res.Tabs[i].BrowserHost = &t
		}
	}
}

func unsupportedFailure(h *registeredHost, command, reqID string) *protocol.BrowserAutomationResponse {
	if h == nil || h.supported[command] {
		return nil
	}
	f := protocol.BrowserFailure(reqID, protocol.BrowserErrUnsupported, fmt.Sprintf("Browser automation command %q is not supported by the %s.", command, hostKindOrDefault(h.client.HostKind)), false)
	return &f
}

func noHostFailure(reqID string) protocol.BrowserAutomationResponse {
	return protocol.BrowserFailure(reqID, protocol.BrowserErrNoHost, "No browser automation host is connected.", true)
}

func hostKindOrDefault(kind string) string {
	if k := strings.TrimSpace(kind); k != "" {
		return k
	}
	return "browser host"
}
