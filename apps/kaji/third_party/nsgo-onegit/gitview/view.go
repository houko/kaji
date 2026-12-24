// Package gitview is an embeddable Git repository view for NSGo apps: a
// refs pane with the worktree's uncommitted changes, the history and the
// branches, remote branches and tags, beside the chosen section,
// either the changed files or the revision graph with the selected commit's
// details. It also runs the Git writes its toolbar and its refs' and
// commits' menus ask for, with their dialogs.
//
// The host owns the window, the toolbar's place and persistence; the view
// owns everything inside its area and follows the host's NSGo theme. Git
// runs off the engine and results return through Options.Dispatch.
package gitview

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-onegit/gitview/gitflow"
	"github.com/nsgo-dev/nsgo-onegit/gitview/gitlfs"
	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
	"github.com/nsgo-dev/nsgo-onegit/gitview/hosting"
)

// CustomCommandItem describes a custom command shown in a context submenu.
type CustomCommandItem struct {
	ID   string
	Name string
}

// CustomCommandContext supplies target context when running a custom command
// from a commit, ref, stash, or file context menu.
type CustomCommandContext struct {
	WorktreePath  string
	Branch        string
	SHA           string
	ShortSHA      string
	RefName       string
	RemoteName    string
	FilePath      string
	SelectedFiles []string
}

// RefsMinWidth and RefsMaxWidth bound the refs pane's width.
const (
	RefsMinWidth core.Points = 160
	RefsMaxWidth core.Points = 400
)

// Default widths of the refs pane and the file trees; the section keeps at
// least sectionMinWidth.
const (
	refsWidth, sectionMinWidth = 220, 320
	treeWidth                  = 260
)

// Options configure a View. Dispatch is required; the rest is optional.
type Options struct {
	// Dispatch runs fn on the engine's goroutine, as Scope.Post does.
	Dispatch func(fn func())
	// Invalidate hears every change the view shows.
	Invalidate func()
	// Host runs git and the hosting CLIs and holds the worktree's files;
	// nil is this machine, as host.Local describes. Paths the view takes,
	// shows and hands to the hooks below are the host's, except temporary
	// copies of files from commits and stashes, written on this machine.
	Host host.Host
	// Language picks the built-in strings: a Chinese tag such as "zh-Hans"
	// picks Chinese, anything else English.
	Language string
	// AvatarDir caches commit authors' GitHub or Gravatar pictures; empty
	// draws initials only and never downloads.
	AvatarDir string
	// State restores the remembered layout and choices; OnState receives
	// them whenever the user changes them.
	State   State
	OnState func(State)
	// RefsWidth, when set, is the refs pane's width instead of
	// State.RefsWidth: the pane follows the signals it reads, and
	// OnRefsWidth hears the width, within RefsMinWidth and RefsMaxWidth,
	// the user dragged the pane to. Both are called on the engine.
	RefsWidth   func() core.Points
	OnRefsWidth func(core.Points)
	// OnWrite reports that a Git write the view ran, named op, finished in
	// the worktree at path, whether or not it failed.
	OnWrite func(op, path string)
	// OpenWorktree shows the worktree at path, as Git lists it, when the
	// user opens another worktree, such as by double-clicking a branch it has
	// checked out. Nil leaves them alone.
	OpenWorktree func(path string)
	// OpenFile opens a file path with its default application, or a
	// directory in the file manager, as a file menu's Open File and Open
	// Folder do. It runs off the engine; nil leaves those items out.
	OpenFile func(path string) error
	// RevealFile shows a file's or directory's path in the file manager, as
	// a file menu's Show in File Manager does. It runs off the engine; nil
	// leaves that item out.
	RevealFile func(path string)
	// OpenInEditor opens a file or directory path in the user's configured
	// external editor. It runs off the engine; nil hides Open in External
	// Editor items.
	OpenInEditor func(path string)
	// OpenInTerminal opens a directory in the user's configured terminal.
	// It runs off the engine; nil hides Open in Terminal items.
	OpenInTerminal func(dir string)
	// Toaster shows the view's failures as toasts.
	Toaster *ui.Toaster
	// DialogInset keeps the view's dialogs below the window's title bar.
	DialogInset core.Points
	// OpenPatchFile picks a patch file for Apply Patch and returns its name
	// and contents. Nil uses the platform file picker.
	OpenPatchFile func() (name string, data []byte, err error)
	// OpenExternalDiff opens a diff in the user's configured external diff
	// tool. Nil hides external diff actions.
	OpenExternalDiff func(leftName string, left []byte, rightName string, right []byte)
	// OpenExternalMerge opens a conflicted file in the user's configured
	// external 3-way merge tool. Nil hides external merge actions.
	OpenExternalMerge func(repoPath, relPath string, base, ours, theirs []byte)
	// OpenRepository opens another repository path, such as a submodule.
	// Nil hides Open Submodule.
	OpenRepository func(path string)
	// OpenURL opens a web URL such as an issue tracker link. Nil falls back
	// to Scope.OpenURL.
	OpenURL func(rawURL string)
	// LFSRunner overrides the Git LFS runner (for tests). Nil runs git on Host.
	LFSRunner gitlfs.Runner
	// PRClientFactory constructs a hosting.Client for a parsed remote repository.
	// Nil runs the hosting CLIs on Host.
	PRClientFactory func(hosting.RepoRef) hosting.Client
	// CustomCommands returns custom commands matching target ("commit", "branch",
	// "tag", "ref", "stash", "file"). Nil hides custom command submenus.
	CustomCommands func(target string) []CustomCommandItem
	// RunCustomCommand runs the chosen custom command with its target context.
	RunCustomCommand func(id string, ctx CustomCommandContext)
	// HideToolbarStash omits the Stash segment from Toolbar and ToolbarCompact,
	// leaving Fetch, Pull and Push.
	HideToolbarStash bool
	// HideCurrentChanges hides the Current changes entry, section and mod+1
	// shortcut, keeping the view on history when the host shows working-tree
	// changes elsewhere.
	HideCurrentChanges bool
	// CompactCommitRows omits the author name and short SHA columns from
	// commit graph rows (keeping the avatar with an author tooltip and the
	// timestamp) and removes the ref pills' max width so graph, badges and
	// subject share the remaining width.
	CompactCommitRows bool
	// ReadOnly hides and disables repository-mutating actions across menus,
	// row activations and shortcuts while keeping the host-shown sync toolbar
	// (Fetch, Pull, Push) and all read-only browsing/copy/inspection actions.
	ReadOnly bool
	// saveFile injects a save handler in tests so they never open the native
	// save dialog.
	saveFile func(title, name string, data []byte) (string, error)
}

