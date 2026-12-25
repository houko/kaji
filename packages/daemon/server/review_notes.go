//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleReviewNotesRPC serves the diff review notes (Orca's durable diff comments): list with re-anchoring, upsert, delete, resolve and mark sent. Every change pushes the workspace's notes to all clients.
func (d *Daemon) handleReviewNotesRPC(client *wsClient, sm protocol.SessionMessage) bool {
	var respType string
	var run func() (protocol.ReviewNotesUpdate, error)
	switch sm.Type {
	case protocol.MsgReviewNoteListReq:
		var req protocol.ReviewNoteListRequest
		respType = protocol.MsgReviewNoteListResp
		run = func() (protocol.ReviewNotesUpdate, error) {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return protocol.ReviewNotesUpdate{}, err
			}
			return d.listReviewNotes(req.WorkspaceID)
		}
	case protocol.MsgReviewNoteUpsertReq:
		var req protocol.ReviewNoteUpsertRequest
		respType = protocol.MsgReviewNoteUpsertResp
		run = func() (protocol.ReviewNotesUpdate, error) {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return protocol.ReviewNotesUpdate{}, err
			}
			return d.saveReviewNotes(req, false)
		}
	case protocol.MsgReviewNoteDeleteReq:
		var req protocol.ReviewNoteDeleteRequest
		respType = protocol.MsgReviewNoteDeleteResp
		run = func() (protocol.ReviewNotesUpdate, error) {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return protocol.ReviewNotesUpdate{}, err
			}
			return d.deleteReviewNotes(req)
		}
	case protocol.MsgReviewNoteResolveReq:
		var req protocol.ReviewNoteResolveRequest
		respType = protocol.MsgReviewNoteResolveResp
		run = func() (protocol.ReviewNotesUpdate, error) {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return protocol.ReviewNotesUpdate{}, err
			}
			return d.updateReviewNotes(req.WorkspaceID, req.IDs, func(n *protocol.ReviewNote) { n.Resolved = req.Resolved })
		}
	case protocol.MsgReviewNoteMarkSentReq:
		var req protocol.ReviewNoteMarkSentRequest
		respType = protocol.MsgReviewNoteMarkSentResp
		run = func() (protocol.ReviewNotesUpdate, error) {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return protocol.ReviewNotesUpdate{}, err
			}
			return d.markReviewNotesSent(req.WorkspaceID, req.IDs)
		}
	default:
		return false
	}
	update, err := run()
	if err != nil {
		d.sendSessionReply(client, respType, sm.RequestID, nil, err)
		return true
	}
	d.sendSessionReply(client, respType, sm.RequestID, update, nil)
	if sm.Type != protocol.MsgReviewNoteListReq {
		d.broadcastSessionEvent(protocol.MsgReviewNotesEvent, update)
	}
	return true
}

// listReviewNotes returns a workspace's notes re-anchored against its working tree.
func (d *Daemon) listReviewNotes(workspaceID string) (protocol.ReviewNotesUpdate, error) {
	d.reviewNotesMu.Lock()
	defer d.reviewNotesMu.Unlock()
	return d.anchoredReviewNotesLocked(workspaceID)
}

// reviewNotesRoot is the directory that the notes of a workspace at cwd name files from, as its diff does, and where cwd is below it: the repository root, or cwd itself outside git.
func (d *Daemon) reviewNotesRoot(cwd string) (root, dir string) {
	root, err := d.git.RepoRoot(context.Background(), cwd)
	if err != nil {
		return cwd, ""
	}
	// git resolves the links in the root's path.
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		if rel, err := files.InWorkspace(root, real); err == nil {
			dir = rel
		}
	}
	return root, dir
}

// anchoredReviewNotesLocked loads a workspace's notes and follows each new-side note's lines in the file as it now is on disk, storing the lines of the notes that moved. Old-side text depends on what the diff compares against, so those notes keep their lines here and the client places them in the diff it shows. A file that is gone marks its notes outdated; binary or oversized files leave them as they are.
func (d *Daemon) anchoredReviewNotesLocked(workspaceID string) (protocol.ReviewNotesUpdate, error) {
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.ReviewNotesUpdate{}, err
	}
	if !ok {
		return protocol.ReviewNotesUpdate{}, errors.New("workspace not found")
	}
	notes, err := d.store.ListReviewNotes(workspaceID)
	if err != nil {
		return protocol.ReviewNotesUpdate{}, err
	}
	type fileText struct {
		content string
		missing bool
		skip    bool
	}
	texts := map[string]fileText{}
	root, _ := d.reviewNotesRoot(ws.Cwd)
	for i, n := range notes {
		if n.OnOldSide() || n.AnchorText == "" {
			continue
		}
		ft, seen := texts[n.File]
		if !seen {
			res, err := d.files.Read(root, n.File)
			switch {
			case err != nil:
				ft.missing = true
			case res.Binary:
				ft.skip = true
			default:
				ft.content = res.Content
			}
			texts[n.File] = ft
		}
		if ft.skip {
			continue
		}
		if ft.missing {
			notes[i].Outdated = true
			continue
		}
		moved := protocol.ReanchorReviewNote(n, ft.content)
		if !moved.Outdated && (moved.StartLine != n.StartLine || moved.EndLine != n.EndLine) {
			saved, err := d.store.SaveReviewNote(moved)
			if err != nil {
				return protocol.ReviewNotesUpdate{}, err
			}
			moved.UpdatedAt = saved.UpdatedAt
		}
		notes[i] = moved
	}
	if notes == nil {
		notes = []protocol.ReviewNote{}
	}
	return protocol.ReviewNotesUpdate{WorkspaceID: workspaceID, Notes: notes}, nil
}

