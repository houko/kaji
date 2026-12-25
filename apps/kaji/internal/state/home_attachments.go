package state

import (
	"context"
	"maps"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (h *HomeState) HasUnassigned() bool {
	return h.Project() != nil && h.dispatches.Get().Drafts[homeKey(h.app.ActiveHostID.Get(), nil)] != ""
}

// CarryUnassigned appends only on explicit request when a destination already has text.
func (h *HomeState) CarryUnassigned() { h.carryUnassigned(true) }

func (h *HomeState) carryUnassigned(merge bool) {
	if !h.HasUnassigned() {
		return
	}
	host := h.app.ActiveHostID.GetUntracked()
	src, dst := homeKey(host, nil), homeKey(host, h.Project())
	b := h.dispatches.GetUntracked().copy()
	if b.Drafts[dst] != "" || len(b.Attachments[dst]) > 0 {
		if !merge {
			return
		}
		if b.Drafts[dst] != "" {
			b.Drafts[dst] += "\n"
		}
	}
	b.Drafts[dst] += b.Drafts[src]
	b.Selected[host] = h.Project().ID
	delete(b.Drafts, src)
	h.save(b)
}

func (h *HomeState) Attachments() []protocol.SessionAttachment {
	return h.dispatches.Get().Attachments[homeKey(h.app.ActiveHostID.Get(), h.Project())]
}

func (h *HomeState) Uploading() bool {
	return h.uploading.Get()[homeKey(h.app.ActiveHostID.Get(), h.Project())] > 0
}

func (h *HomeState) addAttachment(key string, att protocol.SessionAttachment) {
	b := h.dispatches.GetUntracked().copy()
	b.Attachments[key] = append(slices.Clone(b.Attachments[key]), att)
	h.save(b)
}

func (h *HomeState) RemoveAttachment(att protocol.SessionAttachment) {
	key := homeKey(h.app.ActiveHostID.Get(), h.Project())
	b := h.dispatches.GetUntracked().copy()
	b.Attachments[key] = slices.DeleteFunc(slices.Clone(b.Attachments[key]), func(a protocol.SessionAttachment) bool { return a == att })
	h.save(b)
}

func (h *HomeState) Paste(p core.PasteEvent) {
	for _, f := range p.Files {
		if len(f.Data) > 0 {
			h.upload(pastedFileName(f), f.MIME, slices.Clone(f.Data), "")
		}
	}
	h.DropFiles(p.URIs)
}

func (h *HomeState) DropFiles(uris []string) {
	for _, uri := range uris {
		if f, err := core.FileFromURL(uri); err == nil && f.Path != "" {
			h.AttachFile(f.Path)
		}
	}
}

// AttachFile sends the file at path with the task.
func (h *HomeState) AttachFile(path string) {
	if h.app.checkUploadSize(path) {
		h.upload(filepath.Base(path), mime.TypeByExtension(filepath.Ext(path)), nil, path)
	}
}

func (h *HomeState) upload(name, mimeType string, data []byte, local string) {
	p := h.Project()
	if p == nil {
		h.app.NotifyError(locales.HomeProject(h.app.Scope))
		return
	}
	if len(data) > FileUploadMaxBytes {
		h.app.NotifyError(locales.ComposerAttachmentTooLarge(h.app.Scope, name, formatMegabytes(FileUploadMaxBytes)))
		return
	}
	host := h.app.ActiveHostID.GetUntracked()
	key := homeKey(host, p)
	h.project.Set(p.ID)
	h.interaction++
	active := maps.Clone(h.uploading.GetUntracked())
	active[key]++
	h.uploading.Set(active)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	// Keep the original name for display, but never overwrite another draft's bytes.
	rel := protocol.AttachmentUploadPath(uuid.NewString() + "-" + filepath.Base(name))
	limit := locales.ComposerAttachmentTooLarge(h.app.Scope, name, formatMegabytes(FileUploadMaxBytes))
	go func() {
		var err error
		if local != "" {
			data, err = os.ReadFile(local)
		}
		if err == nil && len(data) <= FileUploadMaxBytes {
			err = h.app.callOnHost(host, 30*time.Second, func(ctx context.Context, cl *client.Client) error {
				return cl.UploadFile(ctx, p.Path, rel, mimeType, data)
			})
		}
		h.app.Scope.Post(func() {
			active := maps.Clone(h.uploading.GetUntracked())
			active[key]--
			h.uploading.Set(active)
			if err != nil {
				h.app.NotifyError(err.Error())
				return
			}
			if len(data) > FileUploadMaxBytes {
				h.app.NotifyError(limit)
				return
			}
			// A worktree or arena lane has a different working directory. Reference the host's project upload by its full path.
			att := attachmentFor(name, mimeType, filepath.Join(p.Path, rel), data)
			att.Data = ""
			h.addAttachment(key, att)
		})
	}()
}