// State is the view's remembered layout and choices.
type State struct {
	// RefsWidth is the refs pane's width and TreeWidth that of the file
	// trees; zero keeps the default.
	RefsWidth float32 `yaml:"refsWidth,omitempty" json:"refsWidth,omitempty"`
	TreeWidth float32 `yaml:"treeWidth,omitempty" json:"treeWidth,omitempty"`
	// Groups holds the disclosure of the refs pane's groups by key:
	// "pinned", "branches", "remotes", "tags" and "stashes", and of their
	// folders by group and path ending in a slash, such as
	// "branches/feature/". It keeps only what differs from the default.
	Groups map[string]bool `yaml:"groups,omitempty" json:"groups,omitempty"`
	// DiffWrap wraps diff and file lines.
	DiffWrap bool `yaml:"diffWrap,omitempty" json:"diffWrap,omitempty"`
	// DiffSideBySide shows diffs side by side instead of inline.
	DiffSideBySide bool `yaml:"diffSideBySide,omitempty" json:"diffSideBySide,omitempty"`
	// DiffIgnoreWhitespace hides whitespace-only changes in text diffs.
	DiffIgnoreWhitespace bool `yaml:"diffIgnoreWhitespace,omitempty" json:"diffIgnoreWhitespace,omitempty"`
	// DiffContextLines is the unchanged lines around changes: 0 uses 3,
	// negative expands the full file.
	DiffContextLines int `yaml:"diffContextLines,omitempty" json:"diffContextLines,omitempty"`
	// ImageDiffSwipe compares images with a draggable curtain instead of
	// side by side.
	ImageDiffSwipe bool `yaml:"imageDiffSwipe,omitempty" json:"imageDiffSwipe,omitempty"`
	// FileListFlat lists changed files as flat paths instead of a tree.
	FileListFlat bool `yaml:"fileListFlat,omitempty" json:"fileListFlat,omitempty"`
	// BranchSortDate sorts local branches by latest commit date instead of
	// name.
	BranchSortDate bool `yaml:"branchSortDate,omitempty" json:"branchSortDate,omitempty"`
	// RemoteBranchSortDate sorts remote branches by latest commit date
	// instead of name.
	RemoteBranchSortDate bool `yaml:"remoteBranchSortDate,omitempty" json:"remoteBranchSortDate,omitempty"`
	// TagSortDate sorts tags by latest commit date instead of name.
	TagSortDate bool `yaml:"tagSortDate,omitempty" json:"tagSortDate,omitempty"`
	// HideTags hides the Tags group per worktree path.
	HideTags map[string]bool `yaml:"hideTags,omitempty" json:"hideTags,omitempty"`
	// HideStashes hides the Stashes group per worktree path.
	HideStashes map[string]bool `yaml:"hideStashes,omitempty" json:"hideStashes,omitempty"`
	// RefFilters holds the refs filtering the commit graph per worktree
	// path, each as "branches/name", "remotes/name" or "tags/name".
	RefFilters map[string][]string `yaml:"refFilters,omitempty" json:"refFilters,omitempty"`
	// UnstagedShare is the share, from 0 to 100, of a worktree's file
	// lists' height the unstaged files take; zero keeps the default.
	UnstagedShare float32 `yaml:"unstagedShare,omitempty" json:"unstagedShare,omitempty"`
	// FetchBranch, PullRebase, PullStash and PushTags are the fetch, pull
	// and push dialogs' remembered options; FetchBranch fetches the chosen
	// branch instead of every remote.
	FetchBranch bool `yaml:"fetchBranch,omitempty" json:"fetchBranch,omitempty"`
	PullRebase  bool `yaml:"pullRebase,omitempty" json:"pullRebase,omitempty"`
	PullStash   bool `yaml:"pullStash,omitempty" json:"pullStash,omitempty"`
	PushTags    bool `yaml:"pushTags,omitempty" json:"pushTags,omitempty"`
	// RebaseAutostash and RebaseUpdateRefs are the rebase dialog's
	// remembered options, and CherryPickAppend appends the origin of a
	// cherry-picked commit to its message.
	RebaseAutostash  bool `yaml:"rebaseAutostash,omitempty" json:"rebaseAutostash,omitempty"`
	RebaseUpdateRefs bool `yaml:"rebaseUpdateRefs,omitempty" json:"rebaseUpdateRefs,omitempty"`
	CherryPickAppend bool `yaml:"cherryPickAppend,omitempty" json:"cherryPickAppend,omitempty"`
	// StashTrackedOnly leaves untracked files out of a new stash.
	StashTrackedOnly bool `yaml:"stashTrackedOnly,omitempty" json:"stashTrackedOnly,omitempty"`
	// StashKeepApplied keeps a stash after applying it.
	StashKeepApplied bool `yaml:"stashKeepApplied,omitempty" json:"stashKeepApplied,omitempty"`
	// AutoFetch lists the remotes fetched when a worktree opens, by the
	// repository main worktree path.
	AutoFetch map[string][]string `yaml:"autoFetch,omitempty" json:"autoFetch,omitempty"`
	// Drafts holds the commit message typed for a worktree, by its path,
	// until it is committed or cleared.
	Drafts map[string]string `yaml:"drafts,omitempty" json:"drafts,omitempty"`
	// ShowReflog lists lost commits from the reflogs in the history.
	ShowReflog bool `yaml:"showReflog,omitempty" json:"showReflog,omitempty"`
	// MergeChoice remembers how the merge dialog records a merge.
	MergeChoice int `yaml:"mergeChoice,omitempty" json:"mergeChoice,omitempty"`
	// Pinned lists the refs pinned in the refs pane, by repository root, as
	// "branches/name", "remotes/name" or "tags/name".
	Pinned map[string][]string `yaml:"pinned,omitempty" json:"pinned,omitempty"`
	// IssueRules holds per-repository custom issue tracker link rules keyed
	// by repository root path.
	IssueRules map[string][]hosting.IssueRule `yaml:"issueRules,omitempty" json:"issueRules,omitempty"`
	// GitFlow remembers Fork's Git Flow finish options.
	GitFlow GitFlowState `yaml:"gitFlow,omitempty" json:"gitFlow,omitempty"`
	// DetailsOpen keeps the commit details panel expanded in history.
	DetailsOpen bool `yaml:"detailsOpen,omitempty" json:"detailsOpen,omitempty"`
	// DetailsHeight is the commit details panel's height; zero keeps the default.
	DetailsHeight float32 `yaml:"detailsHeight,omitempty" json:"detailsHeight,omitempty"`
}

// section is what the view shows beside its refs pane.
type section int

const (
	// sectionChanges lists the worktree's uncommitted files.
	sectionChanges section = iota
	// sectionCommits shows the repository's history.
	sectionCommits
	// sectionStash lists the files a stash saved.
	sectionStash
	// sectionCompare lists the files two commits or a commit and the
	// worktree differ in.
	sectionCompare
)

// View is the repository view of one worktree at a time.
type View struct {
	opts    Options
	git     Git
	avatars *avatarCache
	state   State
	// rev counts the changes the view shows and edits the changes its
	// dialogs' fields make, while the view is built; cx is where it is.
	// dialogsHost counts mounted Dialogs() nodes, mirrored to dialogsMounted
	// so Node omits its inline copy while the host mounts Dialogs externally.
	rev, edits     *core.Signal[int]
	dialogsMounted *core.Signal[int]
	dialogsHost    int
	cx             *core.Scope
	// path is the worktree shown.
	path    string
	section section
	// operation is the Git operation that stopped in the worktree, such as
	// a conflicted merge, until the user completes or aborts it. amend
	// records that the commit box will replace the checked out commit, and
	// draftGeneration discards a draft save a newer edit replaced.
	operation       Operation
	amend           bool
	draftGeneration uint64
	// abortingOperation shows the dialog confirming the operation's abort.
	abortingOperation bool
	// ref is the refs pane's row of the branch, remote branch or tag last
	// chosen in sectionCommits.
	ref string
	// refFilter is the text that narrows the refs pane's refs.
	refFilter string
	// seekChanges shows the worktree's changes once read when there are
	// some, and otherwise the history, after the view opened or moved to
	// another worktree, unless the user chose a section first.
	seekChanges bool

	repo repositoryState
	// current holds the worktree's staged and unstaged changes, and
	// messages the commit message typed for each worktree.
	current            *filePane
	messages           map[string]string
	commitInputRef     *core.Ref
	templateGeneration uint64
	templateLoadedPath string
	history            historyState
	// stash is the hash of the stash chosen in sectionStash, whose files
	// stashFiles lists.
	stash       string
	stashFiles  *filePane
	compare     compareState
	fileHistory fileHistoryDialog
	blame       blameDialog
	search      historySearchDialog
	interactive interactiveRebaseDialog
	bulk        bulkDialog
	// tracking compares the worktree's branch with its upstream; syncing
	// names the Git write running in each worktree, and lastToast is the
	// last failure shown; dialog chooses a fetch's, pull's or push's
	// branches.
	tracking           Tracking
	trackingGeneration uint64
	syncing            map[string]string
	// writes counts the Git writes begun, and writing is the running one's number or 0.
	writes, writing uint64
	dialog          syncDialog
	stashDialog     stashDialog
	applyStash      applyStash
	lastToast       toastContent
	// deletion and discarding confirm deleting a ref from the refs pane and
	// discarding a worktree's changes; discardingChange discards part of a
	// file, and restoring resets a file to a commit; action asks for what
	// another write of a ref's or commit's menu needs.
	deletion   refDeletion
	discarding discarding
	// discardChange asks before discarding a hunk or selected lines.
	discardChange discardChange
	restoring     restoring
	action        refAction
	// rebase, reset, cherryPick and revert are the history's dialogs, and
	// pushTag the tag menu's; stashRename and stashDeletion change a stash.
	rebase         rebaseDialog
	reset          resetDialog
	cherryPick     cherryPickDialog
	revert         revertDialog
	pushTag        pushTagDialog
	stashRename    stashRenameDialog
	stashDeletion  stashDeletionDialog
	stashClear     stashClearDialog
	stashBranch    stashBranchDialog
	worktreeRemove worktreeRemoveDialog
	rewordDialog   rewordDialog
	multiCommit    multiCommitDialog
	// remoteDialog adds or edits a remote, remoteDeletion confirms deleting
	// one, and stale chooses stale local branches to delete.
	remoteDialog     remoteDialog
	remoteDeletion   remoteDeletion
	stale            staleBranches
	ignoreDialog     ignoreDialog
	stopTracking     stopTrackingDialog
	applyPatch       applyPatchDialog
	activity         *ActivityLog
	activityUI       activityDialog
	repoSettings     repoSettingsDialog
	submoduleAdd     submoduleAddDialog
	submoduleRemove  submoduleRemoveDialog
	conflictResolver conflictResolverDialog
	gitFlowInit      gitFlowInitDialog
	gitFlow          gitFlowDialog
	lfs              lfsDialog
	prs              prsDialog
	stats            statsDialog
	// autoFetchPending fetches the remotes chosen for automatic fetching
	// once the repository read after SetPath finishes.
	autoFetchPending bool
	closed           bool
	// tempMu guards tempDirs, the temporary directories holding versions of
	// files opened from commits or stashes.
	tempMu   sync.Mutex
	tempDirs []string
}

// repositoryState is the repository's history and refs, and its worktrees'
// checked out commits.
type repositoryState struct {
	// generation discards results of reads that a newer one replaced, and
	// again repeats a read asked for while one ran.
	generation             uint64
	loading, loaded, again bool
	err                    string
	// signature describes what the commits were read for, so a reread that
	// finds it unchanged keeps the history.
	signature string
	// commits holds the history.
	commits []Commit
	// head is the commit the worktree has checked out, headAncestors holds
	// HEAD and its ancestors, headDescendants holds strict descendants of
	// HEAD, and root is the repository main worktree path, shared by all of
	// its worktrees.
	head            string
	headAncestors   map[string]bool
	headDescendants map[string]bool
	root            string
	refs            Refs
	refTrees        refTrees
	stashes         []Stash
	checkouts       []Checkout
	// remoteURLs maps each remote to its fetch URL, and github to whether it
	// is hosted on GitHub.
	remoteURLs  map[string]string
	github      map[string]bool
	operation   Operation
	submodules  []Submodule
	bisect      BisectState
	gitFlowCfg  gitflow.Config
	gitFlowInit bool
	usesLFS     bool
}

