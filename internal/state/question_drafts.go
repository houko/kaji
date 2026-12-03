package state

import (
	"context"
	"encoding/base64"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// questionDraftMap is every pending question's attachment draft: question ID, then answer key (the question's header, else its text), then the files uploaded for it. Each question keeps its own draft, apart from the composer's (t3code's question attachments).
type questionDraftMap = map[string]map[string][]protocol.AgentAttachment

// QuestionAttachments returns the files attached to one answer of a pending question, tracked.
func (s *AppState) QuestionAttachments(questionID, key string) []protocol.AgentAttachment {
	return s.QuestionDrafts.Get()[questionID][key]
}

// QuestionDraftAttachments returns every answer's attachments of a pending question for its answer request: uploaded paths only, without the image previews.
func (s *AppState) QuestionDraftAttachments(questionID string) map[string][]protocol.AgentAttachment {
	draft := s.QuestionDrafts.GetUntracked()[questionID]
	if len(draft) == 0 {
		return nil
	}
	out := make(map[string][]protocol.AgentAttachment, len(draft))
	for k, atts := range draft {
		for _, a := range atts {
			a.Data = ""
			out[k] = append(out[k], a)
		}
	}
	return out
}

// AttachQuestionFiles uploads picked files into the asking agent's directory and adds them to one answer's draft.
func (s *AppState) AttachQuestionFiles(agentID, questionID, key string, files []core.File) {
	for _, f := range files {
		if f.Path == "" || !s.checkUploadSize(f.Path) {
			continue
		}
		path := f.Path
		go func() {
			data, err := os.ReadFile(path)
			s.Scope.Post(func() {
				if err != nil {
					s.NotifyError(err.Error())
					return
				}
				s.attachQuestionBytes(agentID, questionID, key, filepath.Base(path), "", data)
			})
		}()
	}
}

// AttachQuestionPasted attaches what a paste into a question's answer carries: images and files copied as data, and files copied by URL.
func (s *AppState) AttachQuestionPasted(agentID, questionID, key string, p core.PasteEvent) {
	for _, f := range p.Files {
		if len(f.Data) > 0 {
			s.attachQuestionBytes(agentID, questionID, key, pastedFileName(f), f.MIME, f.Data)
		}
	}
	var picked []core.File
	for _, u := range p.URIs {
		if f, err := core.FileFromURL(u); err == nil && f.Path != "" {
			picked = append(picked, f)
		}
	}
	s.AttachQuestionFiles(agentID, questionID, key, picked)
}

// RemoveQuestionAttachment drops one file from an answer's draft; the uploaded copy stays, as the composer's does.
func (s *AppState) RemoveQuestionAttachment(questionID, key, path string) {
	s.QuestionDrafts.Update(func(m questionDraftMap) questionDraftMap {
		next := copyQuestionDrafts(m)
		atts := next[questionID][key]
		kept := make([]protocol.AgentAttachment, 0, len(atts))
		for _, a := range atts {
			if a.Path != path {
				kept = append(kept, a)
			}
		}
		if next[questionID] != nil {
			next[questionID][key] = kept
		}
		return next
	})
}

// clearQuestionDraft forgets a question's draft once it is answered.
func (s *AppState) clearQuestionDraft(questionID string) {
	if _, ok := s.QuestionDrafts.GetUntracked()[questionID]; !ok {
		return
	}
	s.QuestionDrafts.Update(func(m questionDraftMap) questionDraftMap {
		next := copyQuestionDrafts(m)
		delete(next, questionID)
		return next
	})
}

func (s *AppState) attachQuestionBytes(agentID, questionID, key, name, mimeType string, data []byte) {
	cl := s.Client()
	var cwd string
	for _, a := range s.Agents.GetUntracked() {
		if a.ID == agentID {
			cwd = a.Cwd
			break
		}
	}
	if cl == nil || cwd == "" || name == "" {
		return
	}
	if len(data) > FileUploadMaxBytes {
		s.NotifyError(locales.ComposerAttachmentTooLarge(s.Scope, name, formatMegabytes(FileUploadMaxBytes)))
		return
	}
	n := 0
	for _, atts := range s.QuestionDrafts.GetUntracked()[questionID] {
		n += len(atts)
	}
	if n >= protocol.MaxQuestionAttachments {
		s.NotifyError(locales.QuestionAttachmentLimit(s.Scope, strconv.Itoa(protocol.MaxQuestionAttachments)))
		return
	}
	if mimeType == "" {
		mimeType = mime.TypeByExtension(filepath.Ext(name))
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	go func() {
		rel := protocol.AttachmentUploadPath(name)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := cl.UploadFile(ctx, cwd, rel, mimeType, data); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		att := protocol.AgentAttachment{Type: "uploaded_file", Name: name, MimeType: mimeType, Path: rel}
		if strings.HasPrefix(mimeType, "image/") {
			att.Type = "image"
			if len(data) <= 512*1024 {
				att.Data = base64.StdEncoding.EncodeToString(data)
			}
		}
		s.Scope.Post(func() {
			s.QuestionDrafts.Update(func(m questionDraftMap) questionDraftMap {
				next := copyQuestionDrafts(m)
				if next[questionID] == nil {
					next[questionID] = make(map[string][]protocol.AgentAttachment)
				}
				kept := make([]protocol.AgentAttachment, 0, len(next[questionID][key])+1)
				for _, a := range next[questionID][key] {
					if a.Path != att.Path {
						kept = append(kept, a)
					}
				}
				next[questionID][key] = append(kept, att)
				return next
			})
		})
	}()
}

// copyQuestionDrafts copies the draft map down to the answer level, so an update never changes a map a reader still holds.
func copyQuestionDrafts(m questionDraftMap) questionDraftMap {
	next := make(questionDraftMap, len(m)+1)
	for q, draft := range m {
		cp := make(map[string][]protocol.AgentAttachment, len(draft))
		for k, atts := range draft {
			cp[k] = atts
		}
		next[q] = cp
	}
	return next
}
