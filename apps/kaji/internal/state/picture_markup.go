package state

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PictureMarkup is a picture opened to draw on, with the composer its marked copy goes to.
type PictureMarkup struct {
	Attachment protocol.SessionAttachment
	// Cwd is the directory the attachment's path is in.
	Cwd  string
	host string
	// place names an uploaded file for the message, given its path in Cwd; nil keeps that path.
	place func(rel string) string
	put   func(marked protocol.SessionAttachment, notes string)
}

// MarkUpComposerPicture opens a picture to draw on. Its marked copy takes the place of the original in the main composer, or joins the message there when the original is not waiting in it.
func (s *AppState) MarkUpComposerPicture(att protocol.SessionAttachment) {
	if ws := s.SelectedWorkspace(); ws != nil {
		s.markUp(s.Chat.ActiveDraftKey(), ws.Cwd, att)
	}
}

// MarkUpSplitPicture opens a picture waiting in the split pane's composer.
func (s *AppState) MarkUpSplitPicture(att protocol.SessionAttachment) {
	if a := s.sessionUntracked(s.SplitSessionID.GetUntracked()); a != nil {
		s.markUp(s.Chat.SessionDraftKey(a.ID), a.Cwd, att)
	}
}

func (s *AppState) markUp(key, cwd string, att protocol.SessionAttachment) {
	s.Markup.Set(&PictureMarkup{Attachment: att, Cwd: cwd, host: s.ActiveHostID.GetUntracked(),
		put: func(marked protocol.SessionAttachment, notes string) {
			e := s.Chat.Draft(key)
			e.Attachments = replaceAttachment(e.Attachments, att, marked)
			e.Text = joinPrompt(e.Text, notes)
			s.Chat.applyReplacement(DraftReplacement{Key: key, Entry: e})
		}})
}

// MarkUp opens a picture waiting in Home's dispatch bar.
func (h *HomeState) MarkUp(att protocol.SessionAttachment) {
	p := h.Project()
	if p == nil {
		return
	}
	host := h.app.ActiveHostID.GetUntracked()
	key := homeKey(host, p)
	h.app.Markup.Set(&PictureMarkup{Attachment: att, Cwd: p.Path, host: host,
		// A worktree or arena lane has a different working directory, so the task names its files by their full path.
		place: func(rel string) string { return filepath.Join(p.Path, rel) },
		put: func(marked protocol.SessionAttachment, notes string) {
			marked.Data = ""
			b := h.dispatches.GetUntracked().copy()
			b.Attachments[key] = replaceAttachment(b.Attachments[key], att, marked)
			b.Drafts[key] = joinPrompt(b.Drafts[key], notes)
			h.save(b)
		}})
}

// SaveMarkup uploads the marked copy of m's picture, puts it into the composer m belongs to with what its notes say, and closes m. done hears whether that worked; if it did not, m stays open with everything drawn.
func (s *AppState) SaveMarkup(m *PictureMarkup, name, mimeType string, data []byte, notes string, done func(ok bool)) {
	if len(data) > FileUploadMaxBytes {
		s.NotifyError(locales.ComposerAttachmentTooLarge(s.Scope, name, formatMegabytes(FileUploadMaxBytes)))
		done(false)
		return
	}
	// The copy gets a file of its own, as the original or an earlier copy may be in use.
	rel := protocol.AttachmentUploadPath(uuid.NewString()[:8] + "-" + name)
	go func() {
		err := s.callOnHost(m.host, 30*time.Second, func(ctx context.Context, cl *client.Client) error {
			return cl.UploadFile(ctx, m.Cwd, rel, mimeType, data)
		})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				done(false)
				return
			}
			at := rel
			if m.place != nil {
				at = m.place(rel)
			}
			m.put(attachmentFor(name, mimeType, at, data), notes)
			done(true)
			if s.Markup.GetUntracked() == m {
				s.Markup.Set(nil)
			}
		})
	}()
}

// ReadPicture reads the encoded picture att carries, or else names in cwd. An attachment of an earlier message carries only a marker in place of a large picture.
func (s *AppState) ReadPicture(ctx context.Context, cwd string, att protocol.SessionAttachment) ([]byte, error) {
	if att.Data != "" {
		data, err := base64.StdEncoding.DecodeString(att.Data)
		if err == nil || att.Path == "" {
			return data, err
		}
	}
	cl := s.WaitClient(5 * time.Second)
	if cl == nil {
		return nil, errNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return cl.DownloadFile(ctx, cwd, att.Path)
}

// replaceAttachment puts next in the place of old, or at the end when old is not there.
func replaceAttachment(atts []protocol.SessionAttachment, old, next protocol.SessionAttachment) []protocol.SessionAttachment {
	out := slices.Clone(atts)
	key := AttachmentKey(old)
	if i := slices.IndexFunc(out, func(a protocol.SessionAttachment) bool { return AttachmentKey(a) == key }); i >= 0 {
		out[i] = next
		return out
	}
	return append(out, next)
}

// joinPrompt adds text to a prompt as a paragraph of its own.
func joinPrompt(prompt, text string) string {
	switch {
	case text == "":
		return prompt
	case strings.TrimSpace(prompt) == "":
		return text
	}
	return strings.TrimRight(prompt, "\n ") + "\n\n" + text
}
