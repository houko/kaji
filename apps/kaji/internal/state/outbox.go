package state

import (
	"context"
	"errors"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// errNotConnected reports a request made while no daemon is connected; it never reached a daemon.
var errNotConnected = errors.New("Not connected to daemon")

// OutboxFile is a file waiting in the outbox: a copy in the app's data directory, uploaded into the target workspace when its message is sent.
type OutboxFile struct {
	Name string `json:"name"`
	MIME string `json:"mime,omitempty"`
	Path string `json:"path"`
	Size int64  `json:"size,omitempty"`
}

// OutboxEntry is a message waiting for its host to connect (Alma's outbox per computer): a message to SessionID, or with SessionID empty the first prompt of a new session in WorkspaceID. ID is the message's ClientMessageID, or the new session's IdempotencyKey, made when the message was written; every resend reuses it, so a send the daemon already took before an uncertain failure is not delivered twice.
type OutboxEntry struct {
	ID          string                       `json:"id"`
	SessionID   string                       `json:"sessionId,omitempty"`
	WorkspaceID string                       `json:"workspaceId,omitempty"`
	Config      *protocol.SessionConfig      `json:"config,omitempty"`
	Text        string                       `json:"text,omitempty"`
	Attachments []protocol.SessionAttachment `json:"attachments,omitempty"`
	Files       []OutboxFile                 `json:"files,omitempty"`
	CreatedAt   time.Time                    `json:"createdAt"`
}

// OutboxState keeps messages written while their host is disconnected, per host, across restarts, and sends them in order once the host connects.
type OutboxState struct {
	app *AppState
	// store maps a host ID to its waiting messages, oldest first.
	store *core.Persisted[map[string][]OutboxEntry]

	// flushing are the hosts whose messages are being sent, and again those to go over once more after that.
	flushing map[string]bool
	again    map[string]bool
	// later are the hosts with a flush that waits for its time.
	later map[string]bool
	// sendLimit is how long the daemon may take to answer a message, and retryDelay the wait before messages that got no answer go out again.
	sendLimit, retryDelay time.Duration
	// cancelled are entries the user withdrew while a flush that may still send them runs.
	mu        sync.Mutex
	cancelled map[string]bool
}

func newOutboxState(cx *core.Scope, s *AppState) *OutboxState {
	return &OutboxState{
		app:       s,
		store:     core.NewPersisted(cx, "kaji.outbox", map[string][]OutboxEntry{}, core.PersistOptions{}),
		flushing:  map[string]bool{},
		again:     map[string]bool{},
		later:     map[string]bool{},
		cancelled: map[string]bool{},
		sendLimit: 30 * time.Second, retryDelay: 5 * time.Second,
	}
}

// Entries returns the active host's waiting messages, oldest first (tracked).
func (o *OutboxState) Entries() []OutboxEntry {
	return o.EntriesOf(o.app.ActiveHostID.Get())
}

// EntriesOf returns host hostID's waiting messages, oldest first (tracked).
func (o *OutboxState) EntriesOf(hostID string) []OutboxEntry { return o.store.Get()[hostID] }

// ForComposer returns the waiting messages of the composer on screen: the selected session's, else the selected workspace's new sessions (tracked).
func (o *OutboxState) ForComposer() []OutboxEntry {
	sessionID := o.app.SelectedSessionID.Get()
	wsID := o.app.SelectedWorkspaceID.Get()
	var out []OutboxEntry
	for _, e := range o.Entries() {
		if sessionID != "" && e.SessionID == sessionID || sessionID == "" && e.SessionID == "" && e.WorkspaceID == wsID {
			out = append(out, e)
		}
	}
	return out
}

// hostEntries reads one host's waiting messages without tracking them.
func (o *OutboxState) hostEntries(hostID string) []OutboxEntry {
	return core.Untracked(o.app.Scope, o.store.Get)[hostID]
}

// waitingFor reports whether hostID's outbox holds a message to sessionID.
func (o *OutboxState) waitingFor(hostID, sessionID string) bool {
	for _, e := range o.hostEntries(hostID) {
		if e.SessionID == sessionID {
			return true
		}
	}
	return false
}

// update replaces one host's waiting messages.
func (o *OutboxState) update(hostID string, fn func([]OutboxEntry) []OutboxEntry) {
	_ = o.store.Update(func(prev map[string][]OutboxEntry) map[string][]OutboxEntry {
		next := make(map[string][]OutboxEntry, len(prev)+1)
		for k, v := range prev {
			next[k] = v
		}
		list := fn(slices.Clone(prev[hostID]))
		if len(list) == 0 {
			delete(next, hostID)
		} else {
			next[hostID] = list
		}
		return next
	})
}

// Enqueue adds a message to hostID's outbox and sends it right away when that host is connected.
func (o *OutboxState) Enqueue(hostID string, e OutboxEntry) {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = o.app.Scope.WallTime()
	}
	o.update(hostID, func(list []OutboxEntry) []OutboxEntry {
		for _, cur := range list {
			if cur.ID == e.ID {
				return list
			}
		}
		return append(list, e)
	})
	o.Flush(hostID)
}

