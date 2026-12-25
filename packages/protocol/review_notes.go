package protocol

import (
	"fmt"
	"strings"
	"time"
)

// Diff review notes (Orca's diff comments): line-anchored notes on a workspace's diff that the daemon keeps, so they survive restarts, reach every client and stay pinned after they were sent to a session until resolved.
const (
	MsgReviewNoteListReq      = "review_note.list.request"
	MsgReviewNoteListResp     = "review_note.list.response"
	MsgReviewNoteUpsertReq    = "review_note.upsert.request"
	MsgReviewNoteUpsertResp   = "review_note.upsert.response"
	MsgReviewNoteDeleteReq    = "review_note.delete.request"
	MsgReviewNoteDeleteResp   = "review_note.delete.response"
	MsgReviewNoteResolveReq   = "review_note.resolve.request"
	MsgReviewNoteResolveResp  = "review_note.resolve.response"
	MsgReviewNoteMarkSentReq  = "review_note.mark_sent.request"
	MsgReviewNoteMarkSentResp = "review_note.mark_sent.response"
	// MsgReviewNotesEvent carries a workspace's complete note list (ReviewNotesUpdate) whenever one of its notes changes.
	MsgReviewNotesEvent = "review_note.updated"
)

// ReviewNoteSide is the side of the diff a note is on.
type ReviewNoteSide string

const (
	ReviewNoteSideNew ReviewNoteSide = "new"
	ReviewNoteSideOld ReviewNoteSide = "old"
)

