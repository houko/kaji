//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// Codex 0.156 removed thread/rollback; from then on a rewind forks the thread before the first removed turn instead.
var codexThreadRollbackRemoved = [3]int{0, 156, 0}

// RewindConversation rewinds a Codex thread over `codex app-server`, as Paseo's providers/codex/rewind.ts does. Legacy threads on servers that still have thread/rollback are forked and the fork rolled back, so the old thread stays recoverable with `codex resume <old id>`. Paginated threads, and servers without rollback, fork the thread before the first removed turn. Codex rewinds are chat only: Kaji restores files from its own git checkpoint.
func (c *CodexProvider) RewindConversation(ctx context.Context, req RewindRequest) (*protocol.AgentPersistenceHandle, error) {
	if req.Session == nil || strings.TrimSpace(req.Session.SessionID) == "" {
		return nil, ErrRewindUnsupported
	}
	if req.DropTurns <= 0 {
		return req.Session, nil
	}
	bin, prefix, ok := req.Launch.resolve(c.conf.BinaryPath, "codex")
	if !ok {
		return nil, errors.New("codex CLI not found on PATH")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(prefix, "app-server")...)
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start codex app-server: %w", err)
	}
	client := newCodexRPCClient(stdin, stdout)
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	initRaw, err := client.call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{"name": "kaji", "version": "0.1.0"},
	})
	if err != nil {
		return nil, err
	}
	_ = client.notify("initialized")
	var initResp struct {
		UserAgent string `json:"userAgent"`
	}
	_ = json.Unmarshal(initRaw, &initResp)

	threadID, err := rewindCodexThread(ctx, client, codexRewindInput{
		ThreadID:          req.Session.SessionID,
		Cwd:               req.Cwd,
		Model:             req.Model,
		DropTurns:         req.DropTurns,
		RollbackAvailable: !codexVersionAtLeast(initResp.UserAgent, codexThreadRollbackRemoved),
	})
	if err != nil {
		return nil, err
	}
	return &protocol.AgentPersistenceHandle{Provider: "codex", SessionID: threadID}, nil
}

type codexCaller interface {
	call(ctx context.Context, method string, params any) (json.RawMessage, error)
}

type codexRewindInput struct {
	ThreadID          string
	Cwd               string
	Model             string
	DropTurns         int
	RollbackAvailable bool
}

type codexThreadResponse struct {
	Thread struct {
		ID          string `json:"id"`
		HistoryMode string `json:"historyMode"`
		Turns       []struct {
			ID string `json:"id"`
		} `json:"turns"`
	} `json:"thread"`
}

// rewindCodexThread returns the id of the thread that continues the conversation without its last DropTurns turns.
func rewindCodexThread(ctx context.Context, rpc codexCaller, in codexRewindInput) (string, error) {
	// Codex builds before 0.143 report no history mode; their threads are legacy. A build that rejects thread/read is older still.
	historyMode := "legacy"
	if raw, err := rpc.call(ctx, "thread/read", map[string]any{"threadId": in.ThreadID, "includeTurns": false}); err == nil {
		var meta codexThreadResponse
		if json.Unmarshal(raw, &meta) == nil && meta.Thread.HistoryMode != "" {
			historyMode = meta.Thread.HistoryMode
		}
	}

	// Codex does not carry the parent thread's config into a fork; without the model the fork falls back to the default model provider.
	forkParams := map[string]any{
		"threadId":               in.ThreadID,
		"excludeTurns":           true,
		"persistExtendedHistory": true,
	}
	if in.Cwd != "" {
		forkParams["cwd"] = in.Cwd
	}
	if in.Model != "" {
		forkParams["model"] = in.Model
	}

	if in.RollbackAvailable && historyMode != "paginated" {
		forked, err := codexThreadCall(ctx, rpc, "thread/fork", forkParams)
		if err != nil {
			return "", err
		}
		rolled, err := codexThreadCall(ctx, rpc, "thread/rollback", map[string]any{
			"threadId": forked.Thread.ID,
			"numTurns": in.DropTurns,
		})
		if err != nil {
			return "", err
		}
		return rolled.Thread.ID, nil
	}

	turnID, err := codexFirstDroppedTurn(ctx, rpc, in.ThreadID, historyMode, in.DropTurns)
	if err != nil {
		return "", err
	}
	forkParams["beforeTurnId"] = turnID
	forked, err := codexThreadCall(ctx, rpc, "thread/fork", forkParams)
	if err != nil {
		return "", err
	}
	return forked.Thread.ID, nil
}

