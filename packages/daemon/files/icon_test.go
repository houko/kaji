//go:build !js

package files

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	goico "github.com/sergeymakinen/go-ico"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func writeIconTree(t *testing.T, root string, files map[string][]byte) {
	t.Helper()
	for rel, data := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: 0x20, G: 0x80, B: 0xe0, A: 0xff})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const svgIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect width="16" height="16" fill="#f60"/></svg>`

func TestFindIconRanksIconFiles(t *testing.T) {
	svg := []byte(svgIcon)
	for _, tc := range []struct {
		name  string
		files map[string][]byte
		want  string
	}{
		{"none", map[string][]byte{"README.md": []byte("hi"), "src/main.go": []byte("package main")}, ""},
		{"a square icon beats a logo", map[string][]byte{"logo.svg": svg, "public/apple-touch-icon.png": svg}, "public/apple-touch-icon.png"},
		{"a favicon svg beats a png favicon", map[string][]byte{"public/favicon.png": svg, "public/favicon.svg": svg}, "public/favicon.svg"},
		{"the shallower of one rank wins", map[string][]byte{"apps/web/public/favicon.svg": svg, "static/favicon.svg": svg}, "static/favicon.svg"},
		{"names match in any case", map[string][]byte{"apps/kaji/assets/Icon.png": svg}, "apps/kaji/assets/Icon.png"},
		{"a monorepo app's favicon is found", map[string][]byte{"apps/site/public/favicon.svg": svg, "README.md": []byte("hi")}, "apps/site/public/favicon.svg"},
		{"too deep is not looked at", map[string][]byte{"a/b/c/d/favicon.svg": svg}, ""},
		{"dependencies, fixtures and hidden folders are skipped", map[string][]byte{
			"node_modules/pkg/icon.svg": svg, "testdata/icon.svg": svg, ".github/icon.svg": svg, "dist/favicon.svg": svg, "kits/html-sample/public/icon.svg": svg, "project-templates/web/icon.svg": svg,
		}, ""},
		{"the project's own .idea icon wins", map[string][]byte{".idea/icon.png": svg, "icon.svg": svg}, ".idea/icon.png"},
		{"an ico favicon is found", map[string][]byte{"app/favicon.ico": svg}, "app/favicon.ico"},
		{"an ico favicon comes after any other icon", map[string][]byte{"app/favicon.ico": svg, "public/logo.png": svg}, "public/logo.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeIconTree(t, root, tc.files)
			got, ok, err := FindIcon(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("FindIcon = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}
}

func TestFindIconSkipsGitIgnoredPathsButNotTheIdeaIcon(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	writeIconTree(t, root, map[string][]byte{
		".gitignore":         []byte("generated/\n"),
		"generated/icon.svg": []byte(svgIcon),
		"public/logo.svg":    []byte(svgIcon),
	})
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	got, _, err := FindIcon(context.Background(), root)
	if err != nil || got != "public/logo.svg" {
		t.Fatalf("FindIcon = %q, %v; want the logo, not the ignored icon", got, err)
	}
	writeIconTree(t, root, map[string][]byte{".gitignore": []byte("generated/\n.idea/\n"), ".idea/icon.svg": []byte(svgIcon)})
	if got, _, _ := FindIcon(context.Background(), root); got != ".idea/icon.svg" {
		t.Fatalf("FindIcon = %q; want the ignored .idea icon the project names for itself", got)
	}
}

func TestProjectIconReadsTheIconTheAppDraws(t *testing.T) {
	t.Run("an svg as it is", func(t *testing.T) {
		root := t.TempDir()
		writeIconTree(t, root, map[string][]byte{"public/favicon.svg": []byte(svgIcon)})
		got, err := ProjectIcon(context.Background(), root)
		if err != nil || got.MimeType != protocol.ProjectIconSVG || string(got.Data) != svgIcon || got.Path != "public/favicon.svg" {
			t.Fatalf("ProjectIcon = %+v, %v", got, err)
		}
	})
	t.Run("a big png scaled down keeping its aspect", func(t *testing.T) {
		root := t.TempDir()
		writeIconTree(t, root, map[string][]byte{"assets/icon.png": pngOf(t, 512, 256)})
		got, err := ProjectIcon(context.Background(), root)
		if err != nil || got.MimeType != protocol.ProjectIconPNG {
			t.Fatalf("ProjectIcon = %+v, %v", got, err)
		}
		img, err := png.Decode(bytes.NewReader(got.Data))
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != IconSide || b.Dy() != IconSide/2 {
			t.Fatalf("scaled to %v, want %dx%d", b, IconSide, IconSide/2)
		}
	})
	t.Run("a small png keeps its size", func(t *testing.T) {
		root := t.TempDir()
		writeIconTree(t, root, map[string][]byte{"favicon.png": pngOf(t, 32, 32)})
		got, _ := ProjectIcon(context.Background(), root)
		img, err := png.Decode(bytes.NewReader(got.Data))
		if err != nil || img.Bounds().Dx() != 32 {
			t.Fatalf("got %v, %v", img, err)
		}
	})
	t.Run("an ico's largest icon as a png", func(t *testing.T) {
		var ico bytes.Buffer
		small, _ := png.Decode(bytes.NewReader(pngOf(t, 16, 16)))
		large, _ := png.Decode(bytes.NewReader(pngOf(t, 48, 48)))
		if err := goico.EncodeAll(&ico, []image.Image{small, large}); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		writeIconTree(t, root, map[string][]byte{"app/favicon.ico": ico.Bytes()})
		got, err := ProjectIcon(context.Background(), root)
		if err != nil || got.MimeType != protocol.ProjectIconPNG {
			t.Fatalf("ProjectIcon = %+v, %v", got, err)
		}
		img, err := png.Decode(bytes.NewReader(got.Data))
		if err != nil || img.Bounds().Dx() != 48 {
			t.Fatalf("decoded %v, %v; want the 48 px icon", img, err)
		}
	})
	t.Run("an icon that does not decode is no icon", func(t *testing.T) {
		root := t.TempDir()
		writeIconTree(t, root, map[string][]byte{"icon.png": []byte("not a png")})
		got, err := ProjectIcon(context.Background(), root)
		if err != nil || got.MimeType != "" || len(got.Data) != 0 {
			t.Fatalf("ProjectIcon = %+v, %v", got, err)
		}
	})
	t.Run("none", func(t *testing.T) {
		got, err := ProjectIcon(context.Background(), t.TempDir())
		if err != nil || got.Path != "" {
			t.Fatalf("ProjectIcon = %+v, %v", got, err)
		}
	})
}
