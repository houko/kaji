//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

// codexRPCError is a JSON-RPC error answer from `codex app-server`.
type codexRPCError struct {
	method  string
	code    int
	message string
}

func (e *codexRPCError) Error() string {
	return fmt.Sprintf("codex app-server %s: %s", e.method, e.message)
}

// unknownMethod reports an app-server that does not know the method: JSON-RPC's method-not-found code, or the invalid-request answer Codex gives for a request variant it cannot parse.
func (e *codexRPCError) unknownMethod() bool {
	return e.code == -32601 || (e.code == -32600 && strings.Contains(e.message, "unknown variant"))
}

// Compact compacts the agent's Codex thread with the app-server's thread/compact/start request (ThreadCompactStartParams{threadId}, which takes no instructions). The compaction runs as a turn on the thread and settles when its contextCompaction item completes. An installed Codex whose app-server lacks the request, or a launch forced onto `codex exec`, cannot compact natively.
func (c *CodexProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	bin, prefix, ok := req.Launch.resolve(c.conf.BinaryPath, "codex")
	if !ok {
		return TurnResult{}, errors.New("codex CLI not found on PATH; install Codex or choose another provider")
	}
	if req.Resume == nil || req.Resume.ProviderSessionID == "" {
		return TurnResult{}, errors.New("this session has no Codex thread to compact yet")
	}
	if strings.ToLower(strings.TrimSpace(os.Getenv("KAJI_CODEX_TRANSPORT"))) == "exec" {
		return TurnResult{}, ErrCompactionUnsupported
	}
	res, fallback, err := c.runAppServerTurn(ctx, bin, prefix, req.TurnRequest, sink, &req)
	if fallback {
		return TurnResult{}, ErrCompactionUnsupported
	}
	return res, err
}

// codexCompactThread starts the compaction of threadID and waits for it to settle (turnDone), for the process to exit, or for ctx to end.
func codexCompactThread(ctx context.Context, callRPC func(context.Context, string, any) (json.RawMessage, error), threadID string, turnDone <-chan error, result *TurnResult, resMu *sync.Mutex) (TurnResult, bool, error) {
	snapshot := func() TurnResult {
		resMu.Lock()
		defer resMu.Unlock()
		return *result
	}
	if _, err := callRPC(ctx, "thread/compact/start", map[string]any{"threadId": threadID}); err != nil {
		var rpcErr *codexRPCError
		if errors.As(err, &rpcErr) && rpcErr.unknownMethod() {
			return snapshot(), false, ErrCompactionUnsupported
		}
		return snapshot(), false, err
	}
	select {
	case err := <-turnDone:
		if errors.Is(err, io.EOF) {
			return snapshot(), false, errors.New("codex app-server exited before the compaction finished")
		}
		return snapshot(), false, err
	case <-ctx.Done():
		return snapshot(), false, ctx.Err()
	}
}
