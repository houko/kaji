//go:build !js

package providers

import (
	"strings"
	"testing"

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