// remove drops an entry from hostID's outbox; it reports the entry it removed.
func (o *OutboxState) remove(hostID, id string) (OutboxEntry, bool) {
	var removed OutboxEntry
	found := false
	o.update(hostID, func(list []OutboxEntry) []OutboxEntry {
		return slices.DeleteFunc(list, func(e OutboxEntry) bool {
			if e.ID == id {
				removed, found = e, true
				return true
			}
			return false
		})
	})
	return removed, found
}

// Cancel withdraws a waiting message of the active host and puts its text and attachments back into the composer it was written in, so nothing typed is lost; its shared files are deleted.
func (o *OutboxState) Cancel(id string) {
	host := o.app.ActiveHostID.GetUntracked()
	o.mu.Lock()
	o.cancelled[id] = true
	o.mu.Unlock()
	e, ok := o.remove(host, id)
	if !ok {
		return
	}
	removeOutboxFiles(e.Files)
	key := hostDraftKey(host, "session:"+e.SessionID)
	if e.SessionID == "" {
		key = hostDraftKey(host, "new:"+e.WorkspaceID)
	}
	if strings.TrimSpace(e.Text) != "" || len(e.Attachments) > 0 {
		o.app.Chat.RestoreDraft(key, e.Text, e.Attachments)
	}
}

func (o *OutboxState) wasCancelled(id string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cancelled[id]
}

// outboxSend is one waiting message with the directory its files upload into, read on the UI goroutine before a flush.
type outboxSend struct {
	entry OutboxEntry
	cwd   string
}

// Flush sends host's waiting messages in order when it is connected, whether the app shows it or reaches it in the background. A message that fails for good is taken out and put back into its composer; a dropped connection or an answer that does not come in time stops the flush, and the next connect or a later flush resumes it with the same IDs.
func (o *OutboxState) Flush(host string) {
	if o.flushing[host] {
		o.again[host] = true
		return
	}
	cl := o.app.hostClient(host)
	entries := o.hostEntries(host)
	if cl == nil || len(entries) == 0 {
		return
	}
	sends := make([]outboxSend, 0, len(entries))
	for _, e := range entries {
		sends = append(sends, outboxSend{entry: e, cwd: o.uploadCwd(host, e)})
	}
	o.flushing[host] = true
	delete(o.again, host)
	go func() {
		finished := o.drain(cl, host, sends)
		o.app.Scope.Post(func() {
			delete(o.flushing, host)
			switch {
			case !finished && cl.Connected():
				o.flushLater(cl, host)
			case o.again[host]:
				o.Flush(host)
			}
		})
	}()
}

// flushLater sends the rest of host's messages after a while, on a connection that is up but did not answer in time. Without that connection the next connect sends them.
func (o *OutboxState) flushLater(cl *client.Client, host string) {
	if o.later[host] {
		return
	}
	o.later[host] = true
	time.AfterFunc(o.retryDelay, func() {
		o.app.Scope.Post(func() {
			delete(o.later, host)
			if o.app.hostClient(host) == cl && cl.Connected() {
				o.Flush(host)
			}
		})
	})
}

// uploadCwd is the directory the files of host's entry e upload into: its session's, else its workspace's.
func (o *OutboxState) uploadCwd(host string, e OutboxEntry) string {
	sessions, workspaces := o.app.Sessions.GetUntracked(), o.app.Workspaces.GetUntracked()
	if host != o.app.ActiveHostID.GetUntracked() {
		h := o.app.RemoteSessions.GetUntracked()[host]
		sessions, workspaces = h.Sessions, h.Workspaces
	}
	if e.SessionID != "" {
		for _, a := range sessions {
			if a.ID == e.SessionID {
				return a.Cwd
			}
		}
		return ""
	}
	for _, w := range workspaces {
		if w.ID == e.WorkspaceID {
			return w.Cwd
		}
	}
	return ""
}

// drain sends sends one after another off the UI goroutine, and reports whether it came to the end of them.
func (o *OutboxState) drain(cl *client.Client, host string, sends []outboxSend) bool {
	for _, item := range sends {
		e := item.entry
		if o.wasCancelled(e.ID) {
			continue
		}
		if len(e.Files) > 0 {
			atts, err := uploadOutboxFiles(cl, item.cwd, e.Files)
			if outboxRetryable(err) {
				return false
			}
			if err != nil {
				o.app.Scope.Post(func() { o.failed(host, e, err) })
				continue
			}
			e.Attachments = append(append([]protocol.SessionAttachment(nil), e.Attachments...), atts...)
			uploaded := e
			o.app.Scope.Post(func() {
				// The files are in the workspace now: a resend after a dropped connection sends them as attachments instead of uploading them again.
				o.update(host, func(list []OutboxEntry) []OutboxEntry {
					for i := range list {
						if list[i].ID == uploaded.ID {
							list[i].Attachments, list[i].Files = uploaded.Attachments, nil
						}
					}
					return list
				})
				removeOutboxFiles(uploaded.Files)
			})
		}
		ag, err := sendOutboxEntry(cl, e, o.sendLimit)
		if outboxRetryable(err) {
			return false
		}
		o.app.Scope.Post(func() {
			if err != nil {
				o.failed(host, e, err)
				return
			}
			o.sent(host, e, ag)
		})
	}
	return true
}

