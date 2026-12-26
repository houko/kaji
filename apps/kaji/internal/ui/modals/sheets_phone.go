package modals

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Sheets draw the app's dialogs as the sheets of a phone. A dialog keeps its state and its actions in one place and asks for its look here.
type Sheets struct {
	addHost         func(cx *core.Scope, app *state.AppState, f addHostForm) core.Node
	addProject      func(cx *core.Scope, app *state.AppState, f addProjectForm) core.Node
	archiveConfirm  func(cx *core.Scope, app *state.AppState, archive func(deleteWorktree bool)) core.Node
	arena           func(cx *core.Scope, app *state.AppState, f arenaForm) core.Node
	bulkArchive     func(cx *core.Scope, app *state.AppState) core.Node
	changelog       func(cx *core.Scope, app *state.AppState, visible func() []changelog.Release, hasMore func() bool, more func()) core.Node
	chatSearch      func(cx *core.Scope, app *state.AppState) core.Node
	commit          func(cx *core.Scope, app *state.AppState, f commitForm) core.Node
	contentSearch   func(cx *core.Scope, app *state.AppState) core.Node
	contextWindow   func(cx *core.Scope, app *state.AppState) core.Node
	diagnostics     func(cx *core.Scope, app *state.AppState) core.Node
	dirtyClose      func(cx *core.Scope, app *state.AppState) core.Node
	importSession   func(cx *core.Scope, app *state.AppState) core.Node
	labelManager    func(cx *core.Scope, app *state.AppState, name, color *core.Signal[string], create func()) core.Node
	modelBrowser    func(cx *core.Scope, app *state.AppState) core.Node
	newBotGroup     func(cx *core.Scope, app *state.AppState, f newBotGroupForm) core.Node
	newBot          func(cx *core.Scope, app *state.AppState, f newBotForm) core.Node
	newWorkspace    func(cx *core.Scope, app *state.AppState, f newWorkspaceForm) core.Node
	onboarding      func(cx *core.Scope, app *state.AppState, f onboardingForm) core.Node
	pairDevice      func(cx *core.Scope, app *state.AppState, qr func() []byte, caption func() string, copyLink func()) core.Node
	promptDelete    func(cx *core.Scope, app *state.AppState, title, description, confirm func() string) core.Node
	promptEditor    func(cx *core.Scope, app *state.AppState, f promptEditorForm) core.Node
	promptForm      func(cx *core.Scope, app *state.AppState, f promptForm) core.Node
	replaceDraft    func(cx *core.Scope, app *state.AppState) core.Node
	resourceEnd     func(cx *core.Scope, app *state.AppState, title, text func() string) core.Node
	rewind          func(cx *core.Scope, app *state.AppState, mode *core.Signal[string]) core.Node
	sessionFiles    func(cx *core.Scope, app *state.AppState) core.Node
	sessionMove     func(cx *core.Scope, app *state.AppState, move func() *protocol.SessionMoveSnapshot, hostName func() string) core.Node
	shareTarget     func(cx *core.Scope, app *state.AppState, f shareForm) core.Node
	time            func(cx *core.Scope, choice timeChoice, day *core.Signal[base.DateValue], clock *core.Signal[base.TimeOfDay], disabled func(time.Time) bool, valid func() bool, closeSheet, save func()) core.Node
	titleRegenerate func(cx *core.Scope, app *state.AppState, question func() string) core.Node
	workspaceMirror func(cx *core.Scope, app *state.AppState, source func() state.MirrorSource) core.Node
	workspaceRename func(cx *core.Scope, app *state.AppState, name, status *core.Signal[string], save func()) core.Node
}

// phoneSheets is what Root was given, nil on the desktop, whose app never names PhoneSheets and so links none of them.
var phoneSheets = core.NewKey[*Sheets]("kaji.modals.sheets", nil)

// PhoneSheets are the sheets of the phone's app.
func PhoneSheets() *Sheets {
	return &Sheets{
		addHost:         addHostSheet,
		addProject:      addProjectSheet,
		archiveConfirm:  archiveConfirmSheet,
		arena:           arenaSheet,
		bulkArchive:     bulkArchiveSheet,
		changelog:       changelogSheet,
		chatSearch:      chatSearchSheet,
		commit:          commitSheet,
		contentSearch:   contentSearchSheet,
		contextWindow:   contextWindowSheet,
		diagnostics:     diagnosticsSheet,
		dirtyClose:      dirtyCloseSheet,
		importSession:   importSessionSheet,
		labelManager:    labelManagerSheet,
		modelBrowser:    modelBrowserSheet,
		newBotGroup:     newBotGroupSheet,
		newBot:          newBotSheet,
		newWorkspace:    newWorkspaceSheet,
		onboarding:      onboardingSheet,
		pairDevice:      pairDeviceSheet,
		promptDelete:    promptDeleteSheet,
		promptEditor:    promptEditorSheet,
		promptForm:      promptFormSheet,
		replaceDraft:    replaceDraftSheet,
		resourceEnd:     resourceEndSheet,
		rewind:          rewindSheet,
		sessionFiles:    sessionFilesSheet,
		sessionMove:     sessionMoveSheet,
		shareTarget:     shareTargetSheet,
		time:            timeSheet,
		titleRegenerate: titleRegenerateSheet,
		workspaceMirror: workspaceMirrorSheet,
		workspaceRename: workspaceRenameSheet,
	}
}
