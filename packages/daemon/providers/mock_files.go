//go:build !js

package providers

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoFilesPrompt in a demo prompt makes the demo agent write a few documents into its folder, as a session about something other than code does.
const demoFilesPrompt = "write the travel plan"

var demoFiles = []struct{ path, text string }{
	{"trip/plan.md", "# Three days in Kyoto\n\n1. Fushimi Inari and the southern temples\n2. Arashiyama and the river\n3. Nishiki market\n"},
	{"trip/budget.csv", "item,amount\ntrain,28000\nhotel,42000\nfood,18000\n"},
	{"packing.md", "# Packing\n\n- Umbrella\n- Good shoes\n- Charger\n"},
}

func (m *MockProvider) runDemoFiles(ctx context.Context, req TurnRequest, sink EventSink) error {
	if req.Cwd == "" || !strings.Contains(strings.ToLower(req.Prompt), demoFilesPrompt) {
		return nil
	}
	for _, f := range demoFiles {
		callID := "call-" + uuid.NewString()[:8]
		detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: f.path, Content: f.text}
		sink.OnToolCallStart(callID, "Write", detail)
		if err := m.sleep(ctx, m.StepDelay/4); err != nil {
			return err
		}
		file := filepath.Join(req.Cwd, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte(f.text), 0o644); err != nil {
			return err
		}
		sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
	}
	return nil
}
