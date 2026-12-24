package workspace

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo/ui/commitgraph"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGraphRefs(t *testing.T) {
	got := graphRefs(protocol.GitCommit{Refs: []string{"ignored"}, RefList: []protocol.GitRef{
		{Name: "feat/x", Kind: protocol.GitRefBranch},
		{Name: "main", Kind: protocol.GitRefBranch, Current: true},
		{Name: "origin/main", Kind: protocol.GitRefRemote},
		{Name: "v1", Kind: protocol.GitRefTag},
		{Name: "later", Kind: "a kind of a newer daemon"},
	}})
	want := []commitgraph.Ref{
		{Name: "feat/x", Kind: commitgraph.RefBranch},
		{Name: "main", Kind: commitgraph.RefHead, Current: true},
		{Name: "origin/main", Kind: commitgraph.RefRemote},
		{Name: "v1", Kind: commitgraph.RefTag},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("graphRefs = %+v, want %+v", got, want)
	}
	// An older daemon sends short names only.
	got = graphRefs(protocol.GitCommit{Refs: []string{"HEAD -> main", "tag: v1", "origin/main", "topic", "HEAD"}})
	want = []commitgraph.Ref{
		{Name: "main", Kind: commitgraph.RefHead, Current: true},
		{Name: "v1", Kind: commitgraph.RefTag},
		{Name: "origin/main", Kind: commitgraph.RefRemote},
		{Name: "topic", Kind: commitgraph.RefBranch},
		{Name: "HEAD", Kind: commitgraph.RefHead, Current: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("graphRefs of short names = %+v, want %+v", got, want)
	}
}
