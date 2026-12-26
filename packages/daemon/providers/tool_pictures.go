//go:build !js

package providers

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kovidgoyal/imaging"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// toolPicturesPerCall is how many pictures of one tool call are kept.
	toolPicturesPerCall = 16
	// toolPicturesMaxBytes is what the pictures of a session weigh together; the oldest make room for new ones.
	toolPicturesMaxBytes = 256 << 20
	// toolPictureQuality is the JPEG quality of a thumbnail.
	toolPictureQuality = 80
)

// PictureStore is the folder of the pictures that tools returned in a session, each named by its content. An empty one keeps none.
type PictureStore string

// ErrNoPicture means that the store does not have a picture, such as one that made room for newer ones.
var ErrNoPicture = errors.New("the host no longer has this picture")

// keep stores the pictures in the content of a tool's result and says how a conversation names them. It knows the blocks of Anthropic, of MCP, which Codex and Pi pass on, and of ACP.
func (s PictureStore) keep(content any) []protocol.ToolPicture {
	if s == "" {
		return nil
	}
	var out []protocol.ToolPicture
	for _, data := range resultPictures(content, nil, 0) {
		if len(out) == toolPicturesPerCall {
			break
		}
		if p, err := s.add(data); err == nil && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// keepCodex stores the pictures of a finished Codex item: what a tool returned, the file it looked at, or the picture it made.
func (s PictureStore) keepCodex(item map[string]any) []protocol.ToolPicture {
	if s == "" {
		return nil
	}
	file := ""
	switch strings.ToLower(firstString(item, "type")) {
	case "mcptoolcall", "mcp_tool_call":
		result, _ := item["result"].(map[string]any)
		return s.keep(result["content"])
	case "imageview", "image_view":
		file = firstString(item, "path")
	case "imagegeneration", "image_generation":
		if data, err := base64.StdEncoding.DecodeString(firstString(item, "result")); err == nil && len(data) > 0 {
			if p, err := s.add(data); err == nil {
				return []protocol.ToolPicture{p}
			}
		}
		file = firstString(item, "savedPath", "saved_path")
	}
	if !filepath.IsAbs(file) {
		return nil
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() || info.Size() > protocol.MaxFileDownloadBytes {
		return nil
	}
	data, err := store.ReadFile(file)
	if err != nil {
		return nil
	}
	p, err := s.add(data)
	if err != nil {
		return nil
	}
	return []protocol.ToolPicture{p}
}

// resultPictures appends the bytes of the pictures in v to out.
func resultPictures(v any, out [][]byte, depth int) [][]byte {
	if depth > 4 {
		return out
	}
	switch v := v.(type) {
	case []any:
		for _, item := range v {
			out = resultPictures(item, out, depth+1)
		}
	case map[string]any:
		typ, _ := v["type"].(string)
		encoded := ""
		switch typ {
		case "image":
			if source, _ := v["source"].(map[string]any); source != nil {
				encoded = firstString(source, "data")
			} else {
				encoded = firstString(v, "data")
			}
		case "resource":
			if r, _ := v["resource"].(map[string]any); r != nil && strings.HasPrefix(firstString(r, "mimeType"), "image/") {
				encoded = firstString(r, "blob")
			}
		case "", "content":
			return resultPictures(v["content"], out, depth+1)
		}
		if encoded == "" || base64.StdEncoding.DecodedLen(len(encoded)) > protocol.MaxFileDownloadBytes {
			return out
		}
		if data, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			out = append(out, data)
		}
	}
	return out
}

// add stores a picture. One in a format that not every app shows is written again.
func (s PictureStore) add(data []byte) (protocol.ToolPicture, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !slices.Contains([]string{"png", "jpeg", "gif", "webp"}, format) {
		p, err := readyPicture(data)
		if err != nil {
			return protocol.ToolPicture{}, err
		}
		if p.Data != nil {
			data = p.Data
		}
		if cfg, format, err = image.DecodeConfig(bytes.NewReader(data)); err != nil {
			return protocol.ToolPicture{}, err
		}
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > pictureMaxPixels/cfg.Height {
		return protocol.ToolPicture{}, errors.New("the picture is too large to open")
	}
	sum := sha256.Sum256(data)
	p := protocol.ToolPicture{ID: hex.EncodeToString(sum[:16]) + "." + format, Width: cfg.Width, Height: cfg.Height}
	file := filepath.Join(string(s), p.ID)
	if _, err := os.Stat(file); err == nil {
		now := time.Now()
		_ = os.Chtimes(file, now, now)
		return p, nil
	}
	if err := os.MkdirAll(string(s), 0o700); err != nil {
		return protocol.ToolPicture{}, err
	}
	s.makeRoom(int64(len(data)), toolPicturesMaxBytes)
	tmp, err := os.CreateTemp(string(s), "new-*")
	if err != nil {
		return protocol.ToolPicture{}, err
	}
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return protocol.ToolPicture{}, err
	}
	return p, nil
}

// makeRoom removes the oldest pictures until size more bytes fit into limit.
func (s PictureStore) makeRoom(size, limit int64) {
	entries, _ := os.ReadDir(string(s))
	infos := make([]fs.FileInfo, 0, len(entries))
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			infos = append(infos, info)
			size += info.Size()
		}
	}
	if size <= limit {
		return
	}
	slices.SortFunc(infos, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, info := range infos {
		if size <= limit {
			return
		}
		if os.Remove(filepath.Join(string(s), info.Name())) == nil {
			size -= info.Size()
		}
	}
}

// Read gives the picture id, made smaller when maxSide is not 0 and one of its sides is longer.
func (s PictureStore) Read(id string, maxSide int) ([]byte, error) {
	if s == "" || id == "" || strings.ContainsAny(id, `/\:`) || !filepath.IsLocal(id) {
		return nil, ErrNoPicture
	}
	data, err := store.ReadFile(filepath.Join(string(s), id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoPicture
	}
	if err != nil || maxSide <= 0 {
		return data, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if max(cfg.Width, cfg.Height) <= maxSide {
		return data, nil
	}
	img, err := imaging.Decode(bytes.NewReader(data), imaging.Backends(imaging.GO_IMAGE))
	if err != nil {
		return nil, err
	}
	img = orientAndFitImage(img, 1, maxSide, false)
	var out bytes.Buffer
	// Only JPEG has no see-through parts to keep.
	if format == "jpeg" {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: toolPictureQuality})
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil {
		return nil, err
	}
	if out.Len() >= len(data) {
		return data, nil
	}
	return out.Bytes(), nil
}

// CopyTo gives the pictures to another session, such as a fork. They share the bytes where the file system can.
func (s PictureStore) CopyTo(other PictureStore) error {
	if s == "" || other == "" {
		return nil
	}
	entries, err := os.ReadDir(string(s))
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(entries) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(string(other), 0o700); err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "new-") {
			continue
		}
		from, to := filepath.Join(string(s), e.Name()), filepath.Join(string(other), e.Name())
		if os.Link(from, to) == nil {
			continue
		}
		data, readErr := store.ReadFile(from)
		if readErr == nil {
			readErr = os.WriteFile(to, data, 0o600)
		}
		err = errors.Join(err, readErr)
	}
	return err
}
