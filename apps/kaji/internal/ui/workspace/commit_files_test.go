package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWithLoadedFilesKeepsTheOthers(t *testing.T) {
	files := []protocol.CheckoutDiffFile{{Path: "a.go", NewContent: "a"}, {Path: "go.sum", Deferred: true, Generated: true, GeneratedReason: protocol.GeneratedReasonLockfile}}
	got := withLoadedFiles(files, []protocol.CheckoutDiffFile{{Path: "go.sum", NewContent: "sums"}, {Path: "elsewhere"}})
	if len(got) != 2 || got[0].NewContent != "a" || got[1].NewContent != "sums" || got[1].Deferred || !got[1].Generated || got[1].GeneratedReason != protocol.GeneratedReasonLockfile {
		t.Errorf("files = %+v", got)
	}
	if !files[1].Deferred {
		t.Error("the files given were changed")
	}
}

func TestHasVersion(t *testing.T) {
	for _, tc := range []struct {
		f    protocol.CheckoutDiffFile
		want bool
	}{
		{protocol.CheckoutDiffFile{Status: "modified"}, true},
		{protocol.CheckoutDiffFile{Status: "added"}, true},
		{protocol.CheckoutDiffFile{Status: "deleted"}, false},
		{protocol.CheckoutDiffFile{Status: "modified", Binary: true}, false},
		{protocol.CheckoutDiffFile{Status: "modified", Deferred: true}, false},
		{protocol.CheckoutDiffFile{Status: "modified", TooLarge: true}, false},
	} {
		if got := hasVersion(tc.f); got != tc.want {
			t.Errorf("hasVersion(%+v) = %v", tc.f, got)
		}
	}
}
