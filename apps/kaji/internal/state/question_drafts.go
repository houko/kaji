package state

import (
	"cmp"
	"context"
	"encoding/base64"
	"maps"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// questionDraftMap is every pending question's attachment draft: question ID, then answer key (the question's header, else its text), then the files uploaded for it. Each question keeps its own draft, apart from the composer's (t3code's question attachments).
type questionDraftMap = map[string]map[string][]protocol.SessionAttachment

// QuestionAttachments returns the files attached to one answer of a pending question, tracked.
func (s *AppState) QuestionAttachments(questionID, key string) []protocol.SessionAttachment {
	return s.QuestionDrafts.Get()[questionID][key]
}

// QuestionDraftAttachments returns every answer's attachments of a pending question for its answer request: uploaded paths only, without the image previews.
func (s *AppState) QuestionDraftAttachments(questionID string) map[string][]protocol.SessionAttachment {
	draft := s.QuestionDrafts.GetUntracked()[questionID]
	if len(draft) == 0 {
		return nil
	}
	out := make(map[string][]protocol.SessionAttachment, len(draft))
	for k, atts := range draft {
		for _, a := range atts {
			a.Data = ""
			out[k] = append(out[k], a)
		}
	}
	return out
}

// remoteQuestionAttachmentBytes is how much an answer to another host carries in files. They travel inside the answer, and a message to the daemon is at most 16 MiB.
const remoteQuestionAttachmentBytes = 10 * 1024 * 1024

// remoteQuestionAttachments are every answer's attachments of a pending question of another host with their data, which that host saves.
func (s *AppState) remoteQuestionAttachments(questionID string) map[string][]protocol.SessionAttachment {
	out := s.QuestionDraftAttachments(questionID)
	for key, atts := range out {
		for i := range atts {
			atts[i].Path, atts[i].Data = "", s.QuestionDrafts.GetUntracked()[questionID][key][i].Data
		}
	}
	return out
}

// AttachQuestionFiles uploads picked files into the asking session's directory and adds them to one answer's draft.
func (s *AppState) AttachQuestionFiles(sessionID, questionID, key string, files []core.File) {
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
				s.attachQuestionBytes(sessionID, questionID, key, filepath.Base(path), "", data)
			})
		}()
	}
}

// AttachQuestionPasted attaches what a paste into a question's answer carries: images and files copied as data, and files copied by URL.
func (s *AppState) AttachQuestionPasted(sessionID, questionID, key string, p core.PasteEvent) {
	for _, f := range p.Files {
		if len(f.Data) > 0 {
			s.attachQuestionBytes(sessionID, questionID, key, pastedFileName(f), f.MIME, f.Data)
		}
	}
	var picked []core.File
	for _, u := range p.URIs {
		if f, err := core.FileFromURL(u); err == nil && f.Path != "" {
			picked = append(picked, f)
		}
	}
	s.AttachQuestionFiles(sessionID, questionID, key, picked)
}

