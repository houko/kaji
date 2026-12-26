package state

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Limits on what one share brings in (Alma's share extension): files larger than ShareMaxFileBytes are refused, and items past ShareMaxItems are dropped.
const (
	ShareMaxFileBytes = 25 * 1024 * 1024
	ShareMaxItems     = 10
)

// ShareDraft is what another app shared into Kaji, waiting in the share sheet for the user to send it or discard it: the shared text and links, and the shared files copied into the app's data directory, since the system's copies live in a cache that does not last.
type ShareDraft struct {
	ID         string       `json:"id"`
	Text       string       `json:"text,omitempty"`
	Files      []OutboxFile `json:"files,omitempty"`
	ReceivedAt time.Time    `json:"receivedAt"`
}

// ShareTarget is where the share sheet sends a share: SessionID's chat, or with SessionID empty a new session of Provider in WorkspaceID, on host HostID.
type ShareTarget struct {
	HostID      string
	SessionID   string
	WorkspaceID string
	Provider    string
}

// ShareInState holds the shares other apps delivered until the share sheet sends or discards them. Shared content is untrusted: nothing is sent until the user confirms it in the sheet.
type ShareInState struct {
	app *AppState
	// Pending are the received shares, oldest first; they outlive a restart, so a share the app was closed on still waits.
	Pending *core.Persisted[[]ShareDraft]
	// LastHost is the host the last share went to, offered first.
	LastHost *core.Persisted[string]
	// dir holds the shared files' copies, one folder per share; it is empty on the web, which receives no shares.
	dir string
}

func newShareInState(cx *core.Scope, s *AppState) *ShareInState {
	dir := ""
	if data := cx.DataDir(); data != "" {
		dir = filepath.Join(data, "shared")
	}
	return &ShareInState{
		app:      s,
		Pending:  core.NewPersisted(cx, "kaji.sharedIn", []ShareDraft(nil), core.PersistOptions{}),
		LastHost: core.NewPersisted(cx, "kaji.shareLastHost", "", core.PersistOptions{}),
		dir:      dir,
	}
}

// Listen receives what other apps share while cx lives: iOS's share extension and Android's share intent (nsgo.yaml's share_types). A share that launched the app arrives once this registers.
func (sh *ShareInState) Listen(cx *core.Scope) {
	mobile.OnShared(cx, sh.Receive)
}

// Current is the share the sheet shows, the oldest waiting one (tracked).
func (sh *ShareInState) Current() *ShareDraft {
	list := sh.Pending.Get()
	if len(list) == 0 {
		return nil
	}
	d := list[0]
	return &d
}

// Receive turns one delivered share into a ShareDraft: text and links become its text, and files are copied out of the system's cache right away. Files over ShareMaxFileBytes are refused and items past ShareMaxItems dropped, each with a notice.
func (sh *ShareInState) Receive(items []core.SharedItem) {
	if len(items) > ShareMaxItems {
		sh.app.Toasts.Show(uiWarning(locales.ShareTooManyItems(sh.app.Scope, ShareMaxItems)))
		items = items[:ShareMaxItems]
	}
	draft := ShareDraft{ID: "share-" + uuid.NewString()[:8], ReceivedAt: sh.app.Scope.WallTime()}
	var texts []string
	for _, it := range items {
		if it.Path == "" {
			if t := strings.TrimSpace(it.Text); t != "" {
				texts = append(texts, t)
			}
			continue
		}
		f, err := sh.copyIn(draft.ID, it)
		if err != nil {
			sh.app.NotifyError(err.Error())
			continue
		}
		draft.Files = append(draft.Files, f)
	}
	draft.Text = strings.Join(texts, "\n\n")
	if len(draft.Files) == 0 && sh.dir != "" {
		// Every file was refused: drop the folder made for their copies.
		_ = os.Remove(filepath.Join(sh.dir, draft.ID))
	}
	if draft.Text == "" && len(draft.Files) == 0 {
		return
	}
	_ = sh.Pending.Update(func(prev []ShareDraft) []ShareDraft {
		return append(slices.Clone(prev), draft)
	})
}

// copyIn copies a shared file into the share's folder in the app's data directory.
func (sh *ShareInState) copyIn(shareID string, it core.SharedItem) (OutboxFile, error) {
	name := filepath.Base(strings.TrimSpace(it.Name))
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = filepath.Base(it.Path)
	}
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = pastedFileName(core.PastedFile{MIME: it.MIME})
	}
	if sh.dir == "" {
		return OutboxFile{}, fmt.Errorf("%s: %s", name, locales.ShareFilesUnsupported(sh.app.Scope))
	}
	src, err := os.Open(it.Path)
	if err != nil {
		return OutboxFile{}, err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return OutboxFile{}, err
	}
	if info.Size() > ShareMaxFileBytes {
		return OutboxFile{}, fmt.Errorf("%s", locales.ComposerAttachmentTooLarge(sh.app.Scope, name, formatMegabytes(ShareMaxFileBytes)))
	}
	dir := filepath.Join(sh.dir, shareID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return OutboxFile{}, err
	}
	dst := filepath.Join(dir, uniqueFileName(dir, name))
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return OutboxFile{}, err
	}
	n, err := io.Copy(out, io.LimitReader(src, ShareMaxFileBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > ShareMaxFileBytes {
		err = fmt.Errorf("%s", locales.ComposerAttachmentTooLarge(sh.app.Scope, name, formatMegabytes(ShareMaxFileBytes)))
	}
	if err != nil {
		_ = os.Remove(dst)
		return OutboxFile{}, err
	}
	return OutboxFile{Name: filepath.Base(dst), MIME: it.MIME, Path: dst, Size: n}, nil
}

// uniqueFileName keeps two shared files of the same name apart: "shot.png", then "shot-2.png".
func uniqueFileName(dir, name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	candidate := name
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d%s", stem, i, ext)
	}
}

