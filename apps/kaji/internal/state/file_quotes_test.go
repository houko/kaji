package state

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const quotedPlan = "# Plan\n\n- Read the config\n- Check the token\n\n## Later\n\n\tkeep = true\n- Read the config\n"

func newFileQuoteState(t *testing.T, tab OpenFileTab, features protocol.ServerFeatures) *AppState {
	t.Helper()
	s := newComposerTestState(mapBackend{})
	s.SelectedSessionID.Set("se-1")
	s.ActivePane = core.NewSignal(s.Scope, PaneChat)
	s.ServerInfo.Set(protocol.ServerInfoPayload{Features: features})
	s.OpenFiles = core.NewSignalFunc(s.Scope, []OpenFileTab{tab}, nil)
	s.OpenFilePath = core.NewSignal(s.Scope, tab.Path)
	return s
}

func TestQuoteOpenFileNamesTheLines(t *testing.T) {
	clean := OpenFileTab{Path: "docs/plan.md", Content: quotedPlan, Original: quotedPlan}
	windows := clean
	windows.Content = strings.ReplaceAll(quotedPlan, "\n", "\r\n")
	windows.Original = windows.Content
	edited := clean
	edited.Content += "more"
	stale := clean
	stale.DiskState = DiskChanged
	for name, c := range map[string]struct {
		tab        OpenFileTab
		text       string
		line       int
		name, data string
	}{
		"from the source":           {clean, "- Read the config\n- Check the token\n", 3, "docs/plan.md:3-4", "- Read the config\n- Check the token"},
		"with blank lines before":   {clean, "\n\tkeep = true", 7, "docs/plan.md:8", "\tkeep = true"},
		"from the document":         {clean, "Check the token", 0, "docs/plan.md:4", "Check the token"},
		"with Windows line endings": {windows, "Read the config\n- Check the token", 0, "docs/plan.md:3-4", "Read the config\n- Check the token"},
		"twice in the document":     {clean, "Read the config", 0, "docs/plan.md", "Read the config"},
		"rendered differently":      {clean, "Read the config Check", 0, "docs/plan.md", "Read the config Check"},
		"with unsaved changes":      {edited, "- Check the token", 4, "docs/plan.md", "- Check the token"},
		"changed on disk":           {stale, "- Check the token", 4, "docs/plan.md", "- Check the token"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFileQuoteState(t, c.tab, protocol.ServerFeatures{FileQuotes: true})
			s.QuoteOpenFile(c.text, c.line)
			s.QuoteOpenFile(c.text, c.line)
			atts := s.PendingAttachments.GetUntracked()
			if len(atts) != 1 {
				t.Fatalf("%d attachments, want the quote once: %+v", len(atts), atts)
			}
			if a := atts[0]; a.Type != protocol.AttachmentFileQuote || a.Path != "docs/plan.md" || a.Name != c.name || a.Data != c.data {
				t.Fatalf("quote = %+v, want %q with %q", a, c.name, c.data)
			}
		})
	}
}

func TestQuoteOpenFileOnAnOlderDaemonKeepsTheText(t *testing.T) {
	s := newFileQuoteState(t, OpenFileTab{Path: "docs/plan.md", Content: quotedPlan, Original: quotedPlan}, protocol.ServerFeatures{})
	s.QuoteOpenFile("- Check the token", 4)
	s.QuoteOpenFile("- Check the token", 4)
	s.QuoteOpenFile("- Read the config", 3)
	atts := s.PendingAttachments.GetUntracked()
	if len(atts) != 2 || atts[0].Type != protocol.AttachmentPRContext || atts[0].Name != "docs/plan.md:4" || atts[0].Data != "- Check the token" {
		t.Fatalf("attachments = %+v, want both texts in a type the daemon passes on", atts)
	}
}

func TestQuoteOpenFileIgnoresBlankText(t *testing.T) {
	s := newFileQuoteState(t, OpenFileTab{Path: "docs/plan.md", Content: quotedPlan, Original: quotedPlan}, protocol.ServerFeatures{FileQuotes: true})
	s.QuoteOpenFile(" \n\n", 2)
	if atts := s.PendingAttachments.GetUntracked(); len(atts) != 0 {
		t.Fatalf("blank text was quoted: %+v", atts)
	}
}

func TestQuoteTerminal(t *testing.T) {
	npm := protocol.TerminalInfo{ID: "t-1", Title: "npm test"}
	s := newFileQuoteState(t, OpenFileTab{}, protocol.ServerFeatures{TerminalQuotes: true})
	s.QuoteTerminal(npm, " \n")
	s.QuoteTerminal(npm, "\n  1 failed\n41 passed  \n")
	s.QuoteTerminal(npm, "\n  1 failed\n41 passed  \n")
	atts := s.PendingAttachments.GetUntracked()
	if len(atts) != 1 {
		t.Fatalf("attachments = %+v, want one", atts)
	}
	if a := atts[0]; a.Type != protocol.AttachmentTerminalQuote || a.Name != "npm test" || a.Data != "  1 failed\n41 passed" || ContextAttachmentLabel(a) != "npm test" {
		t.Fatalf("attachment = %+v", a)
	}

	old := newFileQuoteState(t, OpenFileTab{}, protocol.ServerFeatures{})
	old.QuoteTerminal(npm, "1 failed")
	old.QuoteTerminal(npm, "1 failed")
	old.QuoteTerminal(npm, "2 failed")
	atts = old.PendingAttachments.GetUntracked()
	if len(atts) != 2 || atts[0].Type != protocol.AttachmentPRContext || atts[0].Data != "1 failed" {
		t.Fatalf("attachments for an older daemon = %+v", atts)
	}
}
