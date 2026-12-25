//go:build !js

package providers

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func prContextAttachment() protocol.SessionAttachment {
	return protocol.SessionAttachment{
		Type:     protocol.AttachmentPRContext,
		Name:     "src/app.go:12",
		Path:     "pr:9:thread-1",
		MimeType: "text/plain",
		Data:     "GitHub pull request review thread\nPlease rename this.",
	}
}

func TestAppendAttachmentsToPromptInlinesPRContext(t *testing.T) {
	got := appendAttachmentsToPrompt("fix it", []protocol.SessionAttachment{prContextAttachment()})
	if !strings.Contains(got, "<context name=\"src/app.go:12\">\nGitHub pull request review thread\nPlease rename this.\n</context>") {
		t.Fatalf("PR context text missing from prompt:\n%s", got)
	}
	if strings.Contains(got, `path="pr:9:thread-1"`) {
		t.Fatalf("PR context dedupe key listed as a file path:\n%s", got)
	}
}

func TestACPPromptBlocksInlinePRContext(t *testing.T) {
	blocks := buildACPPromptBlocks(TurnRequest{Prompt: "fix it", Attachments: []protocol.SessionAttachment{prContextAttachment()}})
	if len(blocks) != 2 {
		t.Fatalf("blocks: %+v", blocks)
	}
	if blocks[1]["type"] != "text" || !strings.Contains(blocks[1]["text"].(string), "Please rename this.") {
		t.Fatalf("PR context not sent as text: %+v", blocks[1])
	}
	for _, b := range blocks {
		if b["type"] == "resource_link" {
			t.Fatalf("PR context sent as a file link: %+v", b)
		}
	}
}
