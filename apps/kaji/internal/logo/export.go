package logo

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/jackmordaunt/icns/v3"
	"github.com/nsgo-dev/nsgo/image/svg"
	goico "github.com/sergeymakinen/go-ico"
)

// androidDensities are the folders of a layer's bitmaps and the pixels its 108 units take there.
var androidDensities = []struct {
	name string
	side int
}{{"mdpi", 108}, {"hdpi", 162}, {"xhdpi", 216}, {"xxhdpi", 324}, {"xxxhdpi", 432}}

const adaptiveIcon = `<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@mipmap/ic_launcher_background" />
    <foreground android:drawable="@mipmap/ic_launcher_foreground" />
</adaptive-icon>
`

// macIcons are the pictures of an .icns. The 16 and 32 px entries at the normal scale are left out: macOS shows PNGs scrambled there and takes them from the ones for a sharp screen.
var macIcons = []icns.OsType{
	{ID: "ic11", Size: 32}, {ID: "ic12", Size: 64}, {ID: "ic07", Size: 128}, {ID: "ic08", Size: 256},
	{ID: "ic13", Size: 256}, {ID: "ic09", Size: 512}, {ID: "ic14", Size: 512}, {ID: "ic10", Size: 1024},
}

var (
	windowsSides = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	faviconSides = []int{16, 32, 48}
)

type pngBufferPool struct {
	pool sync.Pool
}

func (p *pngBufferPool) Get() *png.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		return v.(*png.EncoderBuffer)
	}
	return nil
}

func (p *pngBufferPool) Put(b *png.EncoderBuffer) {
	if b != nil {
		p.pool.Put(b)
	}
}

var sharedPNGEncoder = png.Encoder{BufferPool: &pngBufferPool{}}

// FileName is the name of the archive Export writes.
func (c Concept) FileName() string {
	var b strings.Builder
	b.Grow(len(c.Name) + len("-icons.zip"))
	needDash := false
	for _, r := range c.Name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if needDash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(r))
			needDash = false
		} else {
			needDash = true
		}
	}
	if b.Len() == 0 {
		return "logo-icons.zip"
	}
	b.WriteString("-icons.zip")
	return b.String()
}

type rasterVariant uint8

const (
	variantMaster rasterVariant = iota
	variantRounded
	variantMac
	variantAndroidBG
	variantAndroidFG
)

type rasterKey struct {
	variant rasterVariant
	side    int
}

type rasterJob struct {
	key   rasterKey
	src   []byte
	img   *image.RGBA
	nrgba *image.NRGBA
	err   error
}

type exportEntry struct {
	name   string
	data   []byte
	err    error
	encode func() ([]byte, error)
}

