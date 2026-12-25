//go:build !js

package server

import (
	"encoding/base64"
	"fmt"
	"path"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxQuestionAttachmentBytes matches the binary upload limit, as an inline attachment takes the same path into the session's directory.
const maxQuestionAttachmentBytes = 16 * 1024 * 1024

// saveQuestionAttachments writes the attachments a client sent inline (Data without Path) into the session's directory, where uploaded ones already are, so the answer names every attachment by a saved path.
func (d *Daemon) saveQuestionAttachments(req protocol.QuestionAnswerRequest) (protocol.QuestionAnswerRequest, error) {
	if len(req.Attachments) == 0 {
		return req, nil
	}
	snap, ok := d.sessions.Get(req.SessionID)
	if !ok {
		return req, fmt.Errorf("session %q not found", req.SessionID)
	}
	// Refuse before writing anything: an answer to a question no longer pending, or with more files than an answer takes, would leave its files behind in the session's directory.
	pending := false
	for _, q := range snap.PendingQuestions {
		pending = pending || q.ID == req.QuestionID
	}
	if !pending {
		return req, fmt.Errorf("question %q not pending", req.QuestionID)
	}
	total := 0
	for _, atts := range req.Attachments {
		total += len(atts)
	}
	if total > protocol.MaxQuestionAttachments {
		return req, fmt.Errorf("an answer takes at most %d attachments", protocol.MaxQuestionAttachments)
	}
	out := make(map[string][]protocol.SessionAttachment, len(req.Attachments))
	for key, atts := range req.Attachments {
		saved := make([]protocol.SessionAttachment, 0, len(atts))
		for _, a := range atts {
			if a.Path == "" && a.Data != "" {
				data, err := base64.StdEncoding.DecodeString(a.Data)
				if err != nil {
					return req, fmt.Errorf("attachment %q: %w", a.Name, err)
				}
				if len(data) > maxQuestionAttachmentBytes {
					return req, fmt.Errorf("attachment %q exceeds 16 MiB", a.Name)
				}
				name := path.Base(strings.ReplaceAll(a.Name, "\\", "/"))
				if name == "" || name == "." || name == "/" {
					return req, fmt.Errorf("attachment has no name")
				}
				rel := protocol.AttachmentUploadPath(name)
				if err := d.files.WriteBytes(snap.Cwd, rel, data); err != nil {
					return req, err
				}
				a.Path, a.Data = rel, ""
			}
			saved = append(saved, a)
		}
		out[key] = saved
	}
	req.Attachments = out
	return req, nil
}
