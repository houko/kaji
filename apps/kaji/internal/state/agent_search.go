package state

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// FoldSearchText uses the shared search normalization for case, accents and whitespace.
func FoldSearchText(text string) string {
	return protocol.NormalizeSearchText(text)
}

// SearchTerms splits a query into folded terms. Every term must match a searchable field.
func SearchTerms(query string) []string {
	query = FoldSearchText(query)
	if query == "" {
		return nil
	}
	return strings.Fields(query)
}

// SearchMatches reports whether every query term occurs in the folded searchable fields.
func SearchMatches(query string, fields ...string) bool {
	terms := SearchTerms(query)
	if len(terms) == 0 {
		return true
	}
	var hay strings.Builder
	for _, field := range fields {
		if field == "" {
			continue
		}
		if hay.Len() > 0 {
			hay.WriteByte(' ')
		}
		hay.WriteString(FoldSearchText(field))
	}
	text := hay.String()
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

// WorkspaceSearchMatches searches the workspace identity, project name and its agents, including provider and model labels.
func WorkspaceSearchMatches(query string, workspace protocol.Workspace, projectName string, sessions []protocol.SessionSnapshot, extra ...string) bool {
	fields := append([]string{workspace.Title, workspace.Branch, workspace.Cwd, workspace.Comment, projectName}, extra...)
	for _, session := range sessions {
		if session.WorkspaceID != workspace.ID || session.Archived {
			continue
		}
		fields = append(fields, session.Title, session.Provider, session.Model, session.ProfileName, session.LastUserText, session.LastAssistantText)
	}
	return SearchMatches(query, fields...)
}
