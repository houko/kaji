package markup

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func ids(marks []Mark) []int {
	out := []int{}
	for _, m := range marks {
		out = append(out, m.ID)
	}
	return out
}

func same(t *testing.T, what string, got []Mark, want ...int) {
	t.Helper()
	g := ids(got)
	if len(g) != len(want) {
		t.Fatalf("%s: marks %v, want %v", what, g, want)
	}
	for i := range g {
		if g[i] != want[i] {
			t.Fatalf("%s: marks %v, want %v", what, g, want)
		}
	}
}

func TestSheetSteps(t *testing.T) {
	var s Sheet
	add := func(tool Tool) int {
		next, id := s.Add(Begin(tool, core.Point{X: 1, Y: 1}))
		s = next
		return id
	}
	if s.CanUndo() || s.CanRedo() || !s.Empty() || s.Undo().CanRedo() {
		t.Fatal("an untouched sheet has steps")
	}
	add(Box)
	first := add(Note)
	add(Note)
	before := s
	s = s.SetText(first, "wrong color").Remove(first)
	same(t, "removed", s.Marks(), 1, 3)
	same(t, "the earlier sheet", before.Marks(), 1, 2, 3)
	s = s.Undo()
	same(t, "undone", s.Marks(), 1, 2, 3)
	if s.Text(first) != "wrong color" {
		t.Fatal("undoing the removal lost the note's text")
	}
	s = s.Undo().Undo()
	same(t, "undone thrice", s.Marks(), 1)
	same(t, "redone", s.Redo().Marks(), 1, 2)
	// A new mark ends what could be redone, and takes no ID of a mark that undoing hid.
	if id := add(Arrow); id != 4 || s.CanRedo() {
		t.Fatalf("new mark %d, redo %v", id, s.CanRedo())
	}
	// Redoing from one sheet must not write into another's steps.
	a, b := s.Undo(), s.Undo().Undo()
	same(t, "first branch", a.Redo().Marks(), 1, 4)
	same(t, "second branch", b.Redo().Redo().Marks(), 1, 4)
}

func TestNotesInThePrompt(t *testing.T) {
	var s Sheet
	s, _ = s.Add(Begin(Note, core.Point{}))
	s, _ = s.Add(Begin(Pen, core.Point{}))
	s, second := s.Add(Begin(Note, core.Point{}))
	if got := s.SetText(second, " \n").Prompt("a.png"); got != "" {
		t.Fatalf("notes that say nothing gave %q", got)
	}
	if got, want := s.SetText(second, "Too\n close ").Prompt("a.png"), "a.png:\n2. Too close"; got != want {
		t.Fatalf("prompt %q, want %q", got, want)
	}
}

func TestStroke(t *testing.T) {
	const unit = 4
	m := Begin(Pen, core.Point{})
	for x := range 10 {
		m = m.To(core.Point{X: core.Points(x)}, unit)
	}
	if len(m.Points) != 5 {
		t.Fatalf("the pen kept %d points, want one every 2 pixels", len(m.Points))
	}
	if m.Drawn(unit) {
		t.Fatal("a stroke of 8 pixels counts as drawn")
	}
	if !m.To(core.Point{X: 20}, unit).Drawn(unit) {
		t.Fatal("a stroke of 20 pixels does not count")
	}
	box := Begin(Box, core.Point{X: 5, Y: 5}).To(core.Point{X: 9, Y: 9}, unit).To(core.Point{X: 50, Y: 40}, unit)
	if len(box.Points) != 2 || box.Points[1] != (core.Point{X: 50, Y: 40}) || !box.Drawn(unit) {
		t.Fatalf("box %+v", box)
	}
	if !Begin(Note, core.Point{}).Drawn(unit) {
		t.Fatal("a note needs no size")
	}
}

func TestFileName(t *testing.T) {
	for name, want := range map[string]string{
		"screen.png":           "screen-marked.png",
		"screen-marked.png":    "screen-marked.png",
		"archive.v2.webp":      "archive.v2-marked.png",
		"":                     "picture-marked.png",
		".png":                 "picture-marked.png",
		"/tmp/dir/image.heic":  "image-marked.png",
		"no extension at all!": "no extension at all!-marked.png",
	} {
		if got := FileName(name, ".png"); got != want {
			t.Errorf("FileName(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestDraw draws every tool, with the unfinished marks a drag begins with.
func TestDraw(t *testing.T) {
	var marks []Mark
	for _, tool := range Tools {
		m := Begin(tool, core.Point{X: 10, Y: 10})
		marks = append(marks, m, m.To(core.Point{X: 10, Y: 10}, 2), m.To(core.Point{X: 60, Y: 40}, 2).To(core.Point{X: 90, Y: 10}, 2))
	}
	marks = append(marks, Mark{Tool: Box})
	var d core.Drawing
	Draw(&d, marks, 2)
	texts := 0
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillText {
			texts++
		}
	}
	if texts != 3 {
		t.Fatalf("%d numbers drawn for 3 notes", texts)
	}
}

func TestPenImmutabilityOnFork(t *testing.T) {
	base := Begin(Pen, core.Point{X: 0, Y: 0}).To(core.Point{X: 10, Y: 0}, 2)
	branchA := base.To(core.Point{X: 20, Y: 10}, 2).To(core.Point{X: 30, Y: 10}, 2)
	branchB := base.To(core.Point{X: 20, Y: -10}, 2).To(core.Point{X: 30, Y: -10}, 2)
	if len(base.Points) != 2 {
		t.Fatalf("base mutated: %v", base.Points)
	}
	if branchA.Points[2] != (core.Point{X: 20, Y: 10}) || branchB.Points[2] != (core.Point{X: 20, Y: -10}) {
		t.Fatalf("branches interfered: A=%v B=%v", branchA.Points, branchB.Points)
	}
}

func TestSheetImmutabilityOnBranch(t *testing.T) {
	var s Sheet
	for i := range 20 {
		s, _ = s.Add(Begin(Box, core.Point{X: core.Points(i), Y: 0}))
	}
	a, idA := s.Add(Begin(Arrow, core.Point{X: 1, Y: 1}))
	b, idB := s.Add(Begin(Note, core.Point{X: 2, Y: 2}))
	if len(s.Marks()) != 20 || a.Marks()[20].ID != idA || b.Marks()[20].ID != idB || a.Marks()[20].Tool != Arrow || b.Marks()[20].Tool != Note {
		t.Fatalf("sheet branch interfered: A=%+v B=%+v", a.Marks()[20], b.Marks()[20])
	}
}
