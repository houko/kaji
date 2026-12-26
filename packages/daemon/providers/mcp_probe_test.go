//go:build unix && !js

package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMCPCredentialsStayWithTheirServer(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "search", Description: "Search the notes"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	var mu sync.Mutex
	seen := map[string]int{}
	// at notes the credentials that arrive at a server.
	at := func(name string, next http.Handler) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen[name+":"+r.Header.Get("Authorization")+r.Header.Get("X-Api-Key")]++
			mu.Unlock()
			next.ServeHTTP(w, r)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	other := at("other", handler)
	moved := at("own", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other, http.StatusTemporaryRedirect)
	}))
	for _, address := range []string{at("own", handler), moved} {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		tools, err := ProbeMCPServer(ctx, t.TempDir(), protocol.McpServerConfig{Type: "http", URL: address, Headers: map[string]string{"Authorization": "Bearer a", "X-Api-Key": "b"}}, nil)
		cancel()
		if err != nil || len(tools) != 1 || tools[0].Name != "search" {
			t.Fatalf("tools at %s = %+v, %v", address, tools, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["own:Bearer ab"] == 0 || seen["other:"] == 0 || len(seen) != 2 {
		t.Errorf("credentials arrived as %v", seen)
	}
}

func TestMCPServerLeavesNoProcessBehind(t *testing.T) {
	dir := t.TempDir()
	// Like a script that starts the real server beside itself, and one that never answers.
	cfg := protocol.McpServerConfig{Type: "stdio", Command: "sh", Args: []string{"-c", "sleep 300 & echo $! > pid; cat > /dev/null"}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := ProbeMCPServer(ctx, dir, cfg, nil); err == nil {
		t.Fatal("a server that never answers was tested")
	}
	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the process of the server goes on after its test")
		}
	}
}
