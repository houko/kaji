package reviewdata

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func ToolIcon(d *protocol.ToolCallDetail) func() *core.SVG {
	if d == nil {
		return lucide.Wrench
	}
	switch d.Type {
	case protocol.ToolDetailShell:
		return lucide.SquareTerminal
	case protocol.ToolDetailRead:
		return lucide.Eye
	case protocol.ToolDetailEdit, protocol.ToolDetailWrite:
		return lucide.Pencil
	case protocol.ToolDetailSearch:
		return lucide.Search
	case protocol.ToolDetailFetch:
		return lucide.Globe
	case protocol.ToolDetailSubAgent:
		return lucide.Bot
	default:
		return lucide.Wrench
	}
}

// ToolOutput is what a tool call was given and what came of it, "" when it left nothing.
func ToolOutput(d *protocol.ToolCallDetail) string {
	if d == nil {
		return ""
	}
	hasDiff := d.OldString != "" || d.NewString != ""
	n := 0
	if d.Command != "" {
		n += 2 + len(d.Command) + 1
	}
	if hasDiff {
		if d.FilePath != "" {
			n += 4 + len(d.FilePath) + 1
		}
		if d.OldString != "" {
			n += 2 + len(d.OldString) + 1
		}
		if d.NewString != "" {
			n += 2 + len(d.NewString) + 1
		}
	}
	if d.Output != "" {
		n += len(d.Output) + 1
	}
	if d.ExitCode != nil {
		n += 18
	}
	if n == 0 {
		if d.Content != "" {
			return d.Content
		}
		return ToolInput(d)
	}
	// Fast path when only Output is present (avoid copying large tool outputs).
	if d.Command == "" && !hasDiff && d.ExitCode == nil {
		return d.Output
	}
	var b strings.Builder
	b.Grow(n)
	writePart := func(prefix, text string) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(prefix)
		b.WriteString(text)
	}
	if d.Command != "" {
		writePart("$ ", d.Command)
	}
	if hasDiff {
		if d.FilePath != "" {
			writePart("--- ", d.FilePath)
		}
		if d.OldString != "" {
			writePart("- ", d.OldString)
		}
		if d.NewString != "" {
			writePart("+ ", d.NewString)
		}
	}
	if d.Output != "" {
		writePart("", d.Output)
	}
	if d.ExitCode != nil {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		var numBuf [24]byte
		b.WriteString("[exit ")
		b.Write(strconv.AppendInt(numBuf[:0], int64(*d.ExitCode), 10))
		b.WriteByte(']')
	}
	return b.String()
}

func ToolSummary(d *protocol.ToolCallDetail) string {
	if d == nil {
		return ""
	}
	if d.Command != "" {
		return d.Command
	}
	if d.FilePath != "" {
		return d.FilePath
	}
	if d.Query != "" {
		return d.Query
	}
	if d.URL != "" {
		return d.URL
	}
	return d.Description
}

func NonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
