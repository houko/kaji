//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Codex 0.156 removed thread/rollback; from then on a rewind forks the thread before the first removed turn instead.
var codexThreadRollbackRemoved = [3]int{0, 156, 0}

// RewindConversation rewinds a Codex thread over `codex app-server`, as Paseo's providers/codex/rewind.ts does. Legacy threads on servers that still have thread/rollback are forked and the fork rolled back, so the old thread stays recoverable with `codex resume <old id>`. Paginated threads, and servers without rollback, fork the thread before the first removed turn. Codex rewinds are chat only: Kaji restores files from its own git checkpoint.
func (c *CodexProvider) RewindConversation(ctx context.Context, req RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	if req.ProviderSession == nil || strings.TrimSpace(req.ProviderSession.ProviderSessionID) == "" {
		return nil, ErrRewindUnsupported
	}
	if req.DropTurns <= 0 {
		return req.ProviderSession, nil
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
		ThreadID:          codexThreadID(req.ProviderSession.ProviderSessionID),
		Cwd:               req.Cwd,
		Model:             req.Model,
		DropTurns:         req.DropTurns,
		TargetText:        req.TargetText,
		RollbackAvailable: !codexVersionAtLeast(initResp.UserAgent, codexThreadRollbackRemoved),
	})
	if err != nil {
		return nil, err
	}
	return &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: threadID}, nil
}

type codexCaller interface {
	call(ctx context.Context, method string, params any) (json.RawMessage, error)
}

type codexRewindInput struct {
	ThreadID          string
	Cwd               string
	Model             string
	DropTurns         int
	TargetText        string
	RollbackAvailable bool
}

type codexThreadResponse struct {
	Thread struct {
		ID          string      `json:"id"`
		HistoryMode string      `json:"historyMode"`
		Turns       []codexTurn `json:"turns"`
	} `json:"thread"`
}

type codexTurn struct {
	ID    string `json:"id"`
	Items []struct {
		Type string `json:"type"`
		// Content is a list of inputs in a user message and of strings in reasoning.
		Content json.RawMessage `json:"content"`
	} `json:"items"`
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

	turns, turnsErr := codexThreadTurns(ctx, rpc, in.ThreadID, historyMode, in.DropTurns+1)
	turnID := ""
	if turnsErr == nil {
		var err error
		if turnID, err = codexFirstDroppedTurn(turns, in.DropTurns, in.TargetText); err != nil {
			return "", err
		}
	}

	if in.RollbackAvailable && historyMode != "paginated" {
		// A server too old to list the turns can still roll them back.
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
		if rolled.Thread.Turns != nil && len(rolled.Thread.Turns) == 0 {
			return "", errCodexNoTurnLeft
		}
		return rolled.Thread.ID, nil
	}

	if turnsErr != nil {
		return "", turnsErr
	}
	forkParams["beforeTurnId"] = turnID
	forked, err := codexThreadCall(ctx, rpc, "thread/fork", forkParams)
	if err != nil {
		return "", err
	}
	return forked.Thread.ID, nil
}

// errCodexNoTurnLeft refuses a rewind to before the first turn. The prompt of that turn may have brought the earlier conversation with it, which a thread without turns no longer has.
var errCodexNoTurnLeft = fmt.Errorf("codex thread would have no turn left: %w", ErrRewindUnsupported)

// codexThreadTurns returns the turns of a thread, oldest first; of a paginated thread only the last ones.
func codexThreadTurns(ctx context.Context, rpc codexCaller, threadID, historyMode string, last int) ([]codexTurn, error) {
	if historyMode != "paginated" {
		thread, err := codexThreadCall(ctx, rpc, "thread/read", map[string]any{"threadId": threadID, "includeTurns": true})
		if err == nil && thread.Thread.Turns == nil {
			// Turns that were not reported are not zero turns.
			err = errors.New("codex thread/read did not report the turns")
		}
		return thread.Thread.Turns, err
	}
	raw, err := rpc.call(ctx, "thread/turns/list", map[string]any{
		"threadId":      threadID,
		"limit":         last,
		"sortDirection": "desc",
		"itemsView":     "full",
	})
	if err != nil {
		return nil, err
	}
	var page struct {
		Data []codexTurn `json:"data"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, fmt.Errorf("codex thread/turns/list: %w", err)
	}
	slices.Reverse(page.Data)
	return page.Data, nil
}

// codexFirstDroppedTurn returns the id of the earliest of the last dropTurns turns, which another turn comes before. It must be the turn of the prompt target: a prompt that never reached Codex has no turn, and counting would then drop one too many.
func codexFirstDroppedTurn(turns []codexTurn, dropTurns int, target string) (string, error) {
	if len(turns) < dropTurns {
		return "", fmt.Errorf("codex thread has %d turns, cannot drop %d", len(turns), dropTurns)
	}
	first := turns[len(turns)-dropTurns]
	if !first.hasPrompt(target) {
		return "", errors.New("codex turn does not match the rewind target")
	}
	if len(turns) == dropTurns {
		return "", errCodexNoTurnLeft
	}
	if first.ID == "" {
		return "", errors.New("codex did not report the turn to rewind to")
	}
	return first.ID, nil
}

// hasPrompt reports whether target was sent in the turn. A turn reported without its items cannot tell.
func (t codexTurn) hasPrompt(target string) bool {
	if len(t.Items) == 0 || promptMatchesTarget("", target) {
		return true
	}
	for _, item := range t.Items {
		var content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if item.Type != "userMessage" || json.Unmarshal(item.Content, &content) != nil {
			continue
		}
		for _, c := range content {
			if c.Type == "text" && promptMatchesTarget(c.Text, target) {
				return true
			}
		}
	}
	return false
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

// codexRPCClient is a JSON-RPC 2.0 client over a Codex app-server's stdio, for one-shot requests outside a turn. Notifications are ignored and server requests are refused, since a rewind starts no turn that could ask for approval.
type codexRPCClient struct {
	conn *stdiorpc.Conn
}

func newCodexRPCClient(w io.WriteCloser, r io.Reader) *codexRPCClient {
	return &codexRPCClient{conn: stdiorpc.New(w, r, stdiorpc.Options{Name: "codex app-server", StringIDs: true, Handle: func(req *stdiorpc.Request) {
		_ = req.Reply(nil, stdiorpc.MethodNotFound("kaji is not running a turn"))
	}})}
}

func (c *codexRPCClient) notify(method string) error {
	return c.conn.Notify(method, nil)
}

func (c *codexRPCClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.conn.Call(ctx, method, params)
}