// sendOutboxEntry delivers one waiting message under its own ID.
func sendOutboxEntry(cl *client.Client, e OutboxEntry, limit time.Duration) (protocol.SessionSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if e.SessionID != "" {
		return cl.SendMessage(ctx, protocol.SendSessionMessageRequest{
			SessionID:       e.SessionID,
			Text:            e.Text,
			Attachments:     e.Attachments,
			ClientMessageID: e.ID,
		})
	}
	req := protocol.CreateSessionRequest{
		WorkspaceID:    e.WorkspaceID,
		Prompt:         e.Text,
		Attachments:    e.Attachments,
		IdempotencyKey: e.ID,
	}
	if e.Config != nil {
		req.Config = *e.Config
	}
	return createSession(ctx, cl, req)
}

// createSession creates a session with its first prompt. Daemons drop the attachments of a creation without text, so attachments alone follow as the session's first message. Repeating it under the same key creates and sends nothing twice.
func createSession(ctx context.Context, cl *client.Client, req protocol.CreateSessionRequest) (protocol.SessionSnapshot, error) {
	attachments := req.Attachments
	if req.Prompt != "" || len(attachments) == 0 {
		return cl.CreateSession(ctx, req)
	}
	req.Attachments = nil
	ag, err := cl.CreateSession(ctx, req)
	if err != nil {
		return ag, err
	}
	return cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Attachments: attachments, ClientMessageID: req.IdempotencyKey})
}

// uploadOutboxFiles uploads waiting files into cwd's attachment folder, as the composer's attachments are.
func uploadOutboxFiles(cl *client.Client, cwd string, files []OutboxFile) ([]protocol.SessionAttachment, error) {
	if cwd == "" {
		return nil, errors.New("the session or workspace this message was for is gone")
	}
	out := make([]protocol.SessionAttachment, 0, len(files))
	for _, f := range files {
		data, err := os.ReadFile(f.Path)
		if err != nil {
			return nil, err
		}
		mimeType := f.MIME
		if mimeType == "" {
			mimeType = mime.TypeByExtension(filepath.Ext(f.Name))
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		rel := protocol.AttachmentUploadPath(f.Name)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		err = cl.UploadFile(ctx, cwd, rel, mimeType, data)
		cancel()
		if err != nil {
			return nil, err
		}
		out = append(out, attachmentFor(f.Name, mimeType, rel, data))
	}
	return out, nil
}

// outboxRetryable reports a failure after which the message may or may not have arrived, or never left: it stays in the outbox for the next connect, which resends it under the same ID.
func outboxRetryable(err error) bool {
	return err != nil && (errors.Is(err, client.ErrConnectionLost) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errNotConnected))
}

// sent removes a delivered message and shows its session; a new session opens when its new-session draft is still on screen.
func (o *OutboxState) sent(host string, e OutboxEntry, ag protocol.SessionSnapshot) {
	o.remove(host, e.ID)
	removeOutboxFiles(e.Files)
	if o.app.ActiveHostID.GetUntracked() != host {
		return
	}
	o.app.upsertSession(ag)
	if e.SessionID == "" && o.app.SelectedSessionID.GetUntracked() == "" && o.app.SelectedWorkspaceID.GetUntracked() == e.WorkspaceID {
		o.app.SelectSession(ag.ID)
	}
}

// failed takes out a message the daemon refused and puts it back into its composer.
func (o *OutboxState) failed(host string, e OutboxEntry, err error) {
	if _, ok := o.remove(host, e.ID); !ok {
		return
	}
	removeOutboxFiles(e.Files)
	o.app.NotifyError(locales.OutboxSendFailed(o.app.Scope, err.Error()))
	key := hostDraftKey(host, "session:"+e.SessionID)
	if e.SessionID == "" {
		key = hostDraftKey(host, "new:"+e.WorkspaceID)
	}
	if strings.TrimSpace(e.Text) != "" || len(e.Attachments) > 0 {
		o.app.Chat.RestoreDraft(key, e.Text, e.Attachments)
	}
}

// removeOutboxFiles deletes the app's copies of files that were sent or withdrawn, with the share folder that held them once it is empty.
func removeOutboxFiles(files []OutboxFile) {
	for _, f := range files {
		_ = os.Remove(f.Path)
		_ = os.Remove(filepath.Dir(f.Path))
	}
}

// Summary is a waiting message's one-line preview: its text, else its attachments' names.
func (e OutboxEntry) Summary() string {
	if t := strings.TrimSpace(e.Text); t != "" {
		return t
	}
	names := make([]string, 0, len(e.Attachments)+len(e.Files))
	for _, a := range e.Attachments {
		names = append(names, a.Name)
	}
	for _, f := range e.Files {
		names = append(names, f.Name)
	}
	return strings.Join(names, ", ")
}
