// Package markup holds the marks a user draws over a picture before it is sent: boxes, arrows, pen strokes and numbered notes.
package markup

import (
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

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

// sharedCap tracks the committed length of a persistent copy-on-branch backing slice.
// Linear appends claim the next slot via atomic CAS in O(1); any fork from an earlier
// length sees a mismatched committed count and clones into a fresh backing slice.
type sharedCap struct {
	committed atomic.Int64
}

func newSharedCap(n int) *sharedCap {
	c := &sharedCap{}
	c.committed.Store(int64(n))
	return c
}

// Mark is one thing drawn on the picture. Its points are in the picture's pixels: the stroke of a Pen, one or two corners of a Note, else the start and the end.
type Mark struct {
	ID     int
	Tool   Tool
	Points []core.Point

	pointsCap *sharedCap
}

// Begin starts a mark of tool at p.
func Begin(tool Tool, p core.Point) Mark {
	if tool == Pen {
		pts := make([]core.Point, 1, 16)
		pts[0] = p
		return Mark{Tool: tool, Points: pts, pointsCap: newSharedCap(1)}
	}
	return Mark{Tool: tool, Points: []core.Point{p}}
}

// To is the mark as the pointer reaches p. A Pen keeps the way there, and skips points closer than half a unit to its last.
func (m Mark) To(p core.Point, unit float32) Mark {
	if m.Tool != Pen {
		m.Points = []core.Point{m.Points[0], p}
		m.pointsCap = nil
		return m
	}
	n := len(m.Points)
	last := m.Points[n-1]
	dx := float64(p.X - last.X)
	dy := float64(p.Y - last.Y)
	minDist := float64(unit) * 0.5
	if dx*dx+dy*dy >= minDist*minDist {
		if m.pointsCap != nil && cap(m.Points) > n && m.pointsCap.committed.CompareAndSwap(int64(n), int64(n+1)) {
			m.Points = append(m.Points[:n], p)
		} else {
			nextCap := max(16, n*2)
			pts := make([]core.Point, n+1, nextCap)
			copy(pts, m.Points)
			pts[n] = p
			m.Points = pts
			m.pointsCap = newSharedCap(n + 1)
		}
	}
	return m
}

// Drawn reports whether the mark is large enough to have been meant. A Note counts at any size, as a drag that short is a press.
func (m Mark) Drawn(unit float32) bool {
	if m.Tool == Note {
		return len(m.Points) > 0
	}
	if len(m.Points) < 2 {
		return false
	}
	origin := m.Points[0]
	thresh := float64(3 * unit)
	threshSq := thresh * thresh
	for _, p := range m.Points[1:] {
		dx := float64(p.X - origin.X)
		dy := float64(p.Y - origin.Y)
		if dx*dx+dy*dy >= threshSq {
			return true
		}
	}
	return false
}

// Unit is the width of a stroke on a picture of size, in its pixels, so that marks look alike on every picture shown at about the same size.
func Unit(size core.Size) float32 { return max(float32(max(size.Width, size.Height))/320, 2) }

// Sheet is the marks on one picture with the steps to undo and redo. It never changes: each method returns the sheet that follows.
type Sheet struct {
	marks      []Mark
	texts      map[int]string
	undo, redo [][]Mark
	last       int

	marksCap *sharedCap
	undoCap  *sharedCap
	redoCap  *sharedCap
}

func (s Sheet) Marks() []Mark { return s.marks[:len(s.marks):len(s.marks)] }
func (s Sheet) Empty() bool   { return len(s.marks) == 0 }
func (s Sheet) CanUndo() bool { return len(s.undo) > 0 }
func (s Sheet) CanRedo() bool { return len(s.redo) > 0 }

func appendPersistent[T any](s []T, sc *sharedCap, v T) ([]T, *sharedCap) {
	n := len(s)
	if sc != nil && cap(s) > n && sc.committed.CompareAndSwap(int64(n), int64(n+1)) {
		return append(s[:n], v), sc
	}
	nextCap := max(8, n*2)
	out := make([]T, n+1, nextCap)
	copy(out, s)
	out[n] = v
	return out, newSharedCap(n + 1)
}

func (s Sheet) step(marks []Mark, marksCap *sharedCap) Sheet {
	s.undo, s.undoCap = appendPersistent(s.undo, s.undoCap, s.marks[:len(s.marks):len(s.marks)])
	s.redo, s.redoCap = nil, nil
	s.marks, s.marksCap = marks, marksCap
	return s
}

// Add puts m on the sheet and returns the sheet with the mark's ID.
func (s Sheet) Add(m Mark) (Sheet, int) {
	s.last++
	m.ID = s.last
	marks, mc := appendPersistent(s.marks, s.marksCap, m)
	return s.step(marks, mc), m.ID
}

// Remove takes the mark id off the sheet, as a step that can be undone.
func (s Sheet) Remove(id int) Sheet {
	i := slices.IndexFunc(s.marks, func(m Mark) bool { return m.ID == id })
	if i < 0 {
		return s
	}
	out := make([]Mark, len(s.marks)-1)
	copy(out, s.marks[:i])
	copy(out[i:], s.marks[i+1:])
	return s.step(out, nil)
}

func (s Sheet) Undo() Sheet {
	if !s.CanUndo() {
		return s
	}
	last := len(s.undo) - 1
	s.redo, s.redoCap = appendPersistent(s.redo, s.redoCap, s.marks[:len(s.marks):len(s.marks)])
	s.marks, s.marksCap = s.undo[last], nil
	s.undo, s.undoCap = s.undo[:last], nil
	return s
}

func (s Sheet) Redo() Sheet {
	if !s.CanRedo() {
		return s
	}
	last := len(s.redo) - 1
	s.undo, s.undoCap = appendPersistent(s.undo, s.undoCap, s.marks[:len(s.marks):len(s.marks)])
	s.marks, s.marksCap = s.redo[last], nil
	s.redo, s.redoCap = s.redo[:last], nil
	return s
}

// Text is what the note id says. It outlives undoing the note, so redoing brings it back.
func (s Sheet) Text(id int) string { return s.texts[id] }

func (s Sheet) SetText(id int, text string) Sheet {
	if cur, ok := s.texts[id]; ok && cur == text {
		return s
	}
	texts := maps.Clone(s.texts)
	if texts == nil {
		texts = map[int]string{id: text}
	} else {
		texts[id] = text
	}
	s.texts = texts
	return s
}

// Notes are the notes in the order their numbers count.
func (s Sheet) Notes() []Mark {
	count := 0
	for _, m := range s.marks {
		if m.Tool == Note {
			count++
		}
	}
	if count == 0 {
		return nil
	}
	out := make([]Mark, 0, count)
	for _, m := range s.marks {
		if m.Tool == Note {
			out = append(out, m)
		}
	}
	return out
}

// Prompt lists what the notes on the picture called name say, by the numbers they carry on it; "" when none says anything.
func (s Sheet) Prompt(name string) string {
	if len(s.texts) == 0 || len(s.marks) == 0 {
		return ""
	}
	est := 0
	for _, m := range s.marks {
		if m.Tool == Note {
			if raw := s.texts[m.ID]; raw != "" {
				est += len(raw) + 8
			}
		}
	}
	if est == 0 {
		return ""
	}
	var b strings.Builder
	var numBuf [24]byte
	noteNum := 0
	for _, m := range s.marks {
		if m.Tool != Note {
			continue
		}
		noteNum++
		raw := s.texts[m.ID]
		if raw == "" {
			continue
		}
		wrote := false
		writeNotePrefix := func() {
			if b.Len() == 0 {
				b.Grow(len(name) + 1 + est)
				b.WriteString(name)
				b.WriteByte(':')
			}
			b.WriteByte('\n')
			b.Write(strconv.AppendInt(numBuf[:0], int64(noteNum), 10))
			b.WriteString(". ")
		}
		i := 0
		for i < len(raw) {
			// Skip whitespace (ASCII fast path + full unicode.IsSpace).
			for i < len(raw) {
				c := raw[i]
				if c < utf8.RuneSelf {
					if c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r' {
						i++
						continue
					}
					break
				}
				r, sz := utf8.DecodeRuneInString(raw[i:])
				if unicode.IsSpace(r) {
					i += sz
					continue
				}
				break
			}
			if i >= len(raw) {
				break
			}
			start := i
			for i < len(raw) {
				c := raw[i]
				if c < utf8.RuneSelf {
					if c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r' {
						break
					}
					i++
					continue
				}
				r, sz := utf8.DecodeRuneInString(raw[i:])
				if unicode.IsSpace(r) {
					break
				}
				i += sz
			}
			if !wrote {
				writeNotePrefix()
				wrote = true
			} else {
				b.WriteByte(' ')
			}
			b.WriteString(raw[start:i])
		}
	}
	return b.String()
}

// FileName is what the marked copy of the picture called name is called, as a file of type ext.
func FileName(name, ext string) string {
	base := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if base == "" || base == "." || base == "/" {
		base = "picture"
	}
	return strings.TrimSuffix(base, "-marked") + "-marked" + ext
}
