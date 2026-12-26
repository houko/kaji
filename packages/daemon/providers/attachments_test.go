//go:build !js

package providers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAppendAttachmentsRendersForgeItemsInline(t *testing.T) {
	issue := protocol.ForgeItem{Kind: protocol.ForgeItemIssue, Forge: "gitlab", Number: 4, Title: "Engine overheats", Body: "Temp > 900K", URL: "https://gitlab.com/acme/rocket/-/issues/4", ProjectPath: "acme/rocket"}.Attachment()
	file := protocol.SessionAttachment{Type: "file", Name: "notes.md", Path: "notes.md", MimeType: "text/markdown"}
	got := appendAttachmentsToPrompt("Fix it", []protocol.SessionAttachment{issue, file})
	if !strings.Contains(got, "GitLab Issue #4: Engine overheats\nhttps://gitlab.com/acme/rocket/-/issues/4\nProject: acme/rocket\n\nTemp > 900K") {
		t.Fatalf("forge issue not rendered:\n%s", got)
	}
	if !strings.Contains(got, "<attachments>\n- notes.md (text/markdown) path=\"notes.md\"\n</attachments>") {
		t.Fatalf("file attachment list missing:\n%s", got)
	}
	if only := appendAttachmentsToPrompt("Fix it", []protocol.SessionAttachment{issue}); strings.Contains(only, "<attachments>") {
		t.Fatalf("empty file list rendered:\n%s", only)
	}
}

// A provider without a worker process of its own opens these files in the daemon.
func TestOwnDatabaseIsNotRead(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := resolveACPPath(home, "kaji.db"); !errors.Is(err, store.ErrOwnFile) {
		t.Errorf("an ACP agent gets the database: %v", err)
	}
	if _, err := resolveACPPath(home, "config.yaml"); err != nil {
		t.Errorf("an ACP agent does not get the settings: %v", err)
	}
	attached := []protocol.SessionAttachment{{Type: "image", Name: "kaji.db", Path: filepath.Join(home, "kaji.db"), MimeType: "image/png"}}
	if blocks := buildACPPromptBlocks(TurnRequest{Attachments: attached}); len(blocks) != 1 || blocks[0]["type"] != "resource_link" {
		t.Errorf("acp sends %v", blocks)
	}
	if _, images := buildPiPromptAndImages("", "", attached); len(images) != 0 {
		t.Errorf("pi sends %d pictures", len(images))
	}
	if p := kajiPrompt("", "", attached); len(p.Images) != 0 {
		t.Errorf("kaji sends %d pictures", len(p.Images))
	}
}

func TestAttachmentsAloneSendNoEmptyText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, pngPicture(t, 4, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	shot := protocol.SessionAttachment{Type: "image", Name: "shot.png", Path: path, MimeType: "image/png", Data: "cG5n"}
	req := TurnRequest{Attachments: []protocol.SessionAttachment{shot}}
	codex, _ := codexTurnInput(req)
	for provider, blocks := range map[string][]map[string]any{
		"acp":   buildACPPromptBlocks(req),
		"codex": codex,
		"muse":  (&museTurn{}).turnInput(t.Context(), req.Prompt, req.Attachments, true),
	} {
		if len(blocks) != 1 || blocks[0]["type"] == "text" {
			t.Errorf("%s sends %v, want the picture alone", provider, blocks)
		}
	}
	if text, images := buildPiPromptAndImages("", "", req.Attachments); len(images) != 1 || !strings.Contains(text, "shot.png") {
		t.Errorf("pi sends %q with %d pictures", text, len(images))
	}
	// Claude takes one text, which names the files.
	if text := appendAttachmentsToPrompt("", req.Attachments); !strings.Contains(text, "shot.png") {
		t.Errorf("claude sends %q", text)
	}

	// A prompt without attachments goes as it is, empty or not.
	if blocks := buildACPPromptBlocks(TurnRequest{}); len(blocks) != 1 {
		t.Errorf("acp sends %v for an empty prompt", blocks)
	}
	if blocks, _ := codexTurnInput(TurnRequest{Prompt: "Why?", Attachments: req.Attachments}); len(blocks) != 2 || blocks[0]["text"] != "Why?" {
		t.Errorf("codex sends %v", blocks)
	}
}