// New creates a view showing nothing until SetPath.
func New(opts Options) *View {
	v := &View{opts: opts, git: Git{Host: opts.Host}, state: opts.State, section: sectionCommits, messages: map[string]string{}, syncing: map[string]string{}, activity: NewActivityLog(maxActivityEntries)}
	for path, message := range opts.State.Drafts {
		v.messages[path] = message
	}
	if v.state.RefsWidth <= 0 {
		v.state.RefsWidth = refsWidth
	}
	v.state.RefsWidth = min(v.state.RefsWidth, float32(RefsMaxWidth))
	if v.state.TreeWidth <= 0 {
		v.state.TreeWidth = treeWidth
	}
	if v.state.UnstagedShare <= 0 {
		v.state.UnstagedShare = unstagedShare
	}
	if opts.AvatarDir != "" {
		v.avatars = newAvatarCache(opts.AvatarDir)
	}
	v.history.open = v.state.DetailsOpen
	if v.state.DetailsHeight > 0 {
		v.history.panel = core.Points(v.state.DetailsHeight)
	}
	v.current = v.newFilePane(false)
	v.stashFiles = v.newFilePane(false)
	v.compare.files = v.newFilePane(false)
	v.initHistory()
	return v
}

func (v *View) dispatch(fn func()) { v.opts.Dispatch(fn) }

func (v *View) saveState() {
	if v.opts.OnState != nil {
		v.opts.OnState(v.state)
	}
}

// Path is the worktree the view shows.
func (v *View) Path() string { return v.path }

// SetPath shows the worktree at path, discarding another worktree's changes,
// history and pending reads; an empty path shows nothing. Its changes
// replace the section once read when there are some.
func (v *View) SetPath(path string) {
	if v.path == path {
		return
	}
	v.saveDraft()
	v.path = path
	v.repo.generation++
	v.repo = repositoryState{generation: v.repo.generation}
	v.autoFetchPending = path != ""
	v.clearFiles(v.current, "")
	v.current.key = ""
	v.seekChanges = !v.opts.HideCurrentChanges
	v.clearHistory()
	v.ref = ""
	v.clearStash()
	v.clearCompare()
	v.tracking = Tracking{}
	v.amend, v.abortingOperation = false, false
	v.fileHistory.open, v.blame.open, v.search.open = false, false, false
	v.interactive.open, v.bulk.open = false, false
	v.discardChange = discardChange{}
	v.remoteDialog.open, v.remoteDeletion.open = false, false
	v.ignoreDialog.open, v.stopTracking.open, v.applyPatch.open = false, false, false
	v.repoSettings.open, v.submoduleAdd.open, v.submoduleRemove.open, v.conflictResolver.open = false, false, false, false
	v.gitFlowInit.open, v.gitFlow.open, v.lfs.open, v.prs.open, v.stats.open = false, false, false, false, false
	v.stashClear.open, v.stashBranch.open, v.worktreeRemove.open, v.rewordDialog.open, v.multiCommit.open = false, false, false, false, false
	v.stale = staleBranches{generation: v.stale.generation + 1}
	v.templateLoadedPath = ""
	v.Reload()
	v.loadCommitTemplate()
}

// loadCommitTemplate reads git config commit.template off the engine and
// prefills the worktree's commit message when its draft is empty.
func (v *View) loadCommitTemplate() {
	path := v.path
	if path == "" || strings.TrimSpace(v.messages[path]) != "" || v.templateLoadedPath == path {
		return
	}
	v.templateGeneration++
	gen, git := v.templateGeneration, v.git
	go func() {
		tmpl, err := git.CommitTemplate(path)
		if err != nil || tmpl == "" {
			return
		}
		v.dispatch(func() {
			if gen != v.templateGeneration || v.closed || v.path != path {
				return
			}
			v.templateLoadedPath = path
			if strings.TrimSpace(v.messages[path]) != "" {
				return
			}
			v.messages[path] = tmpl
			v.edited()
			v.invalidate()
		})
	}()
}

// setBranchSortDate sets the Branches sort order and rebuilds the ref trees
// immediately.
func (v *View) setBranchSortDate(byDate bool) {
	if v.state.BranchSortDate == byDate {
		return
	}
	v.state.BranchSortDate = byDate
	v.rebuildRefTrees()
	v.saveState()
	v.invalidate()
}

// setRemoteBranchSortDate sets the Remote branches sort order independently
// of local branches and rebuilds the ref trees immediately.
func (v *View) setRemoteBranchSortDate(byDate bool) {
	if v.state.RemoteBranchSortDate == byDate {
		return
	}
	v.state.RemoteBranchSortDate = byDate
	v.rebuildRefTrees()
	v.saveState()
	v.invalidate()
}

// setTagSortDate sets the Tags sort order and rebuilds the ref trees.
func (v *View) setTagSortDate(byDate bool) {
	if v.state.TagSortDate == byDate {
		return
	}
	v.state.TagSortDate = byDate
	v.rebuildRefTrees()
	v.saveState()
	v.invalidate()
}

// rebuildRefTrees re-sorts the cached refs without re-running Git.
func (v *View) rebuildRefTrees() {
	trees := newRefTrees(v.repo.refs, v.state.BranchSortDate, v.state.RemoteBranchSortDate, v.state.TagSortDate)
	for remote := range v.repo.remoteURLs {
		trees.remotes = addRefFolderSorted(trees.remotes, remote, v.state.RemoteBranchSortDate)
	}
	v.repo.refTrees = trees
}

// tagsHidden reports whether the Tags group is hidden for the shown worktree.
func (v *View) tagsHidden() bool {
	return v.path != "" && v.state.HideTags[v.path]
}

// setTagsHidden hides or shows the Tags group for the shown worktree.
func (v *View) setTagsHidden(hidden bool) {
	if v.path == "" || v.tagsHidden() == hidden {
		return
	}
	m := maps.Clone(v.state.HideTags)
	if m == nil {
		m = map[string]bool{}
	}
	if hidden {
		m[v.path] = true
	} else {
		delete(m, v.path)
	}
	if len(m) == 0 {
		m = nil
	}
	v.state.HideTags = m
	v.saveState()
	v.invalidate()
}

// stashesHidden reports whether the Stashes group is hidden for the shown worktree.
func (v *View) stashesHidden() bool {
	return v.path != "" && v.state.HideStashes[v.path]
}

// setStashesHidden hides or shows the Stashes group for the shown worktree.
func (v *View) setStashesHidden(hidden bool) {
	if v.path == "" || v.stashesHidden() == hidden {
		return
	}
	m := maps.Clone(v.state.HideStashes)
	if m == nil {
		m = map[string]bool{}
	}
	if hidden {
		m[v.path] = true
	} else {
		delete(m, v.path)
	}
	if len(m) == 0 {
		m = nil
	}
	v.state.HideStashes = m
	v.saveState()
	v.invalidate()
}

// refFilters returns the ref keys filtering the commit graph for the shown worktree.
func (v *View) refFilters() []string {
	if v.path == "" {
		return nil
	}
	return v.state.RefFilters[v.path]
}

// isRefFiltered reports whether group/name is filtering the commit graph.
func (v *View) isRefFiltered(group, name string) bool {
	return slices.Contains(v.refFilters(), group+"/"+name)
}

// toggleRefFilter adds or removes group/name from the commit graph filter
// and reloads history.
func (v *View) toggleRefFilter(group, name string) {
	if v.path == "" {
		return
	}
	key := group + "/" + name
	list := append([]string(nil), v.state.RefFilters[v.path]...)
	if i := slices.Index(list, key); i >= 0 {
		list = append(list[:i], list[i+1:]...)
	} else {
		list = append(list, key)
	}
	m := maps.Clone(v.state.RefFilters)
	if m == nil {
		m = map[string][]string{}
	}
	if len(list) == 0 {
		delete(m, v.path)
	} else {
		m[v.path] = list
	}
	if len(m) == 0 {
		m = nil
	}
	v.state.RefFilters = m
	v.saveState()
	if v.section != sectionCommits {
		v.section, v.ref, v.seekChanges = sectionCommits, "", false
	}
	v.loadRepository()
}

// clearRefFilters clears all ref filters for the shown worktree and reloads.
func (v *View) clearRefFilters() {
	if v.path == "" || len(v.state.RefFilters[v.path]) == 0 {
		return
	}
	m := maps.Clone(v.state.RefFilters)
	delete(m, v.path)
	if len(m) == 0 {
		m = nil
	}
	v.state.RefFilters = m
	v.saveState()
	v.loadRepository()
}

// resolveRefFilters turns saved "group/name" keys into Git ref specs that
// exist in refs.
func resolveRefFilters(keys []string, refs Refs) []string {
	if len(keys) == 0 {
		return nil
	}
	have := func(list []Ref, name string) bool {
		return slices.ContainsFunc(list, func(r Ref) bool { return r.Name == name })
	}
	var specs []string
	for _, key := range keys {
		group, name, ok := strings.Cut(key, "/")
		if !ok {
			continue
		}
		switch group {
		case "branches":
			if have(refs.Branches, name) {
				specs = append(specs, "refs/heads/"+name)
			}
		case "remotes":
			if have(refs.Remotes, name) {
				specs = append(specs, "refs/remotes/"+name)
			}
		case "tags":
			if have(refs.Tags, name) {
				specs = append(specs, "refs/tags/"+name)
			}
		}
	}
	return specs
}

// Reload rereads the repository, the worktree's changes and the selected
// row's files.
func (v *View) Reload() {
	if v.closed {
		return
	}
	if v.avatars != nil {
		v.avatars.clearRetry()
	}
	v.loadRepository()
	v.loadChanges()
	if v.section == sectionCompare {
		v.loadCompare()
	}
	v.targetChanged()
}

// Close drops the view's pending results and its temporary files.
func (v *View) Close() {
	v.saveDraft()
	v.closed = true
	if v.avatars != nil {
		v.avatars.close()
	}
	v.removeTempDirs()
}

// Loading reports whether the worktree's repository or changes are being
// read.
func (v *View) Loading() bool {
	return v.path != "" && (!v.repo.loaded || v.repo.loading || v.current.loading)
}

// available reports whether the worktree has a repository to show.
func (v *View) available() bool {
	return v.path != "" && v.repo.loaded && v.repo.err == ""
}

// targetChanged rereads the branch's tracking after the shown section, row
// or worktree changed.
func (v *View) targetChanged() {
	v.loadTracking()
	v.invalidate()
}

