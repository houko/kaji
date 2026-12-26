package state

import (
	"cmp"
	"context"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolPictures are the pictures the tool call of row returned, which the host keeps by their IDs.
func ToolPictures(row protocol.TimelineRow) []Picture {
	d := row.Item.Detail
	if row.Item.Type != protocol.TimelineToolCall || d == nil || len(d.Pictures) == 0 {
		return nil
	}
	out := make([]Picture, 0, len(d.Pictures))
	for _, p := range d.Pictures {
		out = append(out, Picture{Name: cmp.Or(d.Description, row.Item.ToolName), SessionID: row.SessionID, ID: p.ID})
	}
	return out
}

// ReadToolPicture reads a picture of ToolPictures, no longer on either side than maxSide pixels when that is not 0.
func (s *AppState) ReadToolPicture(ctx context.Context, p Picture, maxSide int) ([]byte, error) {
	cl := s.Client()
	if cl == nil {
		return nil, errors.New("no host is connected")
	}
	return cl.DownloadToolPicture(ctx, p.SessionID, p.ID, maxSide)
}
