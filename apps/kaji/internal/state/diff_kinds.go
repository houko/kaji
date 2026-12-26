package state

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/protocol/diffrank"
)

// DiffKind is how many lines a change adds to and removes from files of one kind.
type DiffKind struct {
	Kind                 diffrank.Kind
	Additions, Deletions int
}

// DiffKinds splits the lines files change into code, tests, generated files and documents, without the kinds that change none. It is nil for a change of one kind, of which the split says nothing.
func DiffKinds(files []protocol.CheckoutDiffFile) []DiffKind {
	var by [diffrank.KindDocuments + 1]DiffKind
	for i := range files {
		f := &files[i]
		k := &by[diffrank.KindOf(f.Path, f.Generated)]
		k.Additions += f.Additions
		k.Deletions += f.Deletions
	}
	var out []DiffKind
	for i, k := range by {
		if k.Additions+k.Deletions > 0 {
			k.Kind = diffrank.Kind(i)
			out = append(out, k)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}
