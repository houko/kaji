package state

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// QuoteOpenFile adds text, selected in the file of the active tab, to the composer on screen as a quote, cut to protocol.ResponseQuoteMaxChars with a notice. line is where text starts in the source, counted from 1, or 0 for a selection in the rendered document, whose place is looked up. The quote names its lines only when they are certain to be those of the file on disk.
func (s *AppState) QuoteOpenFile(text string, line int) {
	var t OpenFileTab
	s.Scope.Untrack(func() { t, _ = s.ActiveOpenFileTab() })
	quote, clipped := protocol.ClipFileQuote(text)
	if t.Path == "" || quote == "" {
		return
	}
	if line == 0 {
		line = quotedLine(t.Content, quote)
	} else {
		line += strings.Count(text[:strings.Index(text, quote)], "\n")
	}
	if t.Dirty() || t.DiskState != "" || !t.OfflineAt.IsZero() {
		line = 0
	}
	att := protocol.SessionAttachment{Type: protocol.AttachmentFileQuote, Name: fileQuoteLocation(t.Path, quote, line), Path: t.Path, MimeType: "application/kaji-file-quote", Data: quote}
	if !s.ServerInfo.GetUntracked().Features.FileQuotes {
		// An older daemon would name the file and drop the text, but it passes on the text of this type.
		att.Type, att.Path, att.MimeType = protocol.AttachmentPRContext, fileQuoteKey(att), "text/plain"
	}
	s.attachOnce(att)
	switch {
	case clipped:
		s.NotifyInfo(locales.ComposerQuoteClipped(s.Scope, strconv.Itoa(protocol.ResponseQuoteMaxChars)))
	case s.ActivePane.GetUntracked() != PaneChat:
		// The composer the quote went to is behind the file.
		s.NotifyInfo(locales.ComposerQuoteAdded(s.Scope, att.Name))
	}
}

// quotedLine is the line of source, counted from 1, at which text starts, 0 when the source does not have it word for word or has it more than once.
func quotedLine(source, text string) int {
	if strings.IndexByte(source, '\r') >= 0 {
		source = pasteLineBreaks.Replace(source)
	}
	idx := strings.Index(source, text)
	if idx < 0 {
		return 0
	}
	if len(text) == 0 || strings.Index(source[idx+len(text):], text) >= 0 {
		return 0
	}
	return 1 + strings.Count(source[:idx], "\n")
}

func fileQuoteLocation(path, text string, line int) string {
	if line == 0 {
		return path
	}
	if n := strings.Count(text, "\n"); n > 0 {
		return fmt.Sprintf("%s:%d-%d", path, line, line+n)
	}
	return fmt.Sprintf("%s:%d", path, line)
}

func fileQuoteKey(a protocol.SessionAttachment) string {
	sum := sha256.Sum256([]byte(a.Data))
	return "file-quote:" + a.Name + ":" + hex.EncodeToString(sum[:6])
}
