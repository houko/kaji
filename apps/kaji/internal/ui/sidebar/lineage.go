package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TreeSlot is a workspace row's place in its section's tree: its nesting depth, its number of nested workspaces, and whether the section nests any workspace at all.
type TreeSlot struct {
	Depth, Children int
	Nested          bool
}

func ProvenanceIcon(p protocol.WorkspaceProvenance) func() *core.SVG {
	switch p {
	case protocol.ProvenanceCLI:
		return lucide.SquareTerminal
	case protocol.ProvenanceMCPSession:
		return lucide.Bot
	case protocol.ProvenanceOtherClient:
		return lucide.Smartphone
	case protocol.ProvenanceSchedule:
		return lucide.Clock
	case protocol.ProvenanceArena:
		return lucide.GitFork
	}
	return lucide.AppWindow
}
