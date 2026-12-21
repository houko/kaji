//go:build !js

package projectcmd

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceStatusRequest(t *testing.T) {
	req, err := workspaceStatusRequest(true, " testing the fix ", "in-review")
	if err != nil || req.Comment == nil || *req.Comment != "testing the fix" || req.BoardStatus == nil || *req.BoardStatus != protocol.BoardInReview {
		t.Fatalf("comment and status: %+v %v", req, err)
	}
	req, err = workspaceStatusRequest(true, "", "")
	if err != nil || req.Comment == nil || *req.Comment != "" || req.BoardStatus != nil {
		t.Fatalf("clearing the comment: %+v %v", req, err)
	}
	if _, err := workspaceStatusRequest(false, "", ""); err == nil {
		t.Fatal("empty patch accepted")
	}
	if _, err := workspaceStatusRequest(false, "", "someday"); err == nil {
		t.Fatal("unknown status accepted")
	}
}