// hasCurrentChanges reports whether the worktree has uncommitted changes, or
// reading them failed.
func (v *View) hasCurrentChanges() bool {
	p := v.current
	return v.path != "" && p.loaded && (p.err != "" || len(p.changes.Files) > 0)
}

// seekSection shows the worktree's changes once first read after the view
// opened or moved when it found some, and otherwise the history,
// reporting whether the section changed. Later reads leave the section to
// the user, so emptied changes stay shown.
func (v *View) seekSection() bool {
	if !v.seekChanges {
		return false
	}
	v.seekChanges = false
	want := sectionCommits
	if !v.opts.HideCurrentChanges && v.current.err == "" && len(v.current.changes.Files) > 0 {
		want = sectionChanges
	}
	if v.section == want {
		return false
	}
	v.section, v.ref = want, ""
	return true
}

// loadChanges rereads the worktree's staged and unstaged files.
func (v *View) loadChanges() {
	path := v.path
	if path == "" {
		v.clearFiles(v.current, "")
		v.current.key = ""
		return
	}
	v.loadFiles(v.current, path, func(git Git) (Changes, error) { return git.WorktreeStatus(path) })
}

// loadRepository rereads the refs and worktrees, and the history when they
// changed.
func (v *View) loadRepository() {
	defer v.invalidate()
	if v.path == "" {
		v.repo.generation++
		v.repo = repositoryState{generation: v.repo.generation}
		v.applyHistory()
		return
	}
	if v.repo.loading {
		v.repo.again = true
		return
	}
	v.repo.again = false
	v.repo.generation++
	generation, known, path, git := v.repo.generation, v.repo.signature, v.path, v.git
	reflog := v.state.ShowReflog
	branchSortDate, remoteBranchSortDate, tagSortDate := v.state.BranchSortDate, v.state.RemoteBranchSortDate, v.state.TagSortDate
	filterKeys := append([]string(nil), v.state.RefFilters[path]...)
	noHistory := v.text("no_history")
	v.repo.loading = true
	go func() {
		var refs Refs
		var checkouts []Checkout
		var stashes []Stash
		var remoteURLs map[string]string
		var operation Operation
		var submodules []Submodule
		var bisect BisectState
		var gitFlowCfg gitflow.Config
		var gitFlowInit bool
		var usesLFS bool
		github := map[string]bool{}
		_, err := git.Top(path)
		if err == nil {
			// A stopped operation changes the meaning of the worktree even
			// when its refs did not change.
			operation, _ = git.Operation(path)
			if refs, err = git.Refs(path); err == nil {
				checkouts, err = git.Checkouts(path)
			}
			if err == nil {
				stashes, err = git.Stashes(path)
			}
			if err == nil {
				submodules, _ = git.Submodules(path)
				if operation.Kind == OperationBisect {
					bisect, _ = git.BisectRefs(path)
					bisect.Active = true
				}
				gitFlowCfg, gitFlowInit, _ = gitflow.Client{Host: git.host()}.Status(context.Background(), path)
				usesLFS = gitlfs.Client{Host: git.host()}.RepoUsesLFS(context.Background(), path)
			}
		} else {
			err = errorText(noHistory)
		}
		if err == nil {
			// Without them, remotes just lose their GitHub mark.
			remoteURLs, _ = git.RemoteURLs(path)
			for name, url := range remoteURLs {
				github[name] = onGitHub(url)
			}
		}
		filterSpecs := resolveRefFilters(filterKeys, refs)
		signature, trees := refsSignature(refs, checkouts, reflog, filterSpecs), newRefTrees(refs, branchSortDate, remoteBranchSortDate, tagSortDate)
		for remote := range remoteURLs {
			trees.remotes = addRefFolderSorted(trees.remotes, remote, remoteBranchSortDate)
		}
		var commits []Commit
		var head string
		var headAncestors, headDescendants map[string]bool
		reread := err == nil && signature != known
		if reread {
			if reflog {
				commits, err = git.Reflog(path)
			} else if len(filterSpecs) > 0 {
				commits, err = git.CommitsForRefs(path, filterSpecs)
			} else {
				commits, err = git.Commits(path)
			}
			head = headCommit(commits)
			if head == "" {
				for _, c := range checkouts {
					if samePath(git.os(), c.Path, path) {
						head = c.Head
						break
					}
				}
			}
			if err == nil && head != "" {
				if reflog || len(filterSpecs) > 0 {
					if revAncestors, revErr := git.HeadAncestors(path); revErr == nil {
						headAncestors = revAncestors
					}
				}
				if headAncestors == nil {
					headAncestors = computeHeadAncestors(commits, head)
				}
				headDescendants = computeHeadDescendants(commits, head)
			}
		}
		v.dispatch(func() {
			defer v.invalidate()
			if generation != v.repo.generation || v.closed {
				return
			}
			v.repo.loading, v.repo.loaded = false, true
			if v.repo.again {
				defer v.loadRepository()
			}
			if len(checkouts) > 0 {
				v.repo.root = checkouts[0].Path
			}
			if v.autoFetchPending {
				v.autoFetchPending = false
				defer v.fetchAutomatic()
			}
			if err != nil {
				v.repo.err = err.Error()
				v.repo.signature = ""
				return
			}
			v.repo.err, v.repo.refs, v.repo.refTrees, v.repo.checkouts, v.repo.stashes = "", refs, trees, checkouts, stashes
			v.repo.remoteURLs, v.repo.github = remoteURLs, github
			v.repo.operation = operation
			v.repo.submodules = submodules
			v.repo.bisect = bisect
			v.repo.gitFlowCfg = gitFlowCfg
			v.repo.gitFlowInit = gitFlowInit
			v.repo.usesLFS = usesLFS
			v.keepStash()
			if reread {
				v.repo.signature, v.repo.commits, v.repo.head = signature, commits, head
				v.repo.headAncestors, v.repo.headDescendants = headAncestors, headDescendants
				v.applyHistory()
			}
		})
	}()
}

// samePath reports whether two paths on a host whose OS is goos refer to the
// same location, normalizing separators and comparing case-insensitively on
// Windows.
func samePath(goos, a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	ca := host.Clean(goos, host.FromSlash(goos, a))
	cb := host.Clean(goos, host.FromSlash(goos, b))
	if goos == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// computeHeadAncestors returns HEAD and every commit reachable from HEAD by
// walking parent edges in commits.
func computeHeadAncestors(commits []Commit, head string) map[string]bool {
	if head == "" {
		return nil
	}
	byHash := make(map[string]Commit, len(commits))
	for _, c := range commits {
		byHash[c.Hash] = c
	}
	ancestors := map[string]bool{head: true}
	queue := []string{head}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		c, ok := byHash[cur]
		if !ok {
			continue
		}
		for _, p := range c.Parents {
			if !ancestors[p] {
				ancestors[p] = true
				queue = append(queue, p)
			}
		}
	}
	return ancestors
}

// computeHeadDescendants returns every strict descendant of HEAD by reversing
// parent edges in commits and walking forward from HEAD.
func computeHeadDescendants(commits []Commit, head string) map[string]bool {
	if head == "" {
		return nil
	}
	children := make(map[string][]string, len(commits))
	for _, c := range commits {
		for _, p := range c.Parents {
			children[p] = append(children[p], c.Hash)
		}
	}
	descendants := map[string]bool{}
	queue := append([]string(nil), children[head]...)
	for _, ch := range queue {
		descendants[ch] = true
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if !descendants[ch] {
				descendants[ch] = true
				queue = append(queue, ch)
			}
		}
	}
	return descendants
}

type errorText string

func (e errorText) Error() string { return string(e) }

// refsSignature describes every ref, ref filter and checked out commit,
// which together decide the history.
func refsSignature(refs Refs, checkouts []Checkout, reflog bool, filters []string) string {
	var b strings.Builder
	if reflog {
		b.WriteString("reflog\n")
	}
	if len(filters) > 0 {
		b.WriteString("filter:")
		for _, f := range filters {
			b.WriteString(f + "\x00")
		}
		b.WriteString("\n")
	}
	for _, list := range [][]Ref{refs.Branches, refs.Remotes, refs.Tags} {
		for _, r := range list {
			b.WriteString(r.Name + " " + r.Hash + "\n")
		}
		b.WriteString("\n")
	}
	for _, c := range checkouts {
		b.WriteString(c.Head + "\n")
	}
	return b.String()
}

// Bind gives the view the scope its state lives in, which outlives every
// place it shows, such as the app's; Node and Toolbar bind to theirs
// otherwise.
func (v *View) Bind(cx *core.Scope) {
	if v.rev != nil {
		return
	}
	v.cx = cx
	v.rev, v.edits = core.NewSignal(cx, 0), core.NewSignal(cx, 0)
	v.dialogsMounted = core.NewSignal(cx, v.dialogsHost)
	cx.Cleanup(func() {
		if v.cx == cx {
			v.rev, v.edits, v.dialogsMounted, v.cx = nil, nil, nil, nil
		}
	})
}

// Dialogs mounts the view's modal dialogs independently of Node, so a host
// that shows the toolbar while Node is unmounted can mount Dialogs once at its
// window root. While Dialogs is mounted, Node omits its own copy.
func (v *View) Dialogs() core.Node { return core.Func(v.renderDialogs) }

func (v *View) renderDialogs(cx *core.Scope) core.Node {
	v.Bind(cx)
	v.dialogsHost++
	if sig := v.dialogsMounted; sig != nil {
		sig.Set(v.dialogsHost)
	}
	cx.Cleanup(func() {
		v.dialogsHost--
		if sig := v.dialogsMounted; sig != nil {
			sig.Set(v.dialogsHost)
		}
	})
	language := core.NewMemo(cx, func() string { v.track(); return v.opts.Language })
	return core.Dynamic(func(cx *core.Scope) core.Node {
		language.Get()
		var node core.Node
		cx.Untrack(func() {
			node = core.Show{When: func() bool { v.track(); return v.path != "" }, Then: v.dialogs}
		})
		return node
	})
}

