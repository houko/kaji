//go:build !js

package providers

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func testScreenshot(t *testing.T, w, h int) []byte {
	t.Helper()
	data, err := demoScreenshot(image.Pt(w, h))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Every agent wraps the pictures of a tool's result in blocks of its own.
func TestPictureStoreKeepsWhatToolsReturn(t *testing.T) {
	data := testScreenshot(t, 300, 200)
	encoded := base64.StdEncoding.EncodeToString(data)
	file := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	mcp := map[string]any{"type": "image", "mimeType": "image/png", "data": encoded}
	text := map[string]any{"type": "text", "text": "done"}
	keep := func(content any) func(PictureStore) []protocol.ToolPicture {
		return func(s PictureStore) []protocol.ToolPicture { return s.keep(content) }
	}
	codex := func(item map[string]any) func(PictureStore) []protocol.ToolPicture {
		return func(s PictureStore) []protocol.ToolPicture { return s.keepCodex(item) }
	}
	for name, c := range map[string]struct {
		keep func(PictureStore) []protocol.ToolPicture
		want int
	}{
		"claude":           {keep([]any{text, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": encoded}}}), 1},
		"mcp":              {keep([]any{mcp, text}), 1},
		"the same twice":   {keep([]any{mcp, mcp}), 1},
		"mcp resource":     {keep([]any{map[string]any{"type": "resource", "resource": map[string]any{"mimeType": "image/png", "blob": encoded}}}), 1},
		"pi":               {keep(map[string]any{"content": []any{text, mcp}}), 1},
		"acp":              {keep([]any{map[string]any{"type": "content", "content": mcp}}), 1},
		"codex mcp":        {codex(map[string]any{"type": "mcpToolCall", "result": map[string]any{"content": []any{mcp}}}), 1},
		"codex view":       {codex(map[string]any{"type": "imageView", "path": file}), 1},
		"codex generation": {codex(map[string]any{"type": "imageGeneration", "result": encoded}), 1},
		"codex saved":      {codex(map[string]any{"type": "imageGeneration", "fileId": "f1", "savedPath": file}), 1},
		"codex command":    {codex(map[string]any{"type": "commandExecution"}), 0},
		"text":             {keep("done"), 0},
		"not a picture":    {keep([]any{map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString([]byte("hello"))}}), 0},
	} {
		t.Run(name, func(t *testing.T) {
			store := PictureStore(filepath.Join(t.TempDir(), "s1"))
			got := c.keep(store)
			if len(got) != c.want {
				t.Fatalf("kept %+v, want %d", got, c.want)
			}
			if c.want == 0 {
				return
			}
			if got[0].Width != 300 || got[0].Height != 200 {
				t.Errorf("size %+v", got[0])
			}
			if back, err := store.Read(got[0].ID, 0); err != nil || !bytes.Equal(back, data) {
				t.Errorf("read %d bytes, %v", len(back), err)
			}
			if len(c.keep("")) != 0 {
				t.Error("a store without a folder kept a picture")
			}
		})
	}
}

func TestPictureStoreReadsThumbnailsAndNothingElse(t *testing.T) {
	root := t.TempDir()
	store := PictureStore(filepath.Join(root, "s1"))
	p, err := store.add(testScreenshot(t, 1200, 600))
	if err != nil {
		t.Fatal(err)
	}
	small, err := store.Read(p.ID, 300)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(small)); err != nil || cfg.Width != 300 || cfg.Height != 150 {
		t.Fatalf("thumbnail %+v, %v", cfg, err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.png"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "..", "../secret.png", `..\secret.png`, "/etc/passwd", "gone.png"} {
		if _, err := store.Read(id, 0); !errors.Is(err, ErrNoPicture) {
			t.Errorf("read %q: %v", id, err)
		}
	}

	other := PictureStore(filepath.Join(root, "s2"))
	if err := store.CopyTo(other); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(string(store)); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Read(p.ID, 0); err != nil {
		t.Errorf("the copy went with the original: %v", err)
	}
}

func TestPictureStoreMakesRoomWithTheOldest(t *testing.T) {
	store := PictureStore(t.TempDir())
	var ids []string
	for i := range 3 {
		p, err := store.add(testScreenshot(t, 100+i, 100))
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-10) * time.Minute)
		if err := os.Chtimes(filepath.Join(string(store), p.ID), at, at); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	last, err := store.Read(ids[2], 0)
	if err != nil {
		t.Fatal(err)
	}
	store.makeRoom(0, int64(len(last)))
	for i, id := range ids {
		if _, err := store.Read(id, 0); (err == nil) != (i == 2) {
			t.Errorf("picture %d: %v", i, err)
		}
	}
}