// Export returns a zip archive with the master drawing and the files of every format in Ready. c comes from Check.
func (c Concept) Export() ([]byte, error) {
	ready := c.Ready()
	if len(ready) == 0 {
		return nil, errors.New("no format can be exported")
	}

	master := c.Master()
	var sources [5][]byte
	sources[variantMaster] = master

	getSource := func(v rasterVariant) []byte {
		if sources[v] != nil {
			return sources[v]
		}
		switch v {
		case variantRounded:
			sources[v] = c.Rounded()
		case variantMac:
			sources[v] = c.Mac()
		case variantAndroidBG:
			sources[v] = c.AndroidBackground()
		case variantAndroidFG:
			sources[v] = c.AndroidForeground()
		}
		return sources[v]
	}

	jobIndex := make(map[rasterKey]int, 32)
	jobs := make([]rasterJob, 0, 28)
	needRaster := func(v rasterVariant, side int) int {
		k := rasterKey{variant: v, side: side}
		if idx, ok := jobIndex[k]; ok {
			return idx
		}
		idx := len(jobs)
		jobIndex[k] = idx
		jobs = append(jobs, rasterJob{key: k, src: getSource(v)})
		return idx
	}

	entries := make([]exportEntry, 0, 20)
	entries = append(entries, exportEntry{name: "logo.svg", data: master})

	for _, f := range ready {
		switch f {
		case MacOS:
			idxs := make([]int, len(macIcons))
			for i, kind := range macIcons {
				idxs[i] = needRaster(variantMac, int(kind.Size))
			}
			entries = append(entries, exportEntry{
				name: "macos/AppIcon.icns",
				encode: func() ([]byte, error) {
					icons := make([]*icns.Icon, len(macIcons))
					for i, kind := range macIcons {
						icons[i] = &icns.Icon{Type: kind, Image: jobs[idxs[i]].nrgba}
					}
					// Pre-encode individual ICNS icon PNGs in parallel; Icon.WriteTo caches encoded bytes for IconSet.WriteTo.
					errs := make([]error, len(icons))
					runParallel(len(icons), func(i int) {
						_, errs[i] = icons[i].WriteTo(io.Discard)
					})
					for _, err := range errs {
						if err != nil {
							return nil, err
						}
					}
					set := icns.IconSet{Icons: icons}
					var buf bytes.Buffer
					if _, err := set.WriteTo(&buf); err != nil {
						return nil, err
					}
					return buf.Bytes(), nil
				},
			})
		case IOS:
			idx := needRaster(variantMaster, Canvas)
			entries = append(entries, exportEntry{
				name: "ios/AppIcon-1024.png",
				encode: func() ([]byte, error) {
					return encodeOpaquePNG("ios/AppIcon-1024.png", jobs[idx].img)
				},
			})
		case Android:
			const res = "android/res/"
			entries = append(entries, exportEntry{
				name: res + "mipmap-anydpi-v26/ic_launcher.xml",
				data: []byte(adaptiveIcon),
			})
			for _, d := range androidDensities {
				bgIdx := needRaster(variantAndroidBG, d.side)
				fgIdx := needRaster(variantAndroidFG, d.side)
				entries = append(entries,
					exportEntry{
						name: res + "mipmap-" + d.name + "/ic_launcher_background.png",
						encode: func() ([]byte, error) {
							return encodePNG(jobs[bgIdx].img)
						},
					},
					exportEntry{
						name: res + "mipmap-" + d.name + "/ic_launcher_foreground.png",
						encode: func() ([]byte, error) {
							return encodePNG(jobs[fgIdx].nrgba)
						},
					},
				)
			}
		case Windows:
			idxs := make([]int, len(windowsSides))
			for i, side := range windowsSides {
				idxs[i] = needRaster(variantRounded, side)
			}
			entries = append(entries, exportEntry{
				name: "windows/app.ico",
				encode: func() ([]byte, error) {
					return encodeICO(jobs, idxs)
				},
			})
		case Web:
			idxs := make([]int, len(faviconSides))
			for i, side := range faviconSides {
				idxs[i] = needRaster(variantRounded, side)
			}
			rounded := getSource(variantRounded)
			touchIdx := needRaster(variantMaster, 180)
			entries = append(entries,
				exportEntry{
					name: "web/favicon.ico",
					encode: func() ([]byte, error) {
						return encodeICO(jobs, idxs)
					},
				},
				exportEntry{
					name: "web/favicon.svg",
					data: rounded,
				},
				exportEntry{
					name: "web/apple-touch-icon.png",
					encode: func() ([]byte, error) {
						return encodeOpaquePNG("web/apple-touch-icon.png", jobs[touchIdx].img)
					},
				},
			)
		}
	}

	// Phase 1: rasterize all unique (variant, side) images concurrently.
	// Transparent variants encoded as PNG/ICNS are unpremultiplied in-place to *image.NRGBA so image/png uses its zero-alloc fast path.
	runParallel(len(jobs), func(i int) {
		img, err := svg.Rasterize(jobs[i].src, jobs[i].key.side, jobs[i].key.side)
		jobs[i].img = img
		jobs[i].err = err
		if err == nil && (jobs[i].key.variant == variantMac || jobs[i].key.variant == variantAndroidFG) {
			jobs[i].nrgba = rgbaToNRGBAInPlace(img)
		}
	})
	for i := range jobs {
		if jobs[i].err != nil {
			return nil, jobs[i].err
		}
	}

	// Phase 2: encode PNG/ICO/ICNS payloads concurrently.
	runParallel(len(entries), func(i int) {
		if entries[i].encode != nil {
			entries[i].data, entries[i].err = entries[i].encode()
		}
	})
	for i := range entries {
		if entries[i].err != nil {
			return nil, entries[i].err
		}
	}

	// Phase 3: write entries sequentially in deterministic order.
	var totalBytes int
	for i := range entries {
		totalBytes += len(entries[i].data)
	}
	var buf bytes.Buffer
	buf.Grow(totalBytes + len(entries)*128)
	zw := zip.NewWriter(&buf)
	now := time.Now()
	for i := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: entries[i].name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(entries[i].data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func runParallel(n int, fn func(int)) {
	if n <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	workers := min(n, runtime.GOMAXPROCS(0))
	if workers <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers - 1)
	worker := func() {
		for {
			i := int(next.Add(1) - 1)
			if i >= n {
				return
			}
			fn(i)
		}
	}
	for range workers - 1 {
		go func() {
			defer wg.Done()
			worker()
		}()
	}
	worker()
	wg.Wait()
}

// rgbaToNRGBAInPlace unpremultiplies m's pixels in place, matching color.NRGBAModel.Convert exactly,
// so image/png uses its direct *image.NRGBA fast path instead of per-pixel At() boxing.
func rgbaToNRGBAInPlace(m *image.RGBA) *image.NRGBA {
	pix := m.Pix
	for i := 0; i < len(pix); i += 4 {
		a := pix[i+3]
		if a == 0xff {
			continue
		}
		if a == 0 {
			pix[i] = 0
			pix[i+1] = 0
			pix[i+2] = 0
			continue
		}
		au := uint32(a)
		pix[i] = uint8(((uint32(pix[i]) * 0xffff) / au) >> 8)
		pix[i+1] = uint8(((uint32(pix[i+1]) * 0xffff) / au) >> 8)
		pix[i+2] = uint8(((uint32(pix[i+2]) * 0xffff) / au) >> 8)
	}
	return &image.NRGBA{Pix: pix, Stride: m.Stride, Rect: m.Rect}
}

func encodePNG(m image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := sharedPNGEncoder.Encode(&buf, m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeOpaquePNG(name string, m *image.RGBA) ([]byte, error) {
	if !m.Opaque() {
		return nil, fmt.Errorf("%s is transparent", name)
	}
	return encodePNG(m)
}

func encodeICO(jobs []rasterJob, idxs []int) ([]byte, error) {
	images := make([]image.Image, len(idxs))
	for i, idx := range idxs {
		images[i] = jobs[idx].img
	}
	var buf bytes.Buffer
	if err := goico.EncodeAll(&buf, images); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Find returns the index of the concept with that name, or 0.
func Find(concepts []Concept, name string) int {
	return max(0, slices.IndexFunc(concepts, func(c Concept) bool { return c.Name == name }))
}