// Node is the view: the refs pane beside the chosen section, and the view's
// dialogs. It fills the space it is given. Build it once; it follows the
// view's changes.
func (v *View) Node() core.Node { return core.Func(v.render) }

func (v *View) render(cx *core.Scope) core.Node {
	v.Bind(cx)
	cx.OnKey("mod+shift+f", v.openHistorySearch)
	if !v.opts.HideCurrentChanges {
		cx.OnKeyWith("mod+1", core.KeyOptions{When: core.KeyAlways}, func() {
			if v.path == "" {
				return
			}
			if v.section == sectionChanges {
				if v.commitInputRef != nil {
					v.commitInputRef.Focus()
				}
				return
			}
			v.section, v.seekChanges = sectionChanges, false
			v.loadChanges()
			v.targetChanged()
		})
	}
	cx.OnKeyWith("mod+2", core.KeyOptions{When: core.KeyAlways}, func() {
		if v.path == "" {
			return
		}
		if v.section == sectionCommits {
			if v.repo.head != "" {
				v.ref = ""
				v.revealCommit(v.repo.head)
				v.invalidate()
			}
			return
		}
		v.section, v.ref, v.seekChanges = sectionCommits, "", false
		v.targetChanged()
	})
	cx.OnKeyWith("mod+0", core.KeyOptions{When: core.KeyAlways}, func() {
		if v.path == "" || v.repo.head == "" {
			return
		}
		v.ref = ""
		v.revealCommit(v.repo.head)
		v.invalidate()
	})
	if !v.opts.ReadOnly {
		cx.OnKeyWith("mod+shift+b", core.KeyOptions{When: core.KeyNotEditing}, func() {
			if !v.canSync() {
				return
			}
			if t, ok := v.selectedOrHeadTarget(); ok {
				v.openRefAction(opBranch, t)
			}
		})
		cx.OnKeyWith("mod+shift+g", core.KeyOptions{When: core.KeyNotEditing}, func() {
			if !v.canSync() {
				return
			}
			if t, ok := v.selectedOrHeadTarget(); ok {
				v.openRefAction(opTag, t)
			}
		})
	}
	language := core.NewMemo(cx, func() string { v.track(); return v.opts.Language })
	return core.Dynamic(func(cx *core.Scope) core.Node {
		// The words change with the language, which builds the view again.
		language.Get()
		var node core.Node
		cx.Untrack(func() {
			node = core.Show{When: func() bool { v.track(); return v.path != "" }, Then: func(cx *core.Scope) core.Node {
				inlineDialogs := core.Show{
					When: func() bool {
						if v.dialogsMounted != nil {
							return v.dialogsMounted.Get() == 0
						}
						return v.dialogsHost == 0
					},
					Then: v.dialogs,
				}
				return core.View{Style: ui.FillRest, Children: []core.Node{v.split(cx), inlineDialogs}}
			}}
		})
		return node
	})
}

// split puts the refs pane beside the section, the user dragging the line
// between them.
func (v *View) split(cx *core.Scope) core.Node {
	width := func() core.Points {
		if f := v.opts.RefsWidth; f != nil {
			if w := f(); w > 0 {
				return w
			}
		}
		return core.Points(v.state.RefsWidth)
	}
	resize := func(size core.Points) {
		size = min(max(size, RefsMinWidth), RefsMaxWidth)
		if v.opts.RefsWidth != nil {
			if v.opts.OnRefsWidth != nil {
				v.opts.OnRefsWidth(size)
			}
			return
		}
		v.state.RefsWidth = float32(size)
		v.saveState()
	}
	return ui.ResizablePanelGroup{Axis: base.Horizontal, Style: ui.FillRest, TestID: "split",
		Panels: []base.ResizablePanel{
			{Size: width, MinSize: RefsMinWidth, MaxSize: RefsMaxWidth, OnResize: resize, TestID: "refs-pane",
				Style: core.Style{MinHeight: core.Pt(0)}, Children: []core.Node{v.refsPane(cx)}},
			{MinSize: sectionMinWidth, Style: core.Style{MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{v.sectionView(cx)}},
		}}
}

// sectionView shows the stopped operation above the chosen section.
func (v *View) sectionView(cx *core.Scope) core.Node {
	shown := core.NewMemo(cx, func() section { v.track(); return v.section })
	return core.View{Style: ui.FillRest, Children: []core.Node{
		v.operationBanner(cx),
		core.Dynamic(func(cx *core.Scope) core.Node {
			s := shown.Get()
			var node core.Node
			cx.Untrack(func() {
				switch s {
				case sectionCommits:
					node = v.historyView(cx)
				case sectionStash:
					node = v.filesView(cx, v.stashFiles, v.text("no_changes"))
				case sectionCompare:
					node = v.compareView(cx)
				default:
					if v.opts.HideCurrentChanges {
						node = v.historyView(cx)
					} else {
						node = v.filesView(cx, v.current, "")
					}
				}
			})
			return node
		}),
	}}
}

// dialogs are the view's dialogs, each shown while open.
func (v *View) dialogs(cx *core.Scope) core.Node {
	return core.Group{
		v.syncDialogView(cx), v.stashDialogView(cx), v.applyStashDialog(cx), v.stashRenameDialogView(cx),
		v.stashDeletionDialogView(cx), v.refDeletionDialog(cx), v.discardDialog(cx), v.discardChangeDialog(cx),
		v.restoreFileDialog(cx), v.abortOperationDialog(cx), v.refActionDialog(cx), v.remoteDialogView(cx),
		v.remoteDeletionDialog(cx), v.staleBranchesDialogView(cx), v.rebaseDialogView(cx), v.resetDialogView(cx),
		v.cherryPickDialogView(cx), v.revertDialogView(cx), v.pushTagDialogView(cx), v.fileHistoryDialogView(cx),
		v.blameDialogView(cx), v.historySearchDialogView(cx), v.interactiveRebaseDialogView(cx), v.bulkDialogView(cx),
		v.ignoreDialogView(cx), v.stopTrackingDialogView(cx), v.applyPatchDialogView(cx),
		v.activityDialogView(cx), v.repoSettingsDialogView(cx), v.submoduleAddDialogView(cx),
		v.submoduleRemoveDialogView(cx), v.conflictResolverDialogView(cx),
		v.gitFlowInitDialogView(cx), v.gitFlowDialogView(cx), v.lfsDialogView(cx),
		v.prsDialogView(cx), v.statsDialogView(cx),
		v.stashClearDialogView(cx), v.stashBranchDialogView(cx), v.worktreeRemoveDialogView(cx),
		v.rewordDialogView(cx), v.multiCommitDialogView(cx),
	}
}

// refsKey says what the refs pane's rows show, so it is built again only
// when they change; selection and bold rows follow on their own.
func (v *View) refsKey() string {
	v.track()
	var b strings.Builder
	fmt.Fprint(&b, v.opts.Language, v.path, "\x00", v.state.ShowReflog, len(v.repo.commits), v.compare.from != "", "\x00", v.refFilter, "\x00")
	fmt.Fprint(&b, v.state.BranchSortDate, v.state.RemoteBranchSortDate, v.state.TagSortDate, v.tagsHidden(), v.stashesHidden(), v.refFilters(), v.repo.usesLFS, v.repo.gitFlowInit, "\x00")
	if !v.opts.HideCurrentChanges {
		added, deleted := lineTotals(v.current.changes.Files)
		fmt.Fprint(&b, added, ",", deleted, "\x00")
	}
	for _, list := range [][]*refNode{v.repo.refTrees.branches, v.repo.refTrees.remotes, v.repo.refTrees.tags} {
		for _, n := range refLeaves(list) {
			fmt.Fprint(&b, n.path, " ", n.hash, " ", n.upstream, n.ahead, ",", n.behind, "\n")
		}
		b.WriteString("\x00")
	}
	for _, s := range v.repo.stashes {
		b.WriteString(s.Hash + s.Message + "\n")
	}
	for _, c := range v.repo.checkouts {
		fmt.Fprint(&b, c.Path, c.Branch, c.Head, c.Locked, "\n")
	}
	for _, s := range v.repo.submodules {
		fmt.Fprint(&b, s.Path, " ", s.Commit, " ", s.State, " ", s.URL, "\n")
	}
	for name := range v.repo.github {
		b.WriteString(name + "\n")
	}
	fmt.Fprint(&b, v.state.Pinned[v.pinnedRoot()])
	return b.String()
}

// refsPane leads to the worktree's changes and the history, and lists the
// branches, remote branches and tags in compact rows above their filter.
func (v *View) refsPane(cx *core.Scope) core.Node {
	rows := region(cx, v.refsKey, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 1, Padding: core.Symmetric(6, 8), FlexShrink: core.NoShrink}, Children: v.refRowsAll(cx)}
	})
	filter := filterField{Value: func() string { v.track(); return v.refFilter }, OnChange: func(s string) {
		v.refFilter = s
		v.invalidate()
	}, Label: v.text("filter_refs"), Placeholder: v.text("filter"), TestID: "ref-filter"}
	return core.View{Style: ui.FillRest, Children: []core.Node{
		ui.ScrollView{Style: ui.FillRest, Children: []core.Node{rows}},
		// The ref filter stays at the bottom while the refs scroll.
		core.View{Style: core.Style{Padding: core.All(8), FlexShrink: core.NoShrink}, Children: []core.Node{filter}},
	}}
}

