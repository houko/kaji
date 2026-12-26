//go:build !js

package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Long histories, read by several chats at once as after a reconnect, wait for the connection instead of filling and so ending it.
func TestLongHistoriesKeepTheConnection(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	items := []protocol.TimelineItem{{Type: protocol.TimelineUserMessage, ID: "p", TurnID: "t-1", Text: "Migrate all of it"}}
	for i := range 200 {
		items = append(items, protocol.TimelineItem{Type: protocol.TimelineToolCall, ID: fmt.Sprint("c-", i), CallID: fmt.Sprint("c-", i), TurnID: "t-1", ToolName: "Read", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Output: strings.Repeat("a line of the file\n", 3<<10)}})
	}
	if _, err := d.store.AppendTimelineRows(ag.ID, ag.Epoch, items); err != nil {
		t.Fatal(err)
	}
	var reads errgroup.Group
	for range 12 {
		reads.Go(func() error {
			resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: ag.ID, Direction: protocol.TimelineDirectionTail, Limit: protocol.DefaultTimelinePageSize, WholeTurns: true})
			if err == nil && (len(resp.Rows) == 0 || !resp.HasOlder) {
				err = fmt.Errorf("%d rows, older ones: %v", len(resp.Rows), resp.HasOlder)
			}
			return err
		})
	}
	if err := reads.Wait(); err != nil {
		t.Fatal(err)
	}
	if !cl.Connected() {
		t.Fatal("the connection ended")
	}
}
