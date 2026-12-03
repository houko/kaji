//go:build !js

package server

import (
	"encoding/base64"
	"fmt"
	"path"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// maxQuestionAttachmentBytes matches the binary upload limit, as an inline attachment takes the same path into the agent's directory.
const maxQuestionAttachmentBytes = 16 * 1024 * 1024

// saveQuestionAttachments writes the attachments a client sent inline (Data without Path) into the agent's directory, where uploaded ones already are, so the answer names every attachment by a saved path.
func (d *Daemon) saveQuestionAttachments(req protocol.QuestionAnswerRequest) (protocol.QuestionAnswerRequest, error) {
	if len(req.Attachments) == 0 {
		return req, nil
	}
	snap, ok := d.agents.Get(req.AgentID)
	if !ok {
		return req, fmt.Errorf("agent %q not found", req.AgentID)
	}
	out := make(map[string][]protocol.AgentAttachment, len(req.Attachments))
	for key, atts := range req.Attachments {
		saved := make([]protocol.AgentAttachment, 0, len(atts))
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