// refRowsAll lists the refs pane's rows as the view holds them now.
func (v *View) refRowsAll(cx *core.Scope) []core.Node {
	colors := ui.ColorsOf(cx)
	trees, query := v.repo.refTrees, strings.TrimSpace(v.refFilter)
	var nodes []core.Node
	found := false
	if !v.opts.HideCurrentChanges {
		nodes = append(nodes, v.sidebarItem(cx, v.text("current_changes"), lucide.FileDiff,
			func() bool { return v.section == sectionChanges }, lineCounts(cx, v.current.changes.Files), func(core.PressEvent) {
				v.section, v.seekChanges = sectionChanges, false
				v.loadChanges()
				v.targetChanged()
			}, func() []core.MenuItem {
				unstaged := areaFiles(v.current, AreaUnstaged)
				staged := areaFiles(v.current, AreaStaged)
				canStage := v.canStage()
				g := &menuGroups{}
				if !v.opts.ReadOnly {
					g.item(v.text("stage_all"), !canStage || len(unstaged) == 0, func() { v.stageFiles(AreaUnstaged, unstaged) })
					g.item(v.text("unstage_all"), !canStage || len(staged) == 0, func() { v.stageFiles(AreaStaged, staged) })
					g.item(v.text("discard_all"), !canStage || len(unstaged) == 0, func() { v.askDiscard(unstaged) })
					g.group()
					g.item(v.text("stash_save_menu"), !v.canStash(), v.openStash)
				}
				g.item(v.text("save_unstaged_patch"), !canStage || len(unstaged) == 0, func() { v.saveWorktreePatch(false, nil, "unstaged.patch") })
				g.item(v.text("save_staged_patch"), !canStage || len(staged) == 0, func() { v.saveWorktreePatch(true, nil, "staged.patch") })
				if !v.opts.ReadOnly {
					g.item(v.text("apply_patch"), !v.canSync(), v.openApplyPatch)
				}
				g.group()
				g.item(v.text("refresh"), false, v.Reload)
				return g.items
			}, "current-changes"))
	}
	var count core.Node
	if n := len(v.repo.commits); n > 0 {
		count = line(strconv.Itoa(n), 11.5, ui.Regular, colors.Muted)
	}
	label := v.text("all_commits")
	if v.state.ShowReflog {
		label = v.text("all_commits_reflog")
	}
	nodes = append(nodes, v.sidebarItem(cx, label, lucide.GitGraph, func() bool { return v.section == sectionCommits && v.ref == "" }, count,
		func(core.PressEvent) {
			v.section, v.ref, v.seekChanges = sectionCommits, "", false
			v.targetChanged()
		}, func() []core.MenuItem {
			g := &menuGroups{}
			g.shortcut(v.text("search_history"), "mod+shift+f", false, v.openHistorySearch)
			g.shortcut(v.text("reveal_head"), "mod+0", v.repo.head == "", func() {
				v.ref = ""
				v.revealCommit(v.repo.head)
				v.invalidate()
			})
			g.check(v.text("show_reflog"), v.state.ShowReflog, false, func() {
				v.state.ShowReflog = !v.state.ShowReflog
				v.saveState()
				v.loadRepository()
			})
			if len(v.refFilters()) > 0 {
				g.item(v.text("clear_ref_filters"), false, v.clearRefFilters)
			}
			g.group()
			if !v.opts.ReadOnly {
				g.item(v.text("fetch_menu"), !v.canSync(), v.openFetch)
				g.item(v.text("apply_patch"), !v.canSync(), v.openApplyPatch)
				g.item(v.text("submodule_add"), !v.canSync(), v.openAddSubmodule)
			}
			g.item(v.text("stats_menu"), !v.available(), v.openStatsDialog)
			if !v.opts.ReadOnly {
				g.item(v.text("repo_settings_menu"), !v.available(), v.openRepoSettings)
			}
			g.group()
			g.check(v.text("hide_tags"), v.tagsHidden(), false, func() { v.setTagsHidden(!v.tagsHidden()) })
			g.check(v.text("hide_stashes"), v.stashesHidden(), false, func() { v.setStashesHidden(!v.stashesHidden()) })
			g.group()
			g.item(v.text("refresh"), false, v.Reload)
			return g.items
		}, "all-commits"))
	if v.compare.from != "" {
		nodes = append(nodes, ui.Tooltip{Text: v.compareLabel(), Trigger: v.sidebarItem(cx, v.text("compare_refs"), lucide.GitCompare,
			func() bool { return v.section == sectionCompare }, nil, func(core.PressEvent) {
				v.section, v.ref, v.seekChanges = sectionCompare, "", false
				v.targetChanged()
			}, func() []core.MenuItem {
				g := &menuGroups{}
				if v.compare.to != "" {
					g.item(v.text("compare_swap"), false, func() { v.openCompare(v.compare.to, v.compare.from) })
				}
				g.item(v.text("refresh"), false, v.loadCompare)
				g.group()
				g.item(v.text("compare_close"), false, func() {
					v.clearCompare()
					if v.section == sectionCompare {
						v.section, v.ref = sectionCommits, ""
					}
					v.targetChanged()
				})
				return g.items
			}, "compare")})
	}
	if pinned := v.pinnedRefs(); len(pinned) > 0 {
		visible := query == ""
		for _, ref := range pinned {
			visible = visible || strings.Contains(strings.ToLower(ref.name), strings.ToLower(query))
		}
		if visible {
			found = true
			nodes = append(nodes, v.refGroup(cx, "pinned", v.text("pinned_refs"), lucide.Pin, true, query != "", func() []core.MenuItem {
				g := &menuGroups{}
				g.item(v.text("unpin_all"), false, v.clearPinned)
				return g.items
			}, v.pinnedRows(cx, query)))
		}
	}
	groups := []struct {
		key, label string
		icon       func() *core.SVG
		open       bool
		nodes      []*refNode
		menu       func() []core.MenuItem
	}{
		{"branches", v.text("branches"), lucide.GitBranch, true, filterRefs(trees.branches, query), v.branchGroupMenu},
		{"remotes", v.text("remote_branches"), lucide.Cloud, false, filterRefs(trees.remotes, query), v.remoteGroupMenu},
		{"tags", v.text("tags"), lucide.Tag, false, filterRefs(trees.tags, query), v.tagGroupMenu},
	}
	for _, g := range groups {
		if g.key == "tags" && v.tagsHidden() {
			continue
		}
		// A filter hides the groups it empties.
		if query == "" || len(g.nodes) > 0 {
			found = true
			nodes = append(nodes, v.refGroup(cx, g.key, g.label, g.icon, g.open, query != "", g.menu, v.refRows(cx, g.key, query != "", g.nodes, 0)))
		}
	}
	// Stashes show only when there are some and not hidden.
	if !v.stashesHidden() {
		if stashes := filterStashes(v.repo.stashes, query); len(stashes) > 0 {
			found = true
			nodes = append(nodes, v.refGroup(cx, "stashes", v.text("stashes"), lucide.Archive, true, query != "", v.stashGroupMenu, v.stashRows(cx, stashes)))
		}
	}
	// Submodules show when the repository has any.
	if subs := filterSubmodules(v.repo.submodules, query); len(subs) > 0 {
		found = true
		nodes = append(nodes, v.refGroup(cx, "submodules", v.text("submodules"), lucide.Package, true, query != "", v.submoduleGroupMenu, v.submoduleRows(cx, subs)))
	}
	if remote, repo, hasHost := v.defaultHostingRemote(); hasHost && (query == "" || strings.Contains(strings.ToLower(v.text("prs_title")), strings.ToLower(query))) {
		found = true
		nodes = append(nodes, v.sidebarItem(cx, v.text("prs_title"), lucide.GitPullRequest,
			func() bool { return false }, nil, func(core.PressEvent) { v.openPRsDialog() }, func() []core.MenuItem {
				g := &menuGroups{}
				g.item(v.text("prs_open_menu"), !v.available(), v.openPRsDialog)
				if !v.opts.ReadOnly {
					g.item(v.createPRLabel(repo), !v.available(), func() { v.openCreatePRDialog(remote, repo, v.tracking.Branch) })
				}
				if listURL := repo.ListPRsURL(); listURL != "" {
					g.group()
					g.item(v.text("pr_open_list_web"), false, func() { v.openURL(cx, listURL) })
				}
				return g.items
			}, "ref-pull-requests"))
	}
	if v.repo.usesLFS && (query == "" || strings.Contains(strings.ToLower(v.text("lfs_title")), strings.ToLower(query))) {
		found = true
		nodes = append(nodes, v.sidebarItem(cx, v.text("lfs_title"), lucide.HardDrive,
			func() bool { return false }, nil, func(core.PressEvent) { v.openLFSDialog() }, func() []core.MenuItem {
				can := v.canSync()
				g := &menuGroups{}
				g.item(v.text("lfs_open_menu"), !v.available(), v.openLFSDialog)
				if !v.opts.ReadOnly {
					g.group()
					g.item(v.text("lfs_pull_menu"), !can, func() {
						v.runLFSAction(func(c gitlfs.Client, p string) error { return c.Pull(context.Background(), p) })
					})
					g.item(v.text("lfs_fetch_menu"), !can, func() {
						v.runLFSAction(func(c gitlfs.Client, p string) error { return c.Fetch(context.Background(), p) })
					})
					g.item(v.text("lfs_prune_menu"), !can, func() {
						v.runLFSAction(func(c gitlfs.Client, p string) error { return c.Prune(context.Background(), p) })
					})
				}
				return g.items
			}, "ref-git-lfs"))
	}
	if !found {
		nodes = append(nodes, core.View{Style: core.Style{Padding: core.Symmetric(4, 8)}, Children: []core.Node{muted(cx, v.text("no_results"), 12)}})
	}
	return nodes
}

// lineTotals counts the lines files add and delete in total.
func lineTotals(files []FileChange) (added, deleted int) {
	for _, f := range files {
		added += f.Added
		deleted += f.Deleted
	}
	return added, deleted
}

