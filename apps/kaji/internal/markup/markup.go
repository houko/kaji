// Package markup holds the marks a user draws over a picture before it is sent: boxes, arrows, pen strokes and numbered notes.
package markup

import (
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// Tool is what a drag over the picture draws.
type Tool string

const (
	Box   Tool = "box"
	Arrow Tool = "arrow"
	Pen   Tool = "pen"
	// Note numbers a place, or a region when dragged, that a text beside the picture speaks about.
	Note Tool = "note"
)

// Tools are the tools in the order the toolbar shows them.
var Tools = []Tool{Box, Arrow, Pen, Note}

// Mark is one thing drawn on the picture. Its points are in the picture's pixels: the stroke of a Pen, one or two corners of a Note, else the start and the end.
type Mark struct {
	ID     int
	Tool   Tool
	Points []core.Point
}

// Begin starts a mark of tool at p.
func Begin(tool Tool, p core.Point) Mark { return Mark{Tool: tool, Points: []core.Point{p}} }

// To is the mark as the pointer reaches p. A Pen keeps the way there, and skips points closer than half a unit to its last.
func (m Mark) To(p core.Point, unit float32) Mark {
	if m.Tool != Pen {
		m.Points = []core.Point{m.Points[0], p}
		return m
	}
	if distance(m.Points[len(m.Points)-1], p) >= unit/2 {
		m.Points = append(slices.Clip(m.Points), p)
	}
	return m
}

// Drawn reports whether the mark is large enough to have been meant. A Note counts at any size, as a drag that short is a press.
func (m Mark) Drawn(unit float32) bool {
	if m.Tool == Note {
		return len(m.Points) > 0
	}
	for _, p := range m.Points {
		if distance(m.Points[0], p) >= 3*unit {
			return true
		}
	}
	return false
}

func distance(a, b core.Point) float32 {
	return float32(math.Hypot(float64(b.X-a.X), float64(b.Y-a.Y)))
}

// Unit is the width of a stroke on a picture of size, in its pixels, so that marks look alike on every picture shown at about the same size.
func Unit(size core.Size) float32 { return max(float32(max(size.Width, size.Height))/320, 2) }

// Sheet is the marks on one picture with the steps to undo and redo. It never changes: each method returns the sheet that follows.
type Sheet struct {
	marks      []Mark
	texts      map[int]string
	undo, redo [][]Mark
	last       int
}

func (s Sheet) Marks() []Mark { return s.marks }
func (s Sheet) Empty() bool   { return len(s.marks) == 0 }
func (s Sheet) CanUndo() bool { return len(s.undo) > 0 }
func (s Sheet) CanRedo() bool { return len(s.redo) > 0 }

func (s Sheet) step(marks []Mark) Sheet {
	s.undo, s.redo, s.marks = append(slices.Clip(s.undo), s.marks), nil, marks
	return s
}

// Add puts m on the sheet and returns the sheet with the mark's ID.
func (s Sheet) Add(m Mark) (Sheet, int) {
	s.last++
	m.ID = s.last
	return s.step(append(slices.Clip(s.marks), m)), m.ID
}

// Remove takes the mark id off the sheet, as a step that can be undone.
func (s Sheet) Remove(id int) Sheet {
	i := slices.IndexFunc(s.marks, func(m Mark) bool { return m.ID == id })
	if i < 0 {
		return s
	}
	return s.step(slices.Delete(slices.Clone(s.marks), i, i+1))
}

func (s Sheet) Undo() Sheet {
	if !s.CanUndo() {
		return s
	}
	last := len(s.undo) - 1
	s.redo, s.marks, s.undo = append(slices.Clip(s.redo), s.marks), s.undo[last], s.undo[:last]
	return s
}

func (s Sheet) Redo() Sheet {
	if !s.CanRedo() {
		return s
	}
	last := len(s.redo) - 1
	s.undo, s.marks, s.redo = append(slices.Clip(s.undo), s.marks), s.redo[last], s.redo[:last]
	return s
}

// Text is what the note id says. It outlives undoing the note, so redoing brings it back.
func (s Sheet) Text(id int) string { return s.texts[id] }

func (s Sheet) SetText(id int, text string) Sheet {
	texts := maps.Clone(s.texts)
	if texts == nil {
		texts = map[int]string{}
	}
	texts[id] = text
	s.texts = texts
	return s
}

// Notes are the notes in the order their numbers count.
func (s Sheet) Notes() []Mark {
	var out []Mark
	for _, m := range s.marks {
		if m.Tool == Note {
			out = append(out, m)
		}
	}
	return out
}

// Prompt lists what the notes on the picture called name say, by the numbers they carry on it; "" when none says anything.
func (s Sheet) Prompt(name string) string {
	var b strings.Builder
	for i, m := range s.Notes() {
		if text := strings.Join(strings.Fields(s.texts[m.ID]), " "); text != "" {
			b.WriteString("\n" + strconv.Itoa(i+1) + ". " + text)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return name + ":" + b.String()
}

// FileName is what the marked copy of the picture called name is called, as a file of type ext.
func FileName(name, ext string) string {
	base := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if base == "" || base == "." || base == "/" {
		base = "picture"
	}
	return strings.TrimSuffix(base, "-marked") + "-marked" + ext
}
