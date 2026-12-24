package gitview

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// opBisect is the Git write advancing or resetting a bisect session.
const opBisect = "bisect"

// BisectState holds the commits marked good or bad during a Git bisect.
type BisectState struct {
	Active bool
	Good   map[string]bool
	Bad    map[string]bool
}

// BisectRefs reads refs/bisect/* to identify commits marked good or bad.
func (g Git) BisectRefs(path string) (BisectState, error) {
	out, err := g.Run(path, "for-each-ref", "--format=%(refname)%00%(objectname)", "refs/bisect")
	if err != nil {
		return BisectState{}, err
	}
	return parseBisectRefs(out), nil
}

func parseBisectRefs(out string) BisectState {
	var st BisectState
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		name, hash, ok := strings.Cut(line, "\x00")
		if !ok || hash == "" {
			continue
		}
		switch {
		case name == "refs/bisect/bad":
			if st.Bad == nil {
				st.Bad = map[string]bool{}
			}
			st.Bad[hash] = true
		case strings.HasPrefix(name, "refs/bisect/good-"):
			if st.Good == nil {
				st.Good = map[string]bool{}
			}
			st.Good[hash] = true
		}
	}
	return st
}

// BisectStart begins a bisect session, optionally marking bad and good commits.
func (g Git) BisectStart(path, bad, good string) error {
	args := []string{"bisect", "start"}
	if bad != "" {
		args = append(args, bad)
		if good != "" {
			args = append(args, good)
		}
	}
	_, err := g.runFor(networkTimeout, path, args...)
	return err
}

// BisectMark marks rev (or HEAD when rev is empty) as "good", "bad", or "skip".
func (g Git) BisectMark(path, mark, rev string) error {
	args := []string{"bisect", mark}
	if rev != "" {
		args = append(args, rev)
	}
	_, err := g.runFor(networkTimeout, path, args...)
	return err
}

// BisectReset ends the bisect session and returns to the original HEAD.
func (g Git) BisectReset(path string) error {
	_, err := g.runFor(networkTimeout, path, "bisect", "reset")
	return err
}

// startBisect starts a bisect session marking badHash as bad.
func (v *View) startBisect(badHash string) {
	v.run(opBisect, v.text("bisect_failed"), func(git Git, path string) error {
		return git.BisectStart(path, badHash, "")
	})
}

// bisectMark marks rev (or HEAD when empty) as good, bad, or skip.
func (v *View) bisectMark(mark, rev string) {
	v.run(opBisect, v.text("bisect_failed"), func(git Git, path string) error {
		return git.BisectMark(path, mark, rev)
	})
}

// bisectReset aborts and cleans up the active bisect session.
func (v *View) bisectReset() {
	v.run(opBisect, v.text("bisect_failed"), func(git Git, path string) error {
		return git.BisectReset(path)
	})
}

// bisectItems adds a Bisect submenu to a commit's context menu only while a
// bisect session is active.
func (v *View) bisectItems(g *menuGroups, commit Commit) {
	if v.repo.operation.Kind != OperationBisect && !v.repo.bisect.Active {
		return
	}
	can := v.canSync()
	g.group()
	items := []core.MenuItem{
		{Label: v.text("bisect_mark_good"), Disabled: !can, OnSelect: func() { v.bisectMark("good", commit.Hash) }},
		{Label: v.text("bisect_mark_bad"), Disabled: !can, OnSelect: func() { v.bisectMark("bad", commit.Hash) }},
		{Label: v.text("bisect_mark_skip"), Disabled: !can, OnSelect: func() { v.bisectMark("skip", commit.Hash) }},
		{Separator: true},
		{Label: v.text("bisect_reset_menu"), Disabled: !can, OnSelect: v.bisectReset},
	}
	g.submenu(v.text("bisect_menu"), !can, items)
}
