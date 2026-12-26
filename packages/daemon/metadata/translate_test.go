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

const replyToTranslate = "## What I changed\n\nThe sender in `sender.go` now retries **five times**, see [the docs](https://example.com/retry?a=1&b=2).\n\n" +
	"```go\n// Wait doubles each time.\nwait *= 2\n```\n\n" +
	"1. Run the tests:\n   ```sh\n   go test ./sender\n   ```\n2. Look at internal/queue/worker.go and/or ask me.\n\n---\n\n<details>raw</details>\n\n`v1.4.2`\n"

func TestSplitReply(t *testing.T) {
	blocks := splitReply(replyToTranslate)
	var joined strings.Builder
	var prose []string
	for _, b := range blocks {
		joined.WriteString(b.text + b.tail)
		if b.prose {
			prose = append(prose, b.text)
		}
	}
	if joined.String() != replyToTranslate {
		t.Fatalf("the blocks joined are not the reply:\n%q", joined.String())
	}
	want := []string{
		"## What I changed",
		"The sender in `sender.go` now retries **five times**, see [the docs](https://example.com/retry?a=1&b=2).",
		"1. Run the tests:\n   ```sh\n   go test ./sender\n   ```\n2. Look at internal/queue/worker.go and/or ask me.",
	}
	if !slices.Equal(prose, want) {
		t.Fatalf("the model gets %q, want %q", prose, want)
	}
	i := slices.IndexFunc(blocks, func(b replyBlock) bool { return b.text == want[2] })
	if got := blocks[i].keep; !slices.Equal(got, []string{"go test ./sender", "./sender", "internal/queue/worker.go"}) {
		t.Errorf("the list has to keep %q", got)
	}
	for _, text := range []string{"", "\n\n", "Plain words without a break", "    indented code\n\ntext after it", "\n\n- a list\n\nafter", "Title\n===\ntext\n\n| a | b |\n|---|---|\n| c | d |\n", "[ref]: https://example.com\n\nSee [ref]."} {
		joined.Reset()
		for _, b := range splitReply(text) {
			joined.WriteString(b.text + b.tail)
		}
		if joined.String() != text {
			t.Errorf("%q came back as %q", text, joined.String())
		}
	}
}

// translator answers with what words makes of each block, and counts how often it was asked.
func translator(words func(call int, blocks []string) []string) *scriptedProvider {
	p := &scriptedProvider{id: "small", status: protocol.ProviderStatusReady}
	p.reply = func(r providers.TurnRequest) (string, error) {
		_, input, _ := strings.Cut(r.Prompt, "<reply>\n")
		input, _, _ = strings.Cut(input, "</reply>")
		var blocks []string
		if err := json.Unmarshal([]byte(input), &blocks); err != nil {
			return "", err
		}
		out, err := json.Marshal(translationReply{Translations: words(len(p.reqs), blocks)})
		return string(out), err
	}
	return p
}

func translateWith(p *scriptedProvider, reply string) (string, error) {
	s := NewService(nil, func() ProviderSource { return fakeSource{p.id: p} }, func() protocol.MetadataGenerationConfig {
		return protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: p.id}}, Instructions: "Titles in English."}
	})
	return s.TranslateReply(context.Background(), "/repo", reply, "zh-Hans", nil)
}

func TestTranslateReplyKeepsCodeAndPaths(t *testing.T) {
	good := []string{"## 我改了什么", "`sender.go` 里的发送器现在重试**五次**，见[文档](https://example.com/retry?a=1&b=2)。", "1. 跑测试：\n   ```sh\n   go test ./sender\n   ```\n2. 看 internal/queue/worker.go，或者问我。\n"}
	p := translator(func(call int, blocks []string) []string {
		if call == 1 {
			// The first answer translated a file name too.
			return []string{good[0], "`发送器.go` 重试[文档](https://example.com/retry?a=1&b=2)", good[2]}
		}
		return good
	})
	got, err := translateWith(p, replyToTranslate)
	if err != nil {
		t.Fatal(err)
	}
	want := good[0] + "\n\n" + good[1] + "\n\n```go\n// Wait doubles each time.\nwait *= 2\n```\n\n" + strings.TrimSpace(good[2]) + "\n\n---\n\n<details>raw</details>\n\n`v1.4.2`\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if len(p.reqs) != 2 || !strings.Contains(p.reqs[1].Prompt, "`sender.go`") || !strings.Contains(p.reqs[1].Prompt, `must contain "sender.go"`) {
		t.Errorf("the model was asked %d times", len(p.reqs))
	}
	first := p.reqs[0].Prompt
	if !strings.Contains(first, "into Simplified Chinese") || strings.Contains(first, "Wait doubles") || strings.Contains(first, "Titles in English.") {
		t.Errorf("the model was asked\n%s", first)
	}
}

func TestTranslateReplyGivesUp(t *testing.T) {
	short := translator(func(_ int, blocks []string) []string { return blocks[:1] })
	var ge *FallbackError
	if _, err := translateWith(short, "One.\n\nTwo."); !errors.As(err, &ge) || len(short.reqs) != 1+DefaultMaxRetries {
		t.Errorf("a translation without the second block: %v after %d calls", err, len(short.reqs))
	}
	idle := translator(func(_ int, blocks []string) []string { return blocks })
	if got, err := translateWith(idle, "```\ncode only\n```"); err != nil || got != "```\ncode only\n```" || len(idle.reqs) != 0 {
		t.Errorf("a reply of code became %q, %v, after %d calls", got, err, len(idle.reqs))
	}
	if _, err := translateWith(idle, strings.Repeat("words ", maxTranslateBytes/6+1)); !errors.Is(err, ErrTranslateTooLong) || len(idle.reqs) != 0 {
		t.Errorf("a very long reply: %v after %d calls", err, len(idle.reqs))
	}
}
