package gitview

import (
	"io/fs"
	"strings"
)

// ConflictChoice selects which side(s) of a conflict hunk to keep.
type ConflictChoice int

const (
	ChoiceNone ConflictChoice = iota
	ChoiceOurs
	ChoiceTheirs
	ChoiceBoth
)

// ConflictBlock is either an unchanged context section or a parsed Git
// conflict hunk with optional base, ours, and theirs text.
type ConflictBlock struct {
	IsConflict  bool
	Text        string
	OursLabel   string
	TheirsLabel string
	Base        string
	Ours        string
	Theirs      string
	Choice      ConflictChoice
}

// ParseConflictBlocks splits conflicted file text into plain context blocks
// and Git conflict hunks (supporting both standard 2-way and diff3 markers).
func ParseConflictBlocks(text string) []ConflictBlock {
	if text == "" {
		return nil
	}
	var lines []string
	for line := range strings.Lines(text) {
		lines = append(lines, line)
	}
	var blocks []ConflictBlock
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() > 0 {
			blocks = append(blocks, ConflictBlock{Text: plain.String()})
			plain.Reset()
		}
	}
	for i := 0; i < len(lines); {
		trimmed := strings.TrimRight(lines[i], "\r\n")
		if !strings.HasPrefix(trimmed, "<<<<<<<") {
			plain.WriteString(lines[i])
			i++
			continue
		}
		oursLabel := strings.TrimSpace(strings.TrimPrefix(trimmed, "<<<<<<<"))
		j := i + 1
		var ours, base, theirs strings.Builder
		stage := 0 // 0=ours, 1=base, 2=theirs
		closed := false
		theirsLabel := ""
		for j < len(lines) {
			t := strings.TrimRight(lines[j], "\r\n")
			switch {
			case stage == 0 && strings.HasPrefix(t, "|||||||"):
				stage = 1
			case (stage == 0 || stage == 1) && strings.HasPrefix(t, "======="):
				stage = 2
			case stage == 2 && strings.HasPrefix(t, ">>>>>>>"):
				theirsLabel = strings.TrimSpace(strings.TrimPrefix(t, ">>>>>>>"))
				closed = true
			default:
				switch stage {
				case 0:
					ours.WriteString(lines[j])
				case 1:
					base.WriteString(lines[j])
				case 2:
					theirs.WriteString(lines[j])
				}
			}
			j++
			if closed {
				break
			}
		}
		if !closed {
			// Unterminated marker: keep remaining lines verbatim as plain text.
			for k := i; k < len(lines); k++ {
				plain.WriteString(lines[k])
			}
			break
		}
		flushPlain()
		blocks = append(blocks, ConflictBlock{
			IsConflict:  true,
			OursLabel:   oursLabel,
			TheirsLabel: theirsLabel,
			Base:        base.String(),
			Ours:        ours.String(),
			Theirs:      theirs.String(),
		})
		i = j
	}
	flushPlain()
	return blocks
}

// ConflictHunkCount counts conflict hunks and how many still need a choice.
func ConflictHunkCount(blocks []ConflictBlock) (total, unresolved int) {
	for _, b := range blocks {
		if b.IsConflict {
			total++
			if b.Choice == ChoiceNone {
				unresolved++
			}
		}
	}
	return total, unresolved
}

// BuildResolvedText assembles the resolved file content from blocks.
func BuildResolvedText(blocks []ConflictBlock) string {
	var out strings.Builder
	for _, b := range blocks {
		if !b.IsConflict {
			out.WriteString(b.Text)
			continue
		}
		switch b.Choice {
		case ChoiceOurs:
			out.WriteString(b.Ours)
		case ChoiceTheirs:
			out.WriteString(b.Theirs)
		case ChoiceBoth:
			out.WriteString(b.Ours)
			out.WriteString(b.Theirs)
		}
	}
	return out.String()
}

// ConflictStages reads index stages :1: (base), :2: (ours), and :3: (theirs)
// for a conflicted file. Missing stages return nil bytes.
func (g Git) ConflictStages(top, relPath string) (base, ours, theirs []byte, err error) {
	readStage := func(stage string) []byte {
		data, e := g.output(readTimeout, top, "--no-optional-locks", "show", stage+":"+relPath)
		if e != nil {
			return nil
		}
		return data
	}
	base = readStage(":1")
	ours = readStage(":2")
	theirs = readStage(":3")
	return base, ours, theirs, nil
}

// WriteAndStageConflict writes resolved bytes to top/relPath and stages it.
func (g Git) WriteAndStageConflict(top, relPath string, data []byte) error {
	full := g.join(top, relPath)
	perm := fs.FileMode(0o644)
	if info, err := g.stat(full); err == nil {
		perm = info.Mode.Perm()
		if perm == 0 {
			perm = 0o644
		}
	}
	if err := g.writeFile(full, data, perm); err != nil {
		return err
	}
	_, err := g.Run(top, "--literal-pathspecs", "add", "--", relPath)
	return err
}