// codexFirstDroppedTurn returns the id of the earliest of the thread's last dropTurns turns.
func codexFirstDroppedTurn(ctx context.Context, rpc codexCaller, threadID, historyMode string, dropTurns int) (string, error) {
	var ids []string
	if historyMode == "paginated" {
		raw, err := rpc.call(ctx, "thread/turns/list", map[string]any{
			"threadId":      threadID,
			"limit":         dropTurns,
			"sortDirection": "desc",
			"itemsView":     "notLoaded",
		})
		if err != nil {
			return "", err
		}
		var page struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return "", fmt.Errorf("codex thread/turns/list: %w", err)
		}
		// Newest first, so the earliest dropped turn is the last one listed.
		for i := len(page.Data) - 1; i >= 0; i-- {
			ids = append(ids, page.Data[i].ID)
		}
	} else {
		thread, err := codexThreadCall(ctx, rpc, "thread/read", map[string]any{"threadId": threadID, "includeTurns": true})
		if err != nil {
			return "", err
		}
		for _, t := range thread.Thread.Turns {
			ids = append(ids, t.ID)
		}
		if len(ids) > dropTurns {
			ids = ids[len(ids)-dropTurns:]
		}
	}
	if len(ids) < dropTurns {
		return "", fmt.Errorf("codex thread has %d turns, cannot drop %d", len(ids), dropTurns)
	}
	if ids[0] == "" {
		return "", errors.New("codex did not report the turn to rewind to")
	}
	return ids[0], nil
}

func codexThreadCall(ctx context.Context, rpc codexCaller, method string, params any) (codexThreadResponse, error) {
	var resp codexThreadResponse
	raw, err := rpc.call(ctx, method, params)
	if err != nil {
		return resp, err
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return resp, fmt.Errorf("codex %s: %w", method, err)
	}
	if resp.Thread.ID == "" {
		return resp, fmt.Errorf("codex %s returned no thread id", method)
	}
	return resp, nil
}

var codexVersionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// codexVersionAtLeast reports whether the version in a Codex user agent is min or newer. An agent without a version is treated as older, as Paseo does.
func codexVersionAtLeast(userAgent string, min [3]int) bool {
	m := codexVersionPattern.FindStringSubmatch(userAgent)
	if m == nil {
		return false
	}
	for i := 0; i < 3; i++ {
		v, _ := strconv.Atoi(m[i+1])
		if v != min[i] {
			return v > min[i]
		}
	}
	return true
}

// codexRPCClient is a minimal JSON-RPC 2.0 client over a Codex app-server's stdio, for one-shot requests outside a turn. Notifications are ignored and server requests are refused, since a rewind starts no turn that could ask for approval.
type codexRPCClient struct {
	writeMu sync.Mutex
	w       io.Writer
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[string]chan codexRPCMessage
	closed  bool
}

func newCodexRPCClient(w io.Writer, r io.Reader) *codexRPCClient {
	c := &codexRPCClient{w: w, pending: make(map[string]chan codexRPCMessage)}
	go c.readLoop(r)
	return c
}

func (c *codexRPCClient) readLoop(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var msg codexRPCMessage
		if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		if msg.Method != "" {
			_ = c.send(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"error":   map[string]any{"code": -32601, "message": "kaji is not running a turn"},
			})
			continue
		}
		id := strings.Trim(string(msg.ID), `"`)
		c.mu.Lock()
		ch := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if ch != nil {
			ch <- msg
		}
	}
	c.mu.Lock()
	c.closed = true
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

func (c *codexRPCClient) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}

func (c *codexRPCClient) notify(method string) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method})
}

func (c *codexRPCClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := strconv.FormatInt(c.nextID.Add(1), 10)
	ch := make(chan codexRPCMessage, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, io.EOF
	}
	c.pending[id] = ch
	c.mu.Unlock()
	payload := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	if err := c.send(payload); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case msg, ok := <-ch:
		if !ok {
			return nil, io.EOF
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("codex app-server %s: %s", method, msg.Error.Message)
		}
		return msg.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}
