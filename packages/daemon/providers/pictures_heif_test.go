//go:build !js

package providers

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// heicPhoto is the picture of phonePhoto as a HEIC file: written by macOS, or elsewhere a stand-in that a stand-in for the tool of libheif turns into the JPEG.
func heicPhoto(t *testing.T, w, h int) []byte {
	t.Helper()
	dir := t.TempDir()
	upright := filepath.Join(dir, "upright.jpg")
	if err := os.WriteFile(upright, phonePhoto(t, w, h), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		out := filepath.Join(dir, "photo.heic")
		if msg, err := exec.Command("/usr/bin/sips", "-s", "format", "heic", upright, "--out", out).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, msg)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no tool that is asked")
	}
	// heif-dec -q 90 in out
	tool := "#!/bin/sh\n[ \"$1 $2\" = \"-q 90\" ] && [ -s \"$3\" ] && cp '" + upright + "' \"$4\"\n"
	if err := os.WriteFile(filepath.Join(dir, "heif-dec"), []byte(tool), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic")
}

func TestHEICPhotosReachTheModel(t *testing.T) {
	cwd, temp := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", temp)
	if err := os.WriteFile(filepath.Join(cwd, "IMG_1.HEIC"), heicPhoto(t, 64, 48), 0o600); err != nil {
		t.Fatal(err)
	}
	// A system that does not know the type calls it a file.
	for _, mime := range []string{"image/heic", "application/octet-stream"} {
		photo := protocol.SessionAttachment{Type: "image", Name: "IMG_1.HEIC", Path: "IMG_1.HEIC", MimeType: mime}
		p, ok := openPicture(cwd, photo)
		if !ok || p.MimeType != "image/jpeg" || p.Path != "" {
			t.Fatalf("%s: got a %q at %q, %v", mime, p.MimeType, p.Path, ok)
		}
		checkUpright(t, mime, p.Data, 48, 64)

		blocks, _ := claudeContent(TurnRequest{Cwd: cwd, Prompt: "Look", Attachments: []protocol.SessionAttachment{photo}}).([]map[string]any)
		if len(blocks) != 2 || blocks[0]["type"] != "image" || !strings.Contains(blocks[1]["text"].(string), `path="IMG_1.HEIC"`) {
			t.Fatalf("%s: Claude gets %v", mime, blocks)
		}
		checkUpright(t, "claude", decode64(t, blocks[0]["source"].(map[string]any)["data"]), 48, 64)
	}
	if left, _ := filepath.Glob(filepath.Join(temp, "kaji-photo-*")); len(left) != 0 {
		t.Errorf("copies are left behind: %v", left)
	}
}
