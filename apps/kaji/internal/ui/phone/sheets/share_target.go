package sheets

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shareSheetSessions is how many matching sessions the share sheet lists on a phone, which leaves the message and the send button in sight.
const shareSheetSessions = 5

// ShareForm is what the share dialog and its phone sheet share.
type ShareForm struct {
	Text, Target, Query, Session, Workspace, Provider *core.Signal[string]

	Files              func() []state.OutboxFile
	RemoveFile         func(path string)
	Hosts              func() []ui.Option[string]
	Switching, CanSend func() bool
	EffectiveWorkspace func() string
	Send, Discard      func()
}

// ShareTargetSheet is shareTargetDialog on a phone. A swipe does not close it, so that a share is never dropped by accident.
func ShareTargetSheet(cx *core.Scope, app *state.AppState, f ShareForm) core.Node {
	sh, colors := app.Shares, phone.ColorsOf(cx)
	label := func(target string) string {
		if target == formdata.ShareTargetNew {
			return locales.ShareNewSession(cx)
		}
		return locales.ShareExistingSession(cx)
	}
	return phone.Sheet{TestID: "share-target-dialog", Open: func() bool { return sh.Current() != nil }, OnClose: func() {}, Title: func() string { return locales.ShareTitle(cx) }, Children: []core.Node{
		core.Show{When: func() bool { return len(app.Hosts.Get()) > 1 }, Then: func(cx *core.Scope) core.Node {
			return sheetPick{TestID: "share-host", Icon: lucide.Monitor, Text: func() string { return locales.ShareHost(cx) }, Options: f.Hosts, Value: app.ActiveHostID.Get, OnChange: sh.SelectHost}
		}},
		sheetPart(phone.Segments(cx, "share-target-", []string{formdata.ShareTargetExisting, formdata.ShareTargetNew}, label, func(v string) string { return v }, f.Target.Get, f.Target.Set)),
		core.Show{When: f.Switching, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(52), Padding: core.Symmetric(6, phone.Inset)}, Children: []core.Node{
				ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted}, phone.Label(func() string { return locales.HostConnecting(cx) }, phone.TypeBody, colors.Muted, 1),
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return f.Target.Get() == formdata.ShareTargetNew }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					sheetPick{TestID: "share-workspace", Icon: lucide.Folder, Text: func() string { return locales.ShareWorkspace(cx) }, Options: func() []ui.Option[string] { return formdata.ShareWorkspaces(app) }, Value: f.EffectiveWorkspace, OnChange: f.Workspace.Set},
					phone.Hairline(cx, phone.LabelEdge),
					sheetPick{TestID: "share-provider", Icon: lucide.Bot, Text: func() string { return locales.ComposerProvider(cx) }, Options: func() []ui.Option[string] { return formdata.ShareProviders(app) }, Value: func() string { return formdata.ShareProvider(app, f.Provider) }, OnChange: f.Provider.Set},
				}
			}, Else: func(cx *core.Scope) core.Node { return shareSessions(cx, app, f.Query, f.Session) }}
		}},
		sheetPart(phone.Field{TestID: "share-text", Multiline: true, Value: f.Text.Get, OnChange: f.Text.Set, Placeholder: func() string { return locales.ShareMessage(cx) }}),
		core.Show{When: func() bool { return len(f.Files()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "share-files", Children: []core.Node{
				core.Each(f.Files, func(file state.OutboxFile) string { return file.Path }, func(cx *core.Scope, file func() state.OutboxFile, _ func() int) core.Node {
					icon := lucide.File
					if strings.HasPrefix(core.Untracked(cx, file).MIME, "image/") {
						icon = lucide.Image
					}
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
						theme.Icon(icon, 21, colors.Muted),
						phone.Label(func() string { return file().Name }, phone.TypeLabel.Merge(phone.Grow), colors.Text, 1),
						phone.Label(func() string { return state.FormatBytes(uint64(max(file().Size, 0))) }, phone.TypeMeta, colors.Faint, 1),
						phone.IconButton{TestID: "share-file-remove", Icon: lucide.X, Size: 20, Label: func() string { return locales.ShareRemoveFile(cx) }, OnPress: func() { f.RemoveFile(file().Path) }},
					}}
				}),
			}}
		}},
		core.Show{When: func() bool { return !f.Switching() && !phone.Online(app) }, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Label(func() string { return locales.ShareHostOffline(cx) }, phone.TypeBody, colors.Muted, 0))
		}},
		sheetEnd(
			phone.Button{TestID: "share-send", Kind: phone.Primary, Text: func() string { return locales.ShareSend(cx) }, Disabled: func() bool { return !f.CanSend() }, OnPress: f.Send},
			phone.DangerAction(cx, "share-discard", func() string { return locales.ShareDiscard(cx) }, nil, f.Discard),
		),
	}}
}

// shareSessions is shareSessionPicker on a phone. The session a share goes to is always among them, so that it never goes to one out of sight.
func shareSessions(cx *core.Scope, app *state.AppState, query, picked *core.Signal[string]) core.Node {
	colors := phone.ColorsOf(cx)
	rows := func() []protocol.SessionSnapshot {
		list := app.Shares.ShareSessions(query.Get())
		if len(list) <= shareSheetSessions {
			return list
		}
		out := slices.Clone(list[:shareSheetSessions])
		if i := slices.IndexFunc(list, func(a protocol.SessionSnapshot) bool { return a.ID == picked.Get() }); i >= shareSheetSessions {
			out[shareSheetSessions-1] = list[i]
		}
		return out
	}
	return core.Group{
		sheetPart(phone.Field{TestID: "share-session-search", Value: query.Get, OnChange: query.Set, Placeholder: func() string { return locales.ShareSearchSessions(cx) }}),
		core.Show{When: func() bool { return len(rows()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Label(func() string { return locales.ShareNoSessions(cx) }, phone.TypeBody, colors.Muted, 0))
		}},
		core.Each(rows, func(a protocol.SessionSnapshot) string { return a.ID }, func(cx *core.Scope, a func() protocol.SessionSnapshot, _ func() int) core.Node {
			session := core.Untracked(cx, a)
			return core.Group{
				choiceRow(cx, "share-session-"+session.ID, theme.ProviderMark{Provider: session.Provider, Size: 20}, func() string { return a().Title }, func() string { return formdata.ShareWorkspaceTitle(app, a().WorkspaceID) }, phone.TypeMeta,
					func() bool { return picked.Get() == session.ID }, func() { picked.Set(session.ID) }),
				phone.Hairline(cx, phone.LabelEdge),
			}
		}),
	}
}
