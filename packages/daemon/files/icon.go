//go:build !js

package files

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	// Formats a project's raster icon may come in, for image.Decode.
	_ "image/gif"
	_ "image/jpeg"

	_ "github.com/sergeymakinen/go-ico"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// iconMaxDepth is how deep under the project's folder an icon is looked for: deep enough for a monorepo's apps/<app>/public/favicon.svg.
	iconMaxDepth = 4
	// iconMaxBytes skips files too big to be an icon.
	iconMaxBytes = 1 << 20
	// IconSide is the longest side, in pixels, of the PNG a raster icon is scaled to: sharp at the sidebar's size on a 3x screen, and small on the wire.
	IconSide = 64
)

// iconPinned are the icons a project names for itself, JetBrains' project icon convention, which win over any file found by name; .idea is often Git-ignored, so the walk would not see them.
var iconPinned = []string{".idea/icon.svg", ".idea/icon.png"}

// iconTiers ranks the file names a project's icon goes by, best first: square app icons and favicons drawn for small sizes, then plain PNG favicons, then logos, which are often wide wordmarks, and last an ICO favicon, often a project's only icon (Next.js's app/favicon.ico).
var iconTiers = map[string]int{
	"icon.svg": 0, "favicon.svg": 0,
	"apple-touch-icon.png": 1, "icon.png": 1, "appicon.png": 1,
	"favicon.png": 2,
	"logo.svg":    3, "logo.png": 3,
	"favicon.ico": 4,
}

// iconSkippedDirWords mark folders whose images are not the project's own: test data, fixtures, and sample or template projects (examples, html-sample, project-templates).
var iconSkippedDirWords = []string{"testdata", "fixture", "sample", "example", "template"}

func iconSkippedDir(name string) bool {
	name = strings.ToLower(name)
	if strings.HasPrefix(name, ".") {
		return true
	}
	for _, w := range iconSkippedDirWords {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

// FindIcon looks for the icon of the project in root: one it names in .idea, else the best-ranked icon file name (iconTiers) no deeper than iconMaxDepth, the shallower one on a tie. It skips Git-ignored paths, build output, dependency trees and hidden folders. The path is slash-separated and relative to root; ok is false when the project has none.
func FindIcon(ctx context.Context, root string) (rel string, ok bool, err error) {
	for _, p := range iconPinned {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err == nil && info.Mode().IsRegular() && info.Size() <= iconMaxBytes {
			return p, true, nil
		}
	}
	type found struct {
		rel         string
		tier, depth int
	}
	var all []found
	_, err = walkWorkspace(ctx, root, func(rel string, d os.DirEntry) error {
		depth := strings.Count(rel, "/") + 1
		if d.IsDir() {
			if depth >= iconMaxDepth || iconSkippedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		tier, named := iconTiers[strings.ToLower(d.Name())]
		if !named || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > iconMaxBytes {
			return nil
		}
		all = append(all, found{rel: rel, tier: tier, depth: depth})
		return nil
	})
	if err != nil {
		return "", false, err
	}
	if len(all) == 0 {
		return "", false, nil
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		return a.rel < b.rel
	})
	return all[0].rel, true, nil
}

// ProjectIcon finds the icon of the project in root (FindIcon) and reads it the way the app draws it: an SVG as it is, any other image (an ICO's largest icon) scaled to fit IconSide pixels and encoded as PNG. A project without an icon, or whose icon does not decode, answers an empty response.
func ProjectIcon(ctx context.Context, root string) (protocol.ProjectIconResponse, error) {
	rel, ok, err := FindIcon(ctx, root)
	if err != nil || !ok {
		return protocol.ProjectIconResponse{}, err
	}
	data, err := store.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return protocol.ProjectIconResponse{}, err
	}
	if strings.EqualFold(path.Ext(rel), ".svg") {
		return protocol.ProjectIconResponse{Path: rel, MimeType: protocol.ProjectIconSVG, Data: data}, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return protocol.ProjectIconResponse{}, nil
	}
	var out bytes.Buffer
	if err := png.Encode(&out, fitIcon(img)); err != nil {
		return protocol.ProjectIconResponse{}, err
	}
	return protocol.ProjectIconResponse{Path: rel, MimeType: protocol.ProjectIconPNG, Data: out.Bytes()}, nil
}

// fitIcon scales img down, keeping its aspect, so its longest side is at most IconSide pixels; a smaller image keeps its size.
func fitIcon(img image.Image) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= IconSide && h <= IconSide {
		return img
	}
	if w >= h {
		w, h = IconSide, max(1, h*IconSide/w)
	} else {
		w, h = max(1, w*IconSide/h), IconSide
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}
