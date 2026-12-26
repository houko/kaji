package sheets

import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// ChangelogSheet is changelogDialog on a phone, which has no keys and so no notice of changed ones.
func ChangelogSheet(cx *core.Scope, app *state.AppState, visible func() []changelog.Release, hasMore func() bool, more func()) core.Node {
	sh, colors := app.Shell, phone.ColorsOf(cx)
	text := func(markdown string) core.Node {
		return ui.TextView{Markdown: markdown, Selectable: true, Styles: textview.Styles{textview.PartRoot: phone.TypeReading}}
	}
	return phone.Sheet{TestID: "changelog-dialog", Open: sh.ChangelogOpen.Get, OnClose: func() { sh.CloseChangelog(changelog.Latest()) }, Title: func() string { return locales.ShellWhatsNew(cx) }, Children: []core.Node{phone.Pad(20,
		core.Each(visible, func(r changelog.Release) string { return r.Version }, func(cx *core.Scope, item func() changelog.Release, _ func() int) core.Node {
			r := core.Untracked(cx, item)
			kids := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
				core.Text{Role: core.RoleHeader, Content: r.Version, Style: phone.TypeName, StyleFunc: theme.Colored(colors.Text)},
				phone.Label(func() string { return r.Date }, phone.TypeMeta, colors.Muted, 1),
			}}}
			if r.Highlights != "" {
				kids = append(kids, text(r.Highlights))
			}
			for _, s := range r.Sections {
				kids = append(kids, phone.Label(func() string { return s.Title }, phone.TypeSection, colors.Muted, 0), text(s.Body))
			}
			return core.View{TestID: "changelog-release-" + r.Version, Style: core.Style{Gap: 8}, Children: kids}
		}),
		core.Show{When: hasMore, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "changelog-more", Text: func() string { return locales.ShellShowMore(cx) }, OnPress: more}
		}},
	)}}
}
