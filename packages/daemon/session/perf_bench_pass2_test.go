//go:build !js

package session

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type benchHistoryProvider struct {
	*scriptedProvider
	items []protocol.TimelineItem
}

func (p *benchHistoryProvider) ID() string { return "bench-history" }

func (p *benchHistoryProvider) ReadSessionHistory(_ context.Context, _ string, _ string) ([]protocol.TimelineItem, error) {
	return p.items, nil
}

func makeBenchTimelineItems(n int) []protocol.TimelineItem {
	items := make([]protocol.TimelineItem, n)
	toolOut := strings.Repeat("compiler output line for timeline ingestion benchmark\n", 6)
	for i := range n {
		turnID := fmt.Sprintf("turn-%04d", i/5)
		switch i % 5 {
		case 0:
			items[i] = protocol.TimelineItem{
				Type:   protocol.TimelineUserMessage,
				ID:     fmt.Sprintf("u-%04d", i),
				TurnID: turnID,
				Text:   fmt.Sprintf("Investigate module %d and update store query plans.", i),
			}
		case 1, 2, 3:
			detailType := protocol.ToolDetailRead
			toolName := "Read"
			if i%5 == 2 {
				detailType = protocol.ToolDetailEdit
				toolName = "Edit"
			}
			items[i] = protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         fmt.Sprintf("tc-%04d", i),
				TurnID:     turnID,
				CallID:     fmt.Sprintf("call-%04d", i),
				ToolName:   toolName,
				ToolStatus: protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{
					Type:        detailType,
					FilePath:    fmt.Sprintf("/repo/pkg/file_%03d.go", i%100),
					Description: "Inspect and edit file",
					Output:      toolOut,
				},
			}
		case 4:
			items[i] = protocol.TimelineItem{
				Type:   protocol.TimelineAssistantMessage,
				ID:     fmt.Sprintf("a-%04d", i),
				TurnID: turnID,
				Text:   fmt.Sprintf("Completed turn %d with verified benchmarks and unit tests.", i/5),
			}
		}
	}
	return items
}

// BenchmarkImportOrForkTimeline_1000Rows measures disk-backed Fork and Create(ResumeFrom) with 1,000 timeline rows.
func BenchmarkImportOrForkTimeline_1000Rows(b *testing.B) {
	items := makeBenchTimelineItems(1000)

	b.Run("CreateImportHistory", func(b *testing.B) {
		st, err := store.Open(b.TempDir())
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = st.Close() })
		reg := providers.NewRegistry(protocol.DaemonConfig{})
		reg.Register(&benchHistoryProvider{scriptedProvider: newScriptedProvider(), items: items})
		mgr, err := NewManager(st, reg)
		if err != nil {
			b.Fatal(err)
		}
		cwd := b.TempDir()
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			ag, err := mgr.Create(protocol.CreateSessionRequest{
				Cwd: cwd,
				Config: protocol.SessionConfig{
					Provider: "bench-history",
					Title:    fmt.Sprintf("Imported %d", i),
				},
				ResumeFrom: &protocol.SessionPersistenceHandle{
					Provider:          "bench-history",
					ProviderSessionID: fmt.Sprintf("sess-%d", i),
				},
			})
			if err != nil || ag.LastSequence != 1000 {
				b.Fatalf("lastSeq=%d err=%v", ag.LastSequence, err)
			}
		}
	})

	b.Run("Fork", func(b *testing.B) {
		st, err := store.Open(b.TempDir())
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = st.Close() })
		reg := providers.NewRegistry(protocol.DaemonConfig{})
		reg.Register(newScriptedProvider())
		mgr, err := NewManager(st, reg)
		if err != nil {
			b.Fatal(err)
		}
		orig, err := mgr.Create(protocol.CreateSessionRequest{
			Cwd:    b.TempDir(),
			Config: protocol.SessionConfig{Provider: "scripted", Title: "Original"},
		})
		if err != nil {
			b.Fatal(err)
		}
		for _, it := range items {
			if _, err := st.AppendTimelineRow(orig.ID, orig.Epoch, it); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			forked, err := mgr.Fork(protocol.ForkSessionRequest{
				SessionID: orig.ID,
				Title:     fmt.Sprintf("Fork %d", i),
			})
			if err != nil || forked.LastSequence != 1000 {
				b.Fatalf("lastSeq=%d err=%v", forked.LastSequence, err)
			}
		}
	})
}

func BenchmarkTurnReplyText_1000Rows(b *testing.B) {
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(newScriptedProvider())
	mgr, err := NewManager(st, reg)
	if err != nil {
		b.Fatal(err)
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    b.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted"},
	})
	if err != nil {
		b.Fatal(err)
	}
	items := makeBenchTimelineItems(1000)
	for _, it := range items {
		if _, err := st.AppendTimelineRow(ag.ID, ag.Epoch, it); err != nil {
			b.Fatal(err)
		}
	}
	targetTurn := "turn-0199"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		txt := mgr.turnReplyText(ag.ID, targetTurn)
		if txt == "" {
			b.Fatal("empty reply text")
		}
	}
}

type benchSecretSource struct {
	red *secrets.Redactor
}

func (benchSecretSource) SecretEnv(string) map[string]string        { return nil }
func (s benchSecretSource) SecretRedactor(string) *secrets.Redactor { return s.red }

func BenchmarkStreamAssistantDeltas_With20Secrets(b *testing.B) {
	mgr, _ := newBenchManager(b)
	vals := make(map[string]string, 20)
	for i := range 20 {
		vals[fmt.Sprintf("SECRET_KEY_%02d", i)] = fmt.Sprintf("sk-live-proj%02d-a8f3b9c1d2e4f5067890abcdef", i)
	}
	mgr.SetSecretSource(benchSecretSource{red: secrets.NewRedactor(vals)})
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    b.TempDir(),
		Config: protocol.SessionConfig{Provider: "scripted"},
	})
	if err != nil {
		b.Fatal(err)
	}
	la, _ := mgr.lookup(ag.ID)
	pieces := make([]string, 2000)
	for i := range pieces {
		pieces[i] = fmt.Sprintf("token_%05d_abc ", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		turnID := fmt.Sprintf("turn-sec-%d", i)
		sink := mgr.newSink(la, ag, turnID)
		mgr.watchTurn(la, ag.ID, turnID, nil)
		for _, piece := range pieces {
			sink.OnAssistantDelta(piece)
		}
		sink.finalize(10, "m", nil)
		mgr.settleTurnWatch(ag.ID, turnID)
	}
}
