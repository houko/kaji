package phone

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// Levels are what a page opens within itself in its own place, such as a search or a form over a list. While one is open it takes back, from the header and the system alike, before the page leaves. The shell provides them to each page; a page adds its own with InPage.
type Levels struct {
	pushed bool
	open   *core.Signal[[]*pageLevel]
}

type pageLevel struct {
	shown func() bool
	close func()
}

var levelsKey = core.NewKey[*Levels]("kaji.phone.levels", nil)

// ProvideLevels makes the levels of the page built under cx, a root tab's or a pushed page's.
func ProvideLevels(cx *core.Scope, pushed bool) *Levels {
	l := &Levels{pushed: pushed, open: core.NewSignalFunc(cx, []*pageLevel(nil), nil)}
	levelsKey.Provide(cx, l)
	return l
}

// Pushed reports whether cx is on a page over the tabs, whose header goes back.
func Pushed(cx *core.Scope) bool {
	l := levelsKey.Use(cx)
	return l != nil && l.pushed
}

// InPage has back run close while shown, which is read tracked. Of several the one added last goes first.
func InPage(cx *core.Scope, shown func() bool, close func()) {
	l := levelsKey.Use(cx)
	if l == nil {
		cx.OnBackPressWith(func() bool { close(); return true }, core.BackOptions{Takes: func() bool { return core.Untracked(cx, shown) }})
		return
	}
	level := &pageLevel{shown: shown, close: close}
	cx.Untrack(func() { l.open.Set(append(slices.Clone(l.open.Get()), level)) })
	cx.Cleanup(func() {
		l.open.Set(slices.DeleteFunc(slices.Clone(l.open.GetUntracked()), func(o *pageLevel) bool { return o == level }))
	})
}

func (l *Levels) top() *pageLevel {
	all := l.open.Get()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].shown() {
			return all[i]
		}
	}
	return nil
}

// Open reports whether a level is open (tracked).
func (l *Levels) Open() bool { return l.top() != nil }

// Back closes the innermost open level, and reports whether there was one.
func (l *Levels) Back(cx *core.Scope) bool {
	level := core.Untracked(cx, l.top)
	if level != nil {
		level.close()
	}
	return level != nil
}

// Back is what a page's own back does: it closes the page's innermost open level, or leaves the page.
func Back(cx *core.Scope, app *state.AppState) func() {
	l := levelsKey.Use(cx)
	return func() {
		if l == nil || !l.Back(cx) {
			app.Shell.MobileBack()
		}
	}
}

var firstKey = core.NewKey[func() bool]("kaji.phone.first", nil)

// ProvideFirst tells the page built under cx whether it is the lowest one beside the tabs, which has nothing to go back to (tracked).
func ProvideFirst(cx *core.Scope, first func() bool) { firstKey.Provide(cx, first) }

var offsetsKey = core.NewKey[map[string]core.Point]("kaji.phone.offsets", nil)

// ProvideOffsets keeps where the lists under cx are scrolled in offsets, by test id, so that a page built anew shows what it showed (KeepOffset).
func ProvideOffsets(cx *core.Scope, offsets map[string]core.Point) { offsetsKey.Provide(cx, offsets) }

// KeepOffset has list start where one with its test id was left.
func KeepOffset(cx *core.Scope, list core.Scroll) core.Scroll {
	offsets := offsetsKey.Use(cx)
	if offsets == nil {
		return list
	}
	id, scrolled := list.TestID, list.OnScroll
	list.ContentOffset = offsets[id]
	list.OnScroll = func(e core.ScrollEvent) {
		if !e.Stale {
			offsets[id] = core.Point{Y: max(e.Offset.Y, 0)}
		}
		if scrolled != nil {
			scrolled(e)
		}
	}
	return list
}
