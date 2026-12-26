package state

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Picture is one picture the viewer can show: its bytes, or where they are.
type Picture struct {
	Name string
	Data []byte
	// Path is a file in the host's directory Cwd, which is the selected workspace's when empty.
	Path, Cwd string
	// URL is an address on the web, or a data: URL.
	URL string
	// SessionID and ID name what a tool returned (see ToolPictures).
	SessionID, ID string
	// Attachment is what a message or a composer carries the picture as, which can be drawn on.
	Attachment *protocol.SessionAttachment
}

// PictureShow is what the picture viewer shows: Pictures in their order, beginning at At.
type PictureShow struct {
	Pictures []Picture
	At       int
}

// IsPicture reports whether att is an image.
func IsPicture(att protocol.SessionAttachment) bool {
	return att.Type == "image" || strings.HasPrefix(strings.ToLower(att.MimeType), "image/")
}

// AttachedPicture is the picture att carries, or keeps in the directory cwd.
func AttachedPicture(att protocol.SessionAttachment, cwd string) Picture {
	p := Picture{Name: att.Name, Path: att.Path, Cwd: cwd, Attachment: &att}
	if p.Name == "" && p.Path != "" {
		p.Name = filepath.Base(p.Path)
	}
	if b, err := base64.StdEncoding.DecodeString(att.Data); err == nil {
		p.Data = b
	}
	return p
}

// LinkedPicture is the picture Markdown names by src, alt describing it, in the directory cwd. doc is the file the Markdown is in, or empty.
func LinkedPicture(src, alt, doc, cwd string) Picture {
	p := Picture{Name: alt, Cwd: cwd}
	p.URL, p.Path = chatview.ImageSource(src, cwd)
	if p.URL != "" {
		p.Name = cmp.Or(p.Name, PictureURLName(p.URL))
		return p
	}
	if doc != "" {
		p.Path = chatview.ClassifyDocumentLink(src, doc, cwd).Path
	}
	p.Name = cmp.Or(p.Name, path.Base(p.Path))
	return p
}

// PictureURLName is the file name an address on the web ends with, or empty.
func PictureURLName(address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	if name := path.Base(u.Path); name != "." && name != "/" {
		return name
	}
	return ""
}

// same reports whether p and q are the same picture.
func (p Picture) same(q Picture) bool {
	switch {
	case p.ID != "" || q.ID != "":
		return p.ID == q.ID && p.SessionID == q.SessionID
	case p.URL != "" || q.URL != "":
		return p.URL == q.URL
	case p.Path != "" || q.Path != "":
		return p.Path == q.Path
	}
	return slices.Equal(p.Data, q.Data)
}

// OpenPictures shows pictures in the viewer, beginning at at.
func (s *AppState) OpenPictures(pictures []Picture, at int) {
	if len(pictures) == 0 {
		return
	}
	s.PictureShow.Set(&PictureShow{Pictures: pictures, At: min(max(at, 0), len(pictures)-1)})
}

// OpenPictureAmong shows p in the viewer with the pictures it stands among, or alone when it is none of them.
func (s *AppState) OpenPictureAmong(p Picture, among []Picture) {
	at := slices.IndexFunc(among, p.same)
	if at < 0 {
		among, at = []Picture{p}, 0
	}
	s.OpenPictures(among, at)
}

// OpenConversationPicture shows p in the viewer with the other pictures of session sessionID.
func (s *AppState) OpenConversationPicture(sessionID string, p Picture) {
	s.OpenPictureAmong(p, s.conversationPictures(sessionID))
}

// conversationPictures are the pictures a session shows, in the order of its timeline: those of messages, of tools and of replies.
func (s *AppState) conversationPictures(sessionID string) []Picture {
	if sessionID == "" {
		return nil
	}
	cwd := s.PictureDirectory(sessionID)
	var out []Picture
	add := func(p Picture) {
		if !slices.ContainsFunc(out, p.same) {
			out = append(out, p)
		}
	}
	for _, row := range s.TimelineSignal(sessionID).GetUntracked() {
		for _, att := range row.Item.Attachments {
			if IsPicture(att) {
				add(AttachedPicture(att, cwd))
			}
		}
		for _, p := range ToolPictures(row) {
			add(p)
		}
		if row.Item.Type == protocol.TimelineAssistantMessage {
			for _, img := range chatview.Images(row.Item.Text) {
				if p := LinkedPicture(img.Src, img.Alt, "", cwd); p.URL != "" || p.Path != "" {
					add(p)
				}
			}
		}
	}
	return out
}

// PictureDirectory is the directory the files session sessionID names are in, or the selected workspace's without a session.
func (s *AppState) PictureDirectory(sessionID string) string {
	if a := s.sessionUntracked(sessionID); a != nil && a.Cwd != "" {
		return a.Cwd
	}
	return s.selectedWorkspaceCwdUntracked()
}

// OpenFolderPicture shows the open picture file rel, whose bytes are data, with the other pictures of its folder.
func (s *AppState) OpenFolderPicture(rel string, data []byte) {
	p := Picture{Name: path.Base(rel), Path: rel, Data: data, Cwd: s.PictureDirectory("")}
	cl := s.Client()
	if cl == nil {
		s.OpenPictures([]Picture{p}, 0)
		return
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Without the folder's list the picture opens alone.
		entries, _ := cl.ListFiles(ctx, p.Cwd, dir)
		var among []Picture
		for _, e := range entries {
			switch {
			case e.Path == rel:
				among = append(among, p)
			case !e.IsDir && e.Size <= protocol.MaxFileDownloadBytes && pictureFile(e.Name):
				among = append(among, Picture{Name: e.Name, Path: e.Path, Cwd: p.Cwd})
			}
		}
		s.Scope.Post(func() { s.OpenPictureAmong(p, among) })
	}()
}

// pictureFile reports whether a file of this name is a picture every platform shows.
func pictureFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// LoadPicture reads the bytes of p.
func (s *AppState) LoadPicture(ctx context.Context, p Picture) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	switch {
	case len(p.Data) > 0:
		return p.Data, nil
	case p.URL != "":
		return readPictureURL(ctx, p.URL)
	case p.ID != "":
		return s.ReadToolPicture(ctx, p, 0)
	case p.Path == "":
		return nil, errors.New("the picture has no source")
	}
	cl := s.WaitClient(5 * time.Second)
	if cl == nil {
		return nil, errNotConnected
	}
	// A task started from Home names its files by their full path.
	return cl.DownloadFile(ctx, p.Cwd, strings.TrimPrefix(p.Path, p.Cwd))
}

func readPictureURL(ctx context.Context, address string) ([]byte, error) {
	if head, data, ok := strings.Cut(address, ","); ok && len(head) >= 5 && strings.EqualFold(head[:5], "data:") {
		if !strings.HasSuffix(strings.ToLower(head), ";base64") {
			return nil, errors.New("the data: URL holds no picture")
		}
		return base64.StdEncoding.DecodeString(data)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, protocol.MaxFileDownloadBytes+1))
	if err == nil && len(data) > protocol.MaxFileDownloadBytes {
		err = fmt.Errorf("the picture is larger than %s", FormatBytes(protocol.MaxFileDownloadBytes))
	}
	return data, err
}