// saveReviewNotes adds or rewrites notes of one workspace. A rewrite replaces the location, body and anchor and keeps the note's resolved state, send time and creation time, which only their own requests change, and the review session authorship it was written with. Only the review runner writes notes as a reviewer (fromReviewer); a client's note never claims a reviewer's authorship.
func (d *Daemon) saveReviewNotes(req protocol.ReviewNoteUpsertRequest, fromReviewer bool) (protocol.ReviewNotesUpdate, error) {
	if len(req.Notes) == 0 {
		return protocol.ReviewNotesUpdate{}, errors.New("no notes to save")
	}
	d.reviewNotesMu.Lock()
	defer d.reviewNotesMu.Unlock()
	ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
	if err != nil || !ok {
		if err == nil {
			err = errors.New("workspace not found")
		}
		return protocol.ReviewNotesUpdate{}, err
	}
	for _, n := range req.Notes {
		n.WorkspaceID = req.WorkspaceID
		// The diff finds a file's notes by its name in git.
		if n.File = strings.TrimSpace(n.File); n.File != "" {
			n.File = path.Clean(n.File)
		}
		if filepath.IsAbs(n.File) {
			root, dir := d.reviewNotesRoot(ws.Cwd)
			if rel, err := files.InWorkspace(ws.Cwd, n.File); err == nil {
				n.File = path.Join(dir, rel)
			} else if rel, err := files.InWorkspace(root, n.File); err == nil {
				n.File = rel
			}
		}
		n.Body = strings.TrimSpace(n.Body)
		if n.File == "" || n.Body == "" {
			return protocol.ReviewNotesUpdate{}, errors.New("a review note needs a file and a body")
		}
		if n.StartLine < 0 || n.EndLine < n.StartLine {
			return protocol.ReviewNotesUpdate{}, errors.New("invalid review note lines")
		}
		if n.Side != protocol.ReviewNoteSideOld {
			n.Side = protocol.ReviewNoteSideNew
		}
		n.Resolved, n.SentAt, n.CreatedAt = false, time.Time{}, time.Time{}
		if !fromReviewer {
			n.ReviewID, n.AuthorSessionID, n.SessionID, n.Severity, n.Check = "", "", "", "", ""
		}
		if n.ID == "" {
			n.ID = "rn-" + uuid.NewString()[:12]
		} else if cur, ok, err := d.store.GetReviewNote(n.ID); err != nil {
			return protocol.ReviewNotesUpdate{}, err
		} else if ok {
			if cur.WorkspaceID != req.WorkspaceID {
				return protocol.ReviewNotesUpdate{}, errors.New("review note belongs to another workspace")
			}
			n.Resolved, n.SentAt, n.CreatedAt = cur.Resolved, cur.SentAt, cur.CreatedAt
			if !fromReviewer {
				n.ReviewID, n.AuthorSessionID, n.SessionID, n.Severity, n.Check = cur.ReviewID, cur.AuthorSessionID, cur.SessionID, cur.Severity, cur.Check
			}
		}
		if _, err := d.store.SaveReviewNote(n); err != nil {
			return protocol.ReviewNotesUpdate{}, err
		}
	}
	return d.anchoredReviewNotesLocked(req.WorkspaceID)
}

func (d *Daemon) deleteReviewNotes(req protocol.ReviewNoteDeleteRequest) (protocol.ReviewNotesUpdate, error) {
	if !req.All && len(req.IDs) == 0 {
		return protocol.ReviewNotesUpdate{}, errors.New("no notes to delete")
	}
	d.reviewNotesMu.Lock()
	defer d.reviewNotesMu.Unlock()
	ids := req.IDs
	if req.All {
		ids = nil
	}
	if err := d.store.DeleteReviewNotes(req.WorkspaceID, ids); err != nil {
		return protocol.ReviewNotesUpdate{}, err
	}
	return d.anchoredReviewNotesLocked(req.WorkspaceID)
}

// markReviewNotesSent records that the workspace's notes with ids went to a session now.
func (d *Daemon) markReviewNotesSent(workspaceID string, ids []string) (protocol.ReviewNotesUpdate, error) {
	now := time.Now().UTC()
	return d.updateReviewNotes(workspaceID, ids, func(n *protocol.ReviewNote) { n.SentAt = now })
}

// updateReviewNotes applies change to the workspace's notes with ids.
func (d *Daemon) updateReviewNotes(workspaceID string, ids []string, change func(*protocol.ReviewNote)) (protocol.ReviewNotesUpdate, error) {
	if len(ids) == 0 {
		return protocol.ReviewNotesUpdate{}, errors.New("no notes selected")
	}
	d.reviewNotesMu.Lock()
	defer d.reviewNotesMu.Unlock()
	notes, err := d.store.ListReviewNotes(workspaceID)
	if err != nil {
		return protocol.ReviewNotesUpdate{}, err
	}
	for _, n := range notes {
		if !slices.Contains(ids, n.ID) {
			continue
		}
		change(&n)
		if _, err := d.store.SaveReviewNote(n); err != nil {
			return protocol.ReviewNotesUpdate{}, err
		}
	}
	return d.anchoredReviewNotesLocked(workspaceID)
}