// lineCounts shows the lines files add and delete in total, or is nil when
// they change none.
func lineCounts(cx *core.Scope, files []FileChange) core.Node {
	added, deleted := lineTotals(files)
	if added == 0 && deleted == 0 {
		return nil
	}
	colors := ui.ColorsOf(cx)
	var nodes []core.Node
	if added > 0 {
		nodes = append(nodes, line("+"+strconv.Itoa(added), 11.5, ui.Regular, colors.Up))
	}
	if deleted > 0 {
		nodes = append(nodes, line("−"+strconv.Itoa(deleted), 11.5, ui.Regular, colors.Danger))
	}
	r := row(4, nodes...)
	r.Style.FlexShrink = core.NoShrink
	return r
}

// filterField is the refs pane's search field.
type filterField struct {
	Value              func() string
	OnChange           func(string)
	Label, Placeholder string
	TestID             string
}

// Render implements core.Node.
func (f filterField) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
		ui.Input{Value: f.Value, OnChange: f.OnChange, Label: f.Label, Placeholder: f.Placeholder, TestID: f.TestID,
			Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: 12, Padding: core.Edges{Left: 26, Right: 8}}},
		core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(8)}, PointerEvents: core.PointerEventsNone,
			Children: []core.Node{tintedIcon(lucide.Search, 14, colors.Muted)}},
	}}
}

// treeRow is the compact height of the refs pane's rows.
const treeRow = 24

// The refs pane's tree: a group's rows start indentSpan in,
// each level of a folder indents levelSpan more, and every row keeps an
// arrowSlot for a folder's arrow, its label gap after it.
const (
	indentSpan, levelSpan, arrowSlot = 22, 16, 16
	// arrowSpan is the width a ref group's arrow and its gap add before
	// the group's icon, which the entries' icons line up with.
	arrowSpan = 22
	// headingSize is the groups' headings', 0.8 rem of 13 point text.
	headingSize = 10.4
)

// rowStyle is a refs pane row's look: compact, rounded, and filled while
// selected, with indent before its content.
func rowStyle(cx *core.Scope, indent core.Points, gap core.Points) (core.Style, func() core.Style) {
	colors := ui.ColorsOf(cx)
	return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: gap, Height: core.Pt(treeRow), FlexShrink: core.NoShrink,
			Padding: core.Edges{Left: indent, Right: 8}, CornerRadius: 8, Cursor: core.CursorDefault},
		func() core.Style { return core.Style{Selected: &core.Style{Background: ui.Alpha(colors.Text(), 0.1)}} }
}

// sidebarItem is a refs pane entry as compact as the tree rows below it,
// followed by trailing, such as a count, unless it is nil. Its icon lines
// up with the ref groups' icons, which follow their disclosure arrow.
func (v *View) sidebarItem(cx *core.Scope, label string, icon func() *core.SVG, selected func() bool, trailing core.Node,
	press func(core.PressEvent), menu func() []core.MenuItem, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	style, styleFunc := rowStyle(cx, 8+arrowSpan, 6)
	text := line(label, 13, ui.Regular, colors.Text)
	text.Style.FlexGrow = 1
	children := []core.Node{tintedIcon(icon, 14, colors.Accent), text}
	if trailing != nil {
		children = append(children, trailing)
	}
	r := core.View{Role: core.RoleButton, Label: label, TestID: testID, Selected: v.is(selected), NoFocus: true,
		Style: style, StyleFunc: styleFunc, OnPress: press, Children: children}
	if menu != nil {
		r.OnContextMenu = v.menuOn(cx, menu)
	}
	return r
}

// treeIndent is where a tree row's arrow slot starts at depth.
func treeIndent(depth int) core.Points { return 4 + levelSpan*core.Points(depth) }

// treeItem is a ref's row in the refs pane, indented by depth, bold while
// bold says, which a press chooses and a double click activates.
func (v *View) treeItem(cx *core.Scope, label, tip string, depth int, selected, bold func() bool, press, activate func(), menu func() []core.MenuItem, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	style, styleFunc := rowStyle(cx, treeIndent(depth), 2)
	text := line(label, 13, ui.Regular, colors.Text)
	text.StyleFunc = func() core.Style {
		v.track()
		s := core.Style{Color: colors.Text()}
		if bold != nil && bold() {
			s.FontWeight = ui.Bold
		}
		return s
	}
	slot := core.View{Style: core.Style{Width: core.Pt(arrowSlot), FlexShrink: core.NoShrink}}
	r := core.View{Role: core.RoleButton, Label: label, TestID: testID, Selected: v.is(selected), NoFocus: true,
		Style: style, StyleFunc: styleFunc, Children: []core.Node{slot, text},
		OnPress: func(e core.PressEvent) {
			if e.Clicks >= 2 && activate != nil {
				activate()
				return
			}
			if press != nil {
				press()
			}
		}}
	if menu != nil {
		r.OnContextMenu = v.menuOn(cx, menu)
	}
	if tip == "" {
		return r
	}
	return ui.Tooltip{Text: tip, Trigger: r}
}

// disclosure is the refs pane row key's disclosure, restored from state and
// otherwise open when open is set.
func (v *View) disclosure(key string, open bool) bool {
	if saved, ok := v.state.Groups[key]; ok {
		return saved
	}
	return open
}

// rememberDisclosure saves the refs pane row key's disclosure, dropping it
// once it is back to the default open.
func (v *View) rememberDisclosure(key string, state, open bool) {
	groups := map[string]bool{}
	for k, open := range v.state.Groups {
		groups[k] = open
	}
	if state == open {
		delete(groups, key)
	} else {
		groups[key] = state
	}
	v.state.Groups = groups
	v.saveState()
	v.invalidate()
}

// shownFunc reads the disclosure of the refs pane row key as the view
// changes; a filter shows it open.
func (v *View) shownFunc(key string, open, filtering bool) func() bool {
	return func() bool {
		v.track()
		return filtering || v.disclosure(key, open)
	}
}

// refGroup lists rows under a collapsible heading, led by icon, whose
// disclosure is remembered and springs open and closed. A filter shows the
// group open, and menu fills the heading's context menu unless it is nil.
func (v *View) refGroup(cx *core.Scope, key, label string, icon func() *core.SVG, open, filtering bool, menu func() []core.MenuItem, rows []core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	shown := v.shownFunc(key, open, filtering)
	title := line(label, headingSize, ui.Bold, colors.Muted)
	title.Style.FlexGrow = 1
	heading := core.View{Role: core.RoleButton, Label: label, Expanded: shown, NoFocus: true, TestID: "group-" + key,
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(treeRow), Padding: core.Symmetric(0, 8),
			CornerRadius: 8, Cursor: core.CursorDefault},
		OnPress: func(core.PressEvent) {
			if !filtering {
				v.rememberDisclosure(key, !v.disclosure(key, open), open)
			}
		},
		Children: []core.Node{disclosureArrow(cx, shown), tintedIcon(icon, 14, colors.Accent), title}}
	if menu != nil {
		heading.OnContextMenu = v.menuOn(cx, menu)
	}
	return base.Collapsible{Open: shown, Reveal: func() bool { return true }, Style: core.Style{FlexShrink: core.NoShrink},
		Children: []core.Node{heading},
		Content:  core.View{Style: core.Style{Gap: 1, Padding: core.Edges{Top: 2, Bottom: 2, Left: indentSpan}}, Children: rows}}
}