// ReviewNote is one note on lines StartLine to EndLine (both included, from 0) of a file's side in a workspace's diff. AnchorText is the text of those lines when the note was written: fetching notes moves each to where that text now is, and marks it Outdated when the text is gone.
type ReviewNote struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspaceId"`
	File        string         `json:"file"`
	StartLine   int            `json:"startLine"`
	EndLine     int            `json:"endLine"`
	Side        ReviewNoteSide `json:"side,omitempty"`
	Body        string         `json:"body"`
	Resolved    bool           `json:"resolved,omitempty"`
	// SentAt is when the note last went to a session, zero while it never did.
	SentAt     time.Time `json:"sentAt,omitzero"`
	AnchorText string    `json:"anchorText,omitempty"`
	// Outdated is computed on fetch: AnchorText is no longer in the file.
	Outdated  bool      `json:"outdated,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	// Review session findings: ReviewID is the review run that wrote the note, AuthorSessionID its reviewer session and SessionID the session whose changes it reviewed; Severity and Check grade the finding. Notes people write leave them empty.
	ReviewID        string         `json:"reviewId,omitempty"`
	AuthorSessionID string         `json:"authorSessionId,omitempty"`
	SessionID       string         `json:"sessionId,omitempty"`
	Severity        ReviewSeverity `json:"severity,omitempty"`
	Check           string         `json:"check,omitempty"`
}

// OnOldSide reports whether the note is on the diff's old side; notes without a side are on the new one.
func (n ReviewNote) OnOldSide() bool { return n.Side == ReviewNoteSideOld }

// ReviewNotesUpdate is a workspace's complete note list, in the order they were written: the list, upsert, delete, resolve and mark-sent replies and the MsgReviewNotesEvent payload.
type ReviewNotesUpdate struct {
	WorkspaceID string       `json:"workspaceId"`
	Notes       []ReviewNote `json:"notes"`
}

type ReviewNoteListRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// ReviewNoteUpsertRequest adds notes to a workspace or replaces their location and body; a note without an ID gets one.
type ReviewNoteUpsertRequest struct {
	WorkspaceID string       `json:"workspaceId"`
	Notes       []ReviewNote `json:"notes"`
}

// ReviewNoteDeleteRequest deletes the notes with IDs, or every note of the workspace with All.
type ReviewNoteDeleteRequest struct {
	WorkspaceID string   `json:"workspaceId"`
	IDs         []string `json:"ids,omitempty"`
	All         bool     `json:"all,omitempty"`
}

// ReviewNoteResolveRequest resolves or reopens notes.
type ReviewNoteResolveRequest struct {
	WorkspaceID string   `json:"workspaceId"`
	IDs         []string `json:"ids"`
	Resolved    bool     `json:"resolved"`
}

// ReviewNoteMarkSentRequest records that notes went to a session now; they stay until resolved, so the next send includes them again.
type ReviewNoteMarkSentRequest struct {
	WorkspaceID string   `json:"workspaceId"`
	IDs         []string `json:"ids"`
}

// ReviewNoteAnchor is the text of lines start to end (from 0) of content, which a note on them keeps as its AnchorText.
func ReviewNoteAnchor(content string, start, end int) string {
	lines := strings.Split(content, "\n")
	if start < 0 || start > end || start >= len(lines) {
		return ""
	}
	return strings.Join(lines[start:min(end+1, len(lines))], "\n")
}

// ReanchorReviewNote follows a note's lines in content, the current text of its file's side (Orca's diff comment tracking): where its AnchorText still is at its lines it stays, else it moves to the copy of that text nearest them, and with no copy left it keeps its lines and is Outdated. Trailing whitespace is ignored when comparing lines. A note without AnchorText stays where it is.
func ReanchorReviewNote(n ReviewNote, content string) ReviewNote {
	n.Outdated = false
	if n.AnchorText == "" {
		return n
	}
	anchor := strings.Split(n.AnchorText, "\n")
	lines := strings.Split(content, "\n")
	matches := func(at int) bool {
		if at < 0 || at+len(anchor) > len(lines) {
			return false
		}
		for i, want := range anchor {
			if strings.TrimRight(lines[at+i], " \t\r") != strings.TrimRight(want, " \t\r") {
				return false
			}
		}
		return true
	}
	best := -1
	if matches(n.StartLine) {
		best = n.StartLine
	} else {
		for at := 0; at+len(anchor) <= len(lines); at++ {
			if matches(at) && (best < 0 || absInt(at-n.StartLine) < absInt(best-n.StartLine)) {
				best = at
			}
		}
	}
	if best < 0 {
		n.Outdated = true
		return n
	}
	n.StartLine, n.EndLine = best, best+len(anchor)-1
	return n
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ReviewCommentsPrompt is the review prompt builder shared by the diff pane's "Send notes to" menu, the PR panel's "Queue for session" and review session findings: heading, then one bullet per note at path:line (path:start-end for a range), marked with its severity and check when a reviewer wrote it, with the new-side lines around it when contents has the file.
func ReviewCommentsPrompt(heading string, notes []ReviewNote, contents map[string]string) string {
	const maxQuoted = 20
	var b strings.Builder
	b.WriteString(heading)
	b.WriteString("\n\n")
	for _, n := range notes {
		loc := n.File
		switch {
		case n.StartLine < 0:
		case n.EndLine > n.StartLine:
			loc = fmt.Sprintf("%s:%d-%d", n.File, n.StartLine+1, n.EndLine+1)
		default:
			loc = fmt.Sprintf("%s:%d", n.File, n.StartLine+1)
		}
		var marks []string
		if n.OnOldSide() {
			marks = append(marks, "removed lines")
		}
		if n.Outdated {
			marks = append(marks, "outdated")
		}
		if n.Severity != "" {
			marks = append(marks, string(n.Severity))
		}
		if n.Check != "" {
			marks = append(marks, "check "+n.Check)
		}
		if len(marks) > 0 {
			loc += " (" + strings.Join(marks, ", ") + ")"
		}
		fmt.Fprintf(&b, "- `%s`: %s\n", loc, n.Body)
		content := contents[n.File]
		if content == "" || n.StartLine < 0 || n.OnOldSide() || n.Outdated {
			continue
		}
		lines := strings.Split(content, "\n")
		start := max(n.StartLine-1, 0)
		end := min(max(n.EndLine, n.StartLine)+2, len(lines), start+maxQuoted)
		if start < end {
			b.WriteString("  ```\n")
			for i := start; i < end; i++ {
				fmt.Fprintf(&b, "  %d | %s\n", i+1, lines[i])
			}
			b.WriteString("  ```\n")
		}
	}
	return b.String()
}
