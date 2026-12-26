package modals

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Sheets draw the app's dialogs as the sheets of a phone. A dialog keeps its state and its actions in one place and asks for its look here.
type Sheets struct {
	addHost         func(cx *core.Scope, app *state.AppState, f sheetui.AddHostForm) core.Node
	addProject      func(cx *core.Scope, app *state.AppState, f sheetui.AddProjectForm) core.Node
	archiveConfirm  func(cx *core.Scope, app *state.AppState, archive func(deleteWorktree bool)) core.Node
	arena           func(cx *core.Scope, app *state.AppState, f sheetui.ArenaForm) core.Node
	bulkArchive     func(cx *core.Scope, app *state.AppState) core.Node
	changelog       func(cx *core.Scope, app *state.AppState, visible func() []changelog.Release, hasMore func() bool, more func()) core.Node
	chatSearch      func(cx *core.Scope, app *state.AppState) core.Node
	commit          func(cx *core.Scope, app *state.AppState, f formdata.CommitForm) core.Node
	contentSearch   func(cx *core.Scope, app *state.AppState) core.Node
	contextWindow   func(cx *core.Scope, app *state.AppState) core.Node
	diagnostics     func(cx *core.Scope, app *state.AppState) core.Node
	dirtyClose      func(cx *core.Scope, app *state.AppState) core.Node
	importSession   func(cx *core.Scope, app *state.AppState) core.Node
	labelManager    func(cx *core.Scope, app *state.AppState, name, color *core.Signal[string], create func()) core.Node
	modelBrowser    func(cx *core.Scope, app *state.AppState) core.Node
	newBotGroup     func(cx *core.Scope, app *state.AppState, f sheetui.NewBotGroupForm) core.Node
	newBot          func(cx *core.Scope, app *state.AppState, f sheetui.NewBotForm) core.Node
	newWorkspace    func(cx *core.Scope, app *state.AppState, f sheetui.NewWorkspaceForm) core.Node
	onboarding      func(cx *core.Scope, app *state.AppState, f sheetui.OnboardingForm) core.Node
	pairDevice      func(cx *core.Scope, app *state.AppState, qr func() []byte, caption func() string, copyLink func()) core.Node
	promptDelete    func(cx *core.Scope, app *state.AppState, title, description, confirm func() string) core.Node
	promptEditor    func(cx *core.Scope, app *state.AppState, f sheetui.PromptEditorForm) core.Node
	promptForm      func(cx *core.Scope, app *state.AppState, f sheetui.PromptForm) core.Node
	replaceDraft    func(cx *core.Scope, app *state.AppState) core.Node
	resourceEnd     func(cx *core.Scope, app *state.AppState, title, text func() string) core.Node
	rewind          func(cx *core.Scope, app *state.AppState, mode *core.Signal[string]) core.Node
	sessionFiles    func(cx *core.Scope, app *state.AppState) core.Node
	sessionMove     func(cx *core.Scope, app *state.AppState, move func() *protocol.SessionMoveSnapshot, hostName func() string) core.Node
	shareTarget     func(cx *core.Scope, app *state.AppState, f sheetui.ShareForm) core.Node
	storage         func(cx *core.Scope, app *state.AppState) core.Node
	time            func(cx *core.Scope, choice formdata.TimeChoice, day *core.Signal[base.DateValue], clock *core.Signal[base.TimeOfDay], disabled func(time.Time) bool, valid func() bool, closeSheet, save func()) core.Node
	titleRegenerate func(cx *core.Scope, app *state.AppState, question func() string) core.Node
	workspaceMirror func(cx *core.Scope, app *state.AppState, source func() state.MirrorSource) core.Node
	workspaceRename func(cx *core.Scope, app *state.AppState, name, status *core.Signal[string], save func()) core.Node
}

// phoneSheets is what Root was given, nil on the desktop, whose app never names PhoneSheets and so links none of them.
var phoneSheets = core.NewKey[*Sheets]("kaji.modals.sheets", nil)

// PhoneSheets are the sheets of the phone's app.
func PhoneSheets() *Sheets {
	return &Sheets{
		addHost:         sheetui.AddHostSheet,
		addProject:      sheetui.AddProjectSheet,
		archiveConfirm:  sheetui.ArchiveConfirmSheet,
		arena:           sheetui.ArenaSheet,
		bulkArchive:     sheetui.BulkArchiveSheet,
		changelog:       sheetui.ChangelogSheet,
		chatSearch:      sheetui.ChatSearchSheet,
		commit:          sheetui.CommitSheet,
		contentSearch:   sheetui.ContentSearchSheet,
		contextWindow:   sheetui.ContextWindowSheet,
		diagnostics:     sheetui.DiagnosticsSheet,
		dirtyClose:      sheetui.DirtyCloseSheet,
		importSession:   sheetui.ImportSessionSheet,
		labelManager:    sheetui.LabelManagerSheet,
		modelBrowser:    sheetui.ModelBrowserSheet,
		newBotGroup:     sheetui.NewBotGroupSheet,
		newBot:          sheetui.NewBotSheet,
		newWorkspace:    sheetui.NewWorkspaceSheet,
		onboarding:      sheetui.OnboardingSheet,
		pairDevice:      sheetui.PairDeviceSheet,
		promptDelete:    sheetui.PromptDeleteSheet,
		promptEditor:    sheetui.PromptEditorSheet,
		promptForm:      sheetui.PromptFormSheet,
		replaceDraft:    sheetui.ReplaceDraftSheet,
		resourceEnd:     sheetui.ResourceEndSheet,
		rewind:          sheetui.RewindSheet,
		sessionFiles:    sheetui.SessionFilesSheet,
		sessionMove:     sheetui.SessionMoveSheet,
		shareTarget:     sheetui.ShareTargetSheet,
		storage:         sheetui.StorageSheet,
		time:            sheetui.TimeSheet,
		titleRegenerate: sheetui.TitleRegenerateSheet,
		workspaceMirror: sheetui.WorkspaceMirrorSheet,
		workspaceRename: sheetui.WorkspaceRenameSheet,
	}
}
