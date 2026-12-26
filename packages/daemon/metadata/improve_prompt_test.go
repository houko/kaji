//go:build !js

package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPromptKeeps(t *testing.T) {
	for prompt, want := range map[string][]string{
		"make the sender retry and/or give up, 50/50 w/o a limit":                                  nil,
		"fix @internal/queue/worker.go, see (https://example.com/a?b=1&c=2). then `go test ./...`": {"@internal/queue/worker.go", "https://example.com/a?b=1&c=2", "`go test ./...`"},
		"看一下/tmp/build.log和src/app.ts，用$review检查~/notes/todo.md。":                                  {"/tmp/build.log", "src/app.ts", "$review", "~/notes/todo.md"},
		"/goal ship it": {"/goal"},
		"why does this fail?\n```go\n\tx := 1 // see a/b.go\n```\nand this:\n~~~\n```\n~~~\n": {"\tx := 1 // see a/b.go", "```"},
		"```\nnever closed\n": {"never closed"},
	} {
		if got := promptKeeps(prompt); !slices.Equal(got, want) {
			t.Errorf("%q keeps %q, want %q", prompt, got, want)
		}
	}
}

// editor answers with the prompt that write makes of each call.
func editor(write func(call int) string) *scriptedProvider {
	p := &scriptedProvider{id: "small", status: protocol.ProviderStatusReady}
	p.reply = func(providers.TurnRequest) (string, error) {
		out, err := json.Marshal(improvedPrompt{Prompt: write(len(p.reqs))})
		return string(out), err
	}
	return p
}

func improveWith(p *scriptedProvider, prompt string) (string, error) {
	s := NewService(nil, func() ProviderSource { return fakeSource{p.id: p} }, func() protocol.MetadataGenerationConfig {
		return protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: p.id}}, Instructions: "Titles in English."}
	})
	return s.ImprovePrompt(context.Background(), "/repo", prompt, nil)
}

func TestImprovePromptKeepsWhatItRefersTo(t *testing.T) {
	const draft = "/review pls look at @sender.go it retry forever, i want max 5 and tests\n"
	const good = "/review Limit the retries in @sender.go to five; at present it retries forever. Add tests for it."
	p := editor(func(call int) string {
		switch call {
		case 1:
			return "/review Limit the retries of the sender to five."
		case 2:
			return "Review: " + good
		}
		return good + "\n"
	})
	got, err := improveWith(p, draft)
	if err != nil || got != good {
		t.Fatalf("got %q, %v", got, err)
	}
	if len(p.reqs) != 3 || !strings.Contains(p.reqs[1].Prompt, `must contain "@sender.go"`) || !strings.Contains(p.reqs[2].Prompt, `must start with the command "/review"`) {
		t.Errorf("the model was asked %d times", len(p.reqs))
	}
	if first := p.reqs[0].Prompt; !strings.Contains(first, "<draft>\n"+strings.TrimSpace(draft)+"\n</draft>") || strings.Contains(first, "Titles in English.") {
		t.Errorf("the model was asked\n%s", first)
	}
}

func TestImprovePromptGivesUp(t *testing.T) {
	var ge *FallbackError
	loses := editor(func(int) string { return "Fix the bug." })
	if _, err := improveWith(loses, "fix the bug in src/app.ts"); !errors.As(err, &ge) || len(loses.reqs) != 1+DefaultMaxRetries {
		t.Errorf("a prompt without its file: %v after %d calls", err, len(loses.reqs))
	}
	idle := editor(func(int) string { return "words" })
	if _, err := improveWith(idle, strings.Repeat("words ", maxImproveBytes/6+1)); !errors.Is(err, ErrImproveTooLong) || len(idle.reqs) != 0 {
		t.Errorf("a very long prompt: %v after %d calls", err, len(idle.reqs))
	}
	if _, err := improveWith(idle, " \n"); err == nil || len(idle.reqs) != 0 {
		t.Errorf("an empty prompt: %v after %d calls", err, len(idle.reqs))
	}
}
