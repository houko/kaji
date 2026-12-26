package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestChatWidth(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	u := &ChatUXState{Width: core.NewPersisted(cx, "kaji.chatWidth", ChatWidthStandard, core.PersistOptions{})}
	for _, c := range []struct {
		width  string
		column core.Points
		max    core.Length
	}{
		{ChatWidthStandard, 640, core.Pt(640)},
		{ChatWidthWide, 1040, core.Pt(1040)},
		{ChatWidthFull, 0, core.Pct(100)},
		{"a width of a later version", 640, core.Pt(640)},
	} {
		_ = u.Width.Set(c.width)
		if column, limit := u.ColumnWidth(640), u.MaxWidth(640); column != c.column || limit != c.max {
			t.Errorf("%s: a column of %v and a limit of %v, want %v and %v", c.width, column, limit, c.column, c.max)
		}
	}
}