// Discard drops a waiting share and deletes its files.
func (sh *ShareInState) Discard(id string) {
	sh.take(id)
	if sh.dir != "" && id != "" {
		_ = os.RemoveAll(filepath.Join(sh.dir, id))
	}
}

// take removes a waiting share from the list and returns it.
func (sh *ShareInState) take(id string) (ShareDraft, bool) {
	var found ShareDraft
	ok := false
	_ = sh.Pending.Update(func(prev []ShareDraft) []ShareDraft {
		return slices.DeleteFunc(slices.Clone(prev), func(d ShareDraft) bool {
			if d.ID == id {
				found, ok = d, true
				return true
			}
			return false
		})
	})
	return found, ok
}

// Send sends a share the user confirmed as text with the files they kept, through the host's outbox, so it waits there while the host is unreachable; the files the user removed are deleted. It opens the chat the share went to.
func (sh *ShareInState) Send(id string, target ShareTarget, text string, keep []OutboxFile) {
	text = strings.TrimSpace(text)
	if text == "" && len(keep) == 0 {
		return
	}
	if target.SessionID == "" && target.WorkspaceID == "" {
		return
	}
	draft, ok := sh.take(id)
	if !ok {
		return
	}
	kept := map[string]bool{}
	for _, f := range keep {
		kept[f.Path] = true
	}
	var files []OutboxFile
	for _, f := range draft.Files {
		if kept[f.Path] {
			files = append(files, f)
		} else {
			_ = os.Remove(f.Path)
		}
	}
	app := sh.app
	entry := OutboxEntry{Text: text, Files: files}
	if target.SessionID != "" {
		entry.ID = newClientMessageID()
		entry.SessionID = target.SessionID
	} else {
		cfg := app.Chat.newSessionConfig(target.Provider)
		entry.ID = newIdempotencyKey(protocol.CreationKindSession)
		entry.WorkspaceID, entry.Config = target.WorkspaceID, &cfg
	}
	_ = sh.LastHost.Set(target.HostID)

	// Open the chat the share went to, where it shows as waiting until the host takes it.
	app.ActiveNav.Set(NavWorkspace)
	app.ActivePane.Set(PaneChat)
	if target.SessionID != "" {
		for _, a := range app.Sessions.GetUntracked() {
			if a.ID == target.SessionID && app.SelectedWorkspaceID.GetUntracked() != a.WorkspaceID {
				app.SelectWorkspace(a.WorkspaceID)
				break
			}
		}
		app.SelectSession(target.SessionID)
	} else {
		if app.SelectedWorkspaceID.GetUntracked() != target.WorkspaceID {
			app.SelectWorkspace(target.WorkspaceID)
		}
		app.SelectedSessionID.Set("")
	}
	app.Outbox.Enqueue(target.HostID, entry)
	// The share is sent whether or not the user stays on the page over its chat.
	app.Cloudflare.Leave(func() {})
}

// SelectHost makes hostID the active host, connecting to it, so the share sheet lists its sessions and workspaces.
func (sh *ShareInState) SelectHost(hostID string) {
	if hostID == sh.app.ActiveHostID.GetUntracked() {
		return
	}
	for _, h := range sh.app.Hosts.GetUntracked() {
		if h.ID == hostID {
			go sh.app.ConnectHost(h)
			return
		}
	}
}

// HostsByRecent lists the saved hosts with the one the last share went to first.
func (sh *ShareInState) HostsByRecent() []HostEntry {
	hosts := slices.Clone(sh.app.Hosts.Get())
	last := sh.LastHost.Get()
	sort.SliceStable(hosts, func(i, j int) bool { return hosts[i].ID == last && hosts[j].ID != last })
	return hosts
}

// ShareSessions lists the active host's sessions a share can go to, those that need attention first, then the most recently active, filtered by query over their titles and workspaces (tracked).
func (sh *ShareInState) ShareSessions(query string) []protocol.SessionSnapshot {
	app := sh.app
	wsTitles := map[string]string{}
	for _, w := range app.Workspaces.Get() {
		wsTitles[w.ID] = w.Title
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var out []protocol.SessionSnapshot
	for _, a := range app.Sessions.Get() {
		if a.Archived || a.ParentSessionID != "" || a.SideChatOf != "" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(a.Title), q) && !strings.Contains(strings.ToLower(wsTitles[a.WorkspaceID]), q) {
			continue
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].AttentionRequired != out[j].AttentionRequired {
			return out[i].AttentionRequired
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// newSessionConfig is a new session's configuration for provider with the model, mode and thinking level last used with it.
func (u *ChatUXState) newSessionConfig(provider string) protocol.SessionConfig {
	if provider == "" {
		provider = u.Preferences.GetUntracked().Provider
	}
	if provider == "" {
		provider = u.app.ComposerProvider.GetUntracked()
	}
	pref := u.Preferences.GetUntracked().ProviderPreferences[provider]
	cfg := protocol.SessionConfig{Provider: provider, Model: pref.Model, Mode: pref.Mode}
	if pref.Model != "" {
		cfg.ThinkingOption = pref.ThinkingByModel[pref.Model]
	}
	return cfg
}
