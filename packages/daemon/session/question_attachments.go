package session

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// foldQuestionAttachments appends the paths of each answer's attachments to that answer's text, so every provider's answer translator hands them to the session unchanged (t3code's question attachments). Paths resolve against the session's working directory and must stay inside it; the result carries no Attachments.
func foldQuestionAttachments(req protocol.QuestionAnswerRequest, cwd string) (protocol.QuestionAnswerRequest, error) {
	if len(req.Attachments) == 0 {
		return req, nil
	}
	total := 0
	for _, atts := range req.Attachments {
		total += len(atts)
	}
	if total > protocol.MaxQuestionAttachments {
		return req, fmt.Errorf("an answer takes at most %d attachments", protocol.MaxQuestionAttachments)
	}
	answers := make(map[string]string, len(req.Answers)+len(req.Attachments))
	for k, v := range req.Answers {
		answers[k] = v
	}
	keys := make([]string, 0, len(req.Attachments))
	for k := range req.Attachments {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		var paths []string
		for _, a := range req.Attachments[key] {
			p, err := attachmentPathIn(cwd, a.Path)
			if err != nil {
				return req, err
			}
			paths = append(paths, p)
		}
		if len(paths) == 0 {
			continue
		}
		var b strings.Builder
		if text := strings.TrimSpace(answers[key]); text != "" {
			b.WriteString(text)
			b.WriteString("\n\n")
		}
		b.WriteString("Attached files:")
		for _, p := range paths {
			b.WriteString("\n- ")
			b.WriteString(p)
		}
		answers[key] = b.String()
	}
	req.Answers = answers
	req.Attachments = nil
	return req, nil
}

// attachmentPathIn resolves an attachment's path against cwd, refusing one that is missing or points outside it.
func attachmentPathIn(cwd, p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", fmt.Errorf("attachment has no saved path")
	}
	root := filepath.Clean(cwd)
	full := filepath.Clean(filepath.FromSlash(p))
	if !filepath.IsAbs(full) {
		full = filepath.Join(root, full)
	}
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("attachment %q is outside the session's directory", p)
	}
	return full, nil
}