// disclosureArrow is a disclosure's arrow, pointing along the line and
// turning down as open says it opens.
func disclosureArrow(cx *core.Scope, open func() bool) core.Node {
	style := core.Style{FlexShrink: core.NoShrink, Width: core.Pt(arrowSlot), Height: core.Pt(arrowSlot), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
	if !ui.ReduceMotion(cx) {
		style.Transition = core.Transition{Duration: 200 * time.Millisecond, Easing: core.EaseOut, Properties: core.TransitionTransform}
	}
	return core.View{Style: style, StyleFunc: func() core.Style {
		var degrees float32
		if open() {
			degrees = 90
		}
		return core.Style{Transform: core.Transform{Rotate: degrees}}
	}, Children: []core.Node{tintedIcon(lucide.ChevronRight, 12, ui.ColorsOf(cx).Muted)}}
}

// currentRef reports whether the refs pane's ref in group is the
// worktree's: its branch, that branch's upstream or a tag at its commit.
func (v *View) currentRef(group string, n *refNode) bool {
	switch group {
	case "branches":
		branch := v.checkedOutBranch()
		return branch != "" && n.path == branch
	case "remotes":
		return n.path == v.tracking.Upstream
	case "tags":
		return n.hash == v.repo.head
	}
	return false
}

// refRows lists refs as a tree of their name's folders, whose disclosure is
// remembered; choosing a ref selects its commit in the history. A filter
// shows the folders open.
func (v *View) refRows(cx *core.Scope, group string, filtering bool, nodes []*refNode, depth int) []core.Node {
	colors := ui.ColorsOf(cx)
	var rows []core.Node
	for _, n := range nodes {
		id := group + "/" + n.path
		if n.children == nil {
			tip := ""
			if n.name != n.path {
				tip = n.path
			}
			rows = append(rows, v.treeItem(cx, n.name, tip, depth,
				func() bool { return v.section == sectionCommits && v.ref == id },
				func() bool { return v.currentRef(group, n) },
				func() { v.revealCommit(n.hash); v.ref = id; v.invalidate() },
				func() { v.openCheckout(nodeTarget(group, n)) },
				func() []core.MenuItem { return v.refMenu(cx, nodeTarget(group, n), n) }, "ref-"+id))
			continue
		}
		// A folder's key ends in a slash, so it never meets a ref's.
		key := id + "/"
		open := v.shownFunc(key, true, filtering)
		children := []core.Node{disclosureArrow(cx, open)}
		// A remote's folder carries the mark of its host, nearer its label
		// than the arrow is, and its menu. Other ref folders get a folder menu.
		var menu func() []core.MenuItem
		if _, remote := v.repo.remoteURLs[n.path]; remote && group == "remotes" {
			children = append(children, core.View{Style: core.Style{FlexShrink: core.NoShrink, Margin: core.Edges{Left: 2, Right: 4}},
				Children: []core.Node{tintedIcon(remoteIcon(v.repo.github, n.path), 14, colors.Text)}})
			menu = func() []core.MenuItem { return v.remoteMenu(cx, n.path) }
		} else {
			node := n
			menu = func() []core.MenuItem { return v.refFolderMenu(cx, group, node) }
		}
		children = append(children, line(n.name, 13, ui.Regular, colors.Text))
		style, _ := rowStyle(cx, treeIndent(depth), 2)
		folder := core.View{Role: core.RoleButton, Label: n.name, Expanded: open, NoFocus: true, TestID: "folder-" + id,
			Style: style, Children: children, OnPress: func(core.PressEvent) {
				if !filtering {
					v.rememberDisclosure(key, !v.disclosure(key, true), true)
				}
			}}
		if menu != nil {
			folder.OnContextMenu = v.menuOn(cx, menu)
		}
		rows = append(rows, base.Collapsible{Open: open, Reveal: func() bool { return true }, Style: core.Style{FlexShrink: core.NoShrink},
			Children: []core.Node{folder},
			Content:  core.View{Style: core.Style{Gap: 1, Padding: core.Edges{Top: 1}}, Children: v.refRows(cx, group, filtering, n.children, depth+1)}})
	}
	return rows
}

// refFolderMenu is the context menu for a branch, remote-subfolder, or tag folder row.
func (v *View) refFolderMenu(cx *core.Scope, group string, folder *refNode) []core.MenuItem {
	g := &menuGroups{}
	g.item(v.text("expand_all"), false, func() { v.setFolderDisclosures(group, []*refNode{folder}, true) })
	g.item(v.text("collapse_all"), false, func() { v.setFolderDisclosures(group, []*refNode{folder}, false) })
	if group == "branches" && !v.opts.ReadOnly {
		leaves := refLeaves(folder.children)
		pre := map[string]bool{}
		for _, leaf := range leaves {
			if !v.checkedOut(leaf.path) {
				pre[leaf.path] = true
			}
		}
		g.group()
		g.item(v.textf("delete_branches_in_folder", map[string]any{"Folder": folder.path}), !v.canSync() || len(pre) == 0, func() {
			v.openBulkPreselected(bulkDeleteBranches, pre)
		})
	}
	g.group()
	g.item(v.text("copy_folder_name"), false, func() { cx.SetClipboard(folder.path) })
	return g.items
}

// setFolderDisclosures expands or collapses every folder node under nodes in group.
func (v *View) setFolderDisclosures(group string, nodes []*refNode, open bool) {
	groups := map[string]bool{}
	for k, val := range v.state.Groups {
		groups[k] = val
	}
	var walk func(list []*refNode)
	walk = func(list []*refNode) {
		for _, n := range list {
			if n.children == nil {
				continue
			}
			key := group + "/" + n.path + "/"
			// Default folder disclosure is true; remove key when back to default.
			if open {
				delete(groups, key)
			} else {
				groups[key] = false
			}
			walk(n.children)
		}
	}
	walk(nodes)
	if len(groups) == 0 {
		groups = nil
	}
	v.state.Groups = groups
	v.saveState()
	v.invalidate()
}

// worktreeRemoveDialog confirms removing a linked worktree, with an optional force flag.
type worktreeRemoveDialog struct {
	open  bool
	path  string
	force bool
}

func (v *View) openRemoveWorktree(dir string) {
	if !v.canSync() || dir == "" {
		return
	}
	v.worktreeRemove = worktreeRemoveDialog{open: true, path: dir}
	v.invalidate()
}

func (v *View) worktreeRemoveDialogView(cx *core.Scope) core.Node {
	d := &v.worktreeRemove
	run := func() {
		dir, force := d.path, d.force
		d.open = false
		v.run(OpWorktree, v.text("worktree_remove_failed"), func(git Git, p string) error {
			return git.RemoveWorktree(p, dir, force)
		})
	}
	return v.dialogNode(cx, dialogSpec{
		open:   &d.open,
		alert:  true,
		testID: "worktree-remove-dialog",
		title: func() string {
			return v.textf("worktree_remove_title", map[string]any{"Worktree": v.worktreeName(d.path)})
		},
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{
				muted(cx, v.text("worktree_remove_message"), 13),
				v.toggle(cx, &d.force, v.text("worktree_remove_force"), nil),
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("worktree_remove_confirm"), v.canSync, run, "confirm")}
		},
	})
}

// worktreeMenu adds the submenu of another worktree, w, to g: opening its
// directory, locking and removing it, and copying its path.
func (v *View) worktreeMenu(cx *core.Scope, g *menuGroups, w Checkout) {
	isMain := len(v.repo.checkouts) > 0 && samePath(v.git.os(), w.Path, v.repo.checkouts[0].Path)
	can := v.canSync()
	m := &menuGroups{}
	if v.opts.OpenFile != nil {
		m.item(v.text("open_folder"), false, func() {
			go func() {
				if err := v.opts.OpenFile(w.Path); err != nil {
					v.showFileActionError(v.text("open_folder_failed"), err)
				}
			}()
		})
	}
	if v.opts.RevealFile != nil {
		m.item(v.text("show_in_file_manager"), false, func() { go v.opts.RevealFile(w.Path) })
	}
	if v.opts.OpenInTerminal != nil {
		m.item(v.text("open_in_terminal"), false, func() { go v.opts.OpenInTerminal(w.Path) })
	}
	if v.opts.OpenInEditor != nil {
		m.item(v.text("open_in_editor"), false, func() { go v.opts.OpenInEditor(w.Path) })
	}
	if !v.opts.ReadOnly {
		m.group()
		if w.Locked {
			m.item(v.text("worktree_unlock"), !can || isMain, func() {
				v.run(OpWorktree, v.text("worktree_unlock_failed"), func(git Git, p string) error {
					return git.UnlockWorktree(p, w.Path)
				})
			})
		} else {
			m.item(v.text("worktree_lock"), !can || isMain, func() {
				v.run(OpWorktree, v.text("worktree_lock_failed"), func(git Git, p string) error {
					return git.LockWorktree(p, w.Path)
				})
			})
		}
		m.item(v.text("worktree_remove"), !can || isMain, func() { v.openRemoveWorktree(w.Path) })
	}
	m.group()
	m.item(v.text("copy_worktree_path"), false, func() { cx.SetClipboard(w.Path) })
	g.submenu(v.textf("worktree_submenu", map[string]any{"Worktree": v.worktreeName(w.Path)}), false, m.items)
}

// otherWorktree is the worktree other than the shown one that has the local
// branch checked out.
func (v *View) otherWorktree(branch string) (Checkout, bool) {
	for _, c := range v.repo.checkouts {
		if branch != "" && c.Branch == branch && !samePath(v.git.os(), c.Path, v.path) {
			return c, true
		}
	}
	return Checkout{}, false
}

// saveWorktreePatch writes unstaged or staged diff (optionally restricted to
// paths) to a patch file chosen by the user.
func (v *View) saveWorktreePatch(staged bool, paths []string, defaultName string) {
	top := v.current.changes.Top
	if top == "" {
		top = v.path
	}
	git := v.git
	title, failed := v.text("ref_save_patch_title"), v.text("ref_save_patch_failed")
	go func() {
		data, err := git.WorktreeDiff(top, staged, paths...)
		if err == nil {
			_, err = v.saveFile(title, defaultName, data)
		}
		if err != nil {
			v.showFileActionError(failed, err)
		}
	}()
}

// worktreeName is the last part of a worktree's path.
func (v *View) worktreeName(p string) string { return host.Base(v.git.os(), p) }

// iconButton is a small square ghost button with a tooltip; active ones
// show their option is on.
func (v *View) iconButton(label string, icon func() *core.SVG, size core.Points, active func() bool, disabled func() bool, press func(), testID string) core.Node {
	return ui.IconButton{Icon: icon, Label: label, Size: size, IconSize: 16, Selected: active, Disabled: disabled, OnPress: press, TestID: testID}
}

// customCommandItems appends a Custom Commands submenu to g when Options
// supplies matching commands for any of targets.
func (v *View) customCommandItems(g *menuGroups, targets []string, ctx CustomCommandContext) {
	if v.opts.CustomCommands == nil || v.opts.RunCustomCommand == nil {
		return
	}
	seen := map[string]bool{}
	var items []core.MenuItem
	for _, target := range targets {
		for _, cmd := range v.opts.CustomCommands(target) {
			if cmd.ID == "" || seen[cmd.ID] {
				continue
			}
			seen[cmd.ID] = true
			id := cmd.ID
			c := ctx
			items = append(items, core.MenuItem{
				Label:    cmd.Name,
				OnSelect: func() { v.opts.RunCustomCommand(id, c) },
			})
		}
	}
	if len(items) == 0 {
		return
	}
	g.group()
	g.submenu(v.text("custom_commands"), false, items)
}

// customFileCommandItems appends file-targeted custom commands for files.
func (v *View) customFileCommandItems(g *menuGroups, files []FileChange) {
	if len(files) == 0 || v.opts.CustomCommands == nil || v.opts.RunCustomCommand == nil {
		return
	}
	selected := make([]string, 0, len(files))
	for _, f := range files {
		selected = append(selected, f.Path)
	}
	v.customCommandItems(g, []string{"file"}, CustomCommandContext{
		WorktreePath:  v.path,
		Branch:        v.tracking.Branch,
		FilePath:      files[0].Path,
		SelectedFiles: selected,
	})
}