// RemoveQuestionAttachment drops one file from an answer's draft; the uploaded copy stays, as the composer's does.
func (s *AppState) RemoveQuestionAttachment(questionID, key, path string) {
	s.QuestionDrafts.Update(func(m questionDraftMap) questionDraftMap {
		next := copyQuestionDrafts(m)
		atts := next[questionID][key]
		kept := make([]protocol.SessionAttachment, 0, len(atts))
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

// clearQuestionDraft forgets a question's draft and answer once it is answered.
func (s *AppState) clearQuestionDraft(questionID string) {
	if _, ok := s.QuestionAnswers.GetUntracked()[questionID]; ok {
		s.QuestionAnswers.Update(func(m map[string]QuestionAnswer) map[string]QuestionAnswer {
			next := maps.Clone(m)
			delete(next, questionID)
			return next
		})
	}
	if _, ok := s.QuestionDrafts.GetUntracked()[questionID]; !ok {
		return
	}
	s.QuestionDrafts.Update(func(m questionDraftMap) questionDraftMap {
		next := copyQuestionDrafts(m)
		delete(next, questionID)
		return next
	})
}

// takeQuestionDraft forgets a question's draft and answer as they are sent, and returns what puts them back when they did not arrive, unless something else was entered since.
func (s *AppState) takeQuestionDraft(questionID string) (restore func()) {
	answer, answered := s.QuestionAnswers.GetUntracked()[questionID]
	draft, drafted := s.QuestionDrafts.GetUntracked()[questionID]
	s.clearQuestionDraft(questionID)
	return func() {
		answers, drafts := maps.Clone(s.QuestionAnswers.GetUntracked()), copyQuestionDrafts(s.QuestionDrafts.GetUntracked())
		if _, ok := answers[questionID]; ok || len(drafts[questionID]) > 0 {
			return
		}
		if answered {
			answers[questionID] = answer
			s.QuestionAnswers.Set(answers)
		}
		if drafted {
			drafts[questionID] = draft
			s.QuestionDrafts.Set(drafts)
		}
	}
}

// QuestionAnswer is a pending question's answer as the user builds it: the option picked or the text typed for each of its questions by answer key (QuestionAnswerKey), comma-joined for a multiple choice, the question the digit keys answer, and the notes, a form's free-text answer or a plan's feedback.
type QuestionAnswer struct {
	Picked map[string]string
	Active int
	Notes  string
}

// QuestionAnswerKey is the key a question's answer goes under: its header, else its text.
func QuestionAnswerKey(item protocol.SessionQuestionItem) string {
	return cmp.Or(item.Header, item.Question)
}

// QuestionAnswerOf returns q's answer so far (tracked). Until the user picks, each single-choice question has its first option picked.
func (s *AppState) QuestionAnswerOf(q protocol.SessionQuestionRequest) QuestionAnswer {
	if a, ok := s.QuestionAnswers.Get()[q.ID]; ok {
		return a
	}
	var picked map[string]string
	for i := range q.Questions {
		item := &q.Questions[i]
		if len(item.Options) > 0 && !item.MultiSelect {
			if picked == nil {
				picked = make(map[string]string, len(q.Questions))
			}
			picked[QuestionAnswerKey(*item)] = item.Options[0].Label
		}
	}
	return QuestionAnswer{Picked: picked}
}

// updateQuestionAnswer replaces q's answer with what edit makes of a copy of it.
func (s *AppState) updateQuestionAnswer(q protocol.SessionQuestionRequest, edit func(a *QuestionAnswer)) {
	a := core.Untracked(s.Scope, func() QuestionAnswer { return s.QuestionAnswerOf(q) })
	if a.Picked == nil {
		a.Picked = make(map[string]string, 1)
	} else {
		a.Picked = maps.Clone(a.Picked)
	}
	edit(&a)
	s.QuestionAnswers.Update(func(m map[string]QuestionAnswer) map[string]QuestionAnswer {
		next := maps.Clone(m)
		if next == nil {
			next = map[string]QuestionAnswer{}
		}
		next[q.ID] = a
		return next
	})
}

// PickQuestionOption picks option label of q's question index: a single choice replaces the pick and moves the digit keys on to the next question, a multiple choice toggles it.
func (s *AppState) PickQuestionOption(q protocol.SessionQuestionRequest, index int, label string) {
	if index < 0 || index >= len(q.Questions) {
		return
	}
	item := q.Questions[index]
	key := QuestionAnswerKey(item)
	s.updateQuestionAnswer(q, func(a *QuestionAnswer) {
		a.Active = index
		if !item.MultiSelect {
			a.Picked[key] = label
			if index+1 < len(q.Questions) {
				a.Active = index + 1
			}
			return
		}
		var parts []string
		found := false
		for _, p := range strings.Split(a.Picked[key], ", ") {
			switch p = strings.TrimSpace(p); {
			case p == "":
			case p == label:
				found = true
			default:
				parts = append(parts, p)
			}
		}
		if !found {
			parts = append(parts, label)
		}
		a.Picked[key] = strings.Join(parts, ", ")
	})
}

// SetQuestionAnswer sets the typed answer to q's question index.
func (s *AppState) SetQuestionAnswer(q protocol.SessionQuestionRequest, index int, text string) {
	s.updateQuestionAnswer(q, func(a *QuestionAnswer) { a.Picked[QuestionAnswerKey(q.Questions[index])] = text })
}

// PickQuestionDigit picks option n (from 1) of the question q's digit keys answer, and sends the answer when that was a single choice on its last question. It reports whether n named an option.
func (s *AppState) PickQuestionDigit(q protocol.SessionQuestionRequest, n int) bool {
	i := core.Untracked(s.Scope, func() QuestionAnswer { return s.QuestionAnswerOf(q) }).Active
	if q.Kind == QuestionKindPlan || i >= len(q.Questions) || n < 1 || n > len(q.Questions[i].Options) {
		return false
	}
	item := q.Questions[i]
	s.PickQuestionOption(q, i, item.Options[n-1].Label)
	if !item.MultiSelect && i == len(q.Questions)-1 {
		s.SubmitQuestion(q)
	}
	return true
}

// SetQuestionNotes sets q's notes: a form's free-text answer or a plan's feedback.
func (s *AppState) SetQuestionNotes(q protocol.SessionQuestionRequest, notes string) {
	s.updateQuestionAnswer(q, func(a *QuestionAnswer) { a.Notes = notes })
}

// QuestionKindPlan is the kind of a pending question that asks to approve a plan.
const QuestionKindPlan = "plan"

// SubmitQuestion sends q's answer: a form's picks with its notes and attachments, or a plan's approval with its feedback.
func (s *AppState) SubmitQuestion(q protocol.SessionQuestionRequest) {
	a := core.Untracked(s.Scope, func() QuestionAnswer { return s.QuestionAnswerOf(q) })
	notes := strings.TrimSpace(a.Notes)
	req := protocol.QuestionAnswerRequest{SessionID: q.SessionID, QuestionID: q.ID, Approved: true}
	if q.Kind == QuestionKindPlan {
		req.Feedback = notes
		s.AnswerQuestion(req)
		return
	}
	req.Answers = maps.Clone(a.Picked)
	if notes != "" {
		if req.Answers == nil {
			req.Answers = make(map[string]string, 1)
		}
		req.Answers[protocol.QuestionNotes] = notes
	}
	req.Attachments = s.QuestionDraftAttachments(q.ID)
	s.AnswerQuestion(req)
}

// DeclineQuestion answers q with a refusal: a plan goes back for revision with its feedback.
func (s *AppState) DeclineQuestion(q protocol.SessionQuestionRequest) {
	a := core.Untracked(s.Scope, func() QuestionAnswer { return s.QuestionAnswerOf(q) })
	s.AnswerQuestion(protocol.QuestionAnswerRequest{SessionID: q.SessionID, QuestionID: q.ID, Feedback: strings.TrimSpace(a.Notes)})
}

// attachQuestionBytes uploads a file for one answer's draft, or keeps its data there for a session of another host.
func (s *AppState) attachQuestionBytes(sessionID, questionID, key, name, mimeType string, data []byte) {
	cl := s.Client()
	var cwd string
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID == sessionID {
			cwd = a.Cwd
			break
		}
	}
	_, remote := s.remoteHostOf(sessionID)
	if !remote && (cl == nil || cwd == "") || name == "" {
		return
	}
	n, size, limit := 0, len(data), FileUploadMaxBytes
	for _, atts := range s.QuestionDrafts.GetUntracked()[questionID] {
		n += len(atts)
		if remote {
			for _, a := range atts {
				size += base64.StdEncoding.DecodedLen(len(a.Data))
			}
		}
	}
	if remote {
		limit = remoteQuestionAttachmentBytes
	}
	if size > limit {
		s.NotifyError(locales.ComposerAttachmentTooLarge(s.Scope, name, formatMegabytes(limit)))
		return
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
	add := func(att protocol.SessionAttachment) {
		s.QuestionDrafts.Update(func(m questionDraftMap) questionDraftMap {
			next := copyQuestionDrafts(m)
			if next[questionID] == nil {
				next[questionID] = make(map[string][]protocol.SessionAttachment)
			}
			kept := make([]protocol.SessionAttachment, 0, len(next[questionID][key])+1)
			for _, a := range next[questionID][key] {
				if a.Path != att.Path {
					kept = append(kept, a)
				}
			}
			next[questionID][key] = append(kept, att)
			return next
		})
	}
	att := protocol.SessionAttachment{Type: "uploaded_file", Name: name, MimeType: mimeType, Path: protocol.AttachmentUploadPath(name)}
	if strings.HasPrefix(mimeType, "image/") {
		att.Type = "image"
	}
	if remote {
		att.Data = base64.StdEncoding.EncodeToString(data)
		add(att)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := cl.UploadFile(ctx, cwd, att.Path, mimeType, data); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		if att.Type == "image" && len(data) <= 512*1024 {
			att.Data = base64.StdEncoding.EncodeToString(data)
		}
		s.Scope.Post(func() { add(att) })
	}()
}

// copyQuestionDrafts copies the draft map down to the answer level, so an update never changes a map a reader still holds.
func copyQuestionDrafts(m questionDraftMap) questionDraftMap {
	next := make(questionDraftMap, len(m)+1)
	for q, draft := range m {
		cp := make(map[string][]protocol.SessionAttachment, len(draft))
		for k, atts := range draft {
			cp[k] = atts
		}
		next[q] = cp
	}
	return next
}
