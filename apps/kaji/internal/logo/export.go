package logo

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"slices"
	"strings"
	"sync"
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
	macUniqueSizes = []uint{32, 64, 128, 256, 512, 1024}
	windowsSizes   = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	webFaviconSize = []int{16, 32, 48}
)

type pngBufPool struct {
	pool sync.Pool
}

func (p *pngBufPool) Get() *png.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		return v.(*png.EncoderBuffer)
	}
	return nil
}

func (p *pngBufPool) Put(b *png.EncoderBuffer) {
	p.pool.Put(b)
}

var sharedPNGBufPool pngBufPool

func encodePNG(m image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{BufferPool: &sharedPNGBufPool}
	if err := enc.Encode(&buf, m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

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

type exportEntry struct {
	name   string
	data   []byte
	method uint16
}

// Export returns a zip archive with the master drawing and the files of every format in Ready. c comes from Check.
func (c Concept) Export() ([]byte, error) {
	ready := c.Ready()
	if len(ready) == 0 {
		return nil, errors.New("no format can be exported")
	}
	var wantMac, wantIOS, wantAndroid, wantWindows, wantWeb bool
	for _, f := range ready {
		switch f {
		case MacOS:
			wantMac = true
		case IOS:
			wantIOS = true
		case Android:
			wantAndroid = true
		case Windows:
			wantWindows = true
		case Web:
			wantWeb = true
		}
	}

	masterDoc := c.Master()
	var macDoc, androidBGDoc, androidFGDoc, roundedDoc []byte
	if wantMac {
		macDoc = c.Mac()
	}
	if wantAndroid {
		androidBGDoc = c.AndroidBackground()
		androidFGDoc = c.AndroidForeground()
	}
	if wantWindows || wantWeb {
		roundedDoc = c.Rounded()
	}

	var items []*exportWork
	addWork := func(fn func() error) *exportWork {
		it := &exportWork{run: fn}
		items = append(items, it)
		return it
	}

	var (
		macPNGs   [6][]byte
		iosPNG    []byte
		androidBG [5][]byte
		androidFG [5][]byte
		webTouch  []byte
	)

	if wantMac {
		for idx, sz := range macUniqueSizes {
			i, side := idx, int(sz)
			addWork(func() error {
				m, err := svg.Rasterize(macDoc, side, side)
				if err != nil {
					return err
				}
				macPNGs[i], err = encodePNG(m)
				return err
			})
		}
	}

	if wantIOS {
		addWork(func() error {
			m, err := svg.Rasterize(masterDoc, Canvas, Canvas)
			if err != nil {
				return err
			}
			if !m.Opaque() {
				return fmt.Errorf("%s is transparent", "ios/AppIcon-1024.png")
			}
			iosPNG, err = encodePNG(m)
			return err
		})
	}

	if wantAndroid {
		for idx, d := range androidDensities {
			i, side := idx, d.side
			addWork(func() error {
				m, err := svg.Rasterize(androidBGDoc, side, side)
				if err != nil {
					return err
				}
				androidBG[i], err = encodePNG(m)
				return err
			})
			addWork(func() error {
				m, err := svg.Rasterize(androidFGDoc, side, side)
				if err != nil {
					return err
				}
				androidFG[i], err = encodePNG(m)
				return err
			})
		}
	}

	// Deduplicate Rounded rasterizations shared by Windows (16..256) and Web (16, 32, 48).
	var roundedSizes []int
	if wantWindows {
		roundedSizes = windowsSizes
	} else if wantWeb {
		roundedSizes = webFaviconSize
	}
	roundedImgs := make([]*image.RGBA, len(roundedSizes))
	for idx, sz := range roundedSizes {
		i, side := idx, sz
		addWork(func() error {
			m, err := svg.Rasterize(roundedDoc, side, side)
			if err != nil {
				return err
			}
			roundedImgs[i] = m
			return nil
		})
	}

	if wantWeb {
		addWork(func() error {
			m, err := svg.Rasterize(masterDoc, 180, 180)
			if err != nil {
				return err
			}
			if !m.Opaque() {
				return fmt.Errorf("%s is transparent", "web/apple-touch-icon.png")
			}
			webTouch, err = encodePNG(m)
			return err
		})
	}

	// Execute all independent rasterize+encode tasks across a bounded worker pool.
	runPool(items)
	for _, it := range items {
		if it.err != nil {
			return nil, it.err
		}
	}

	// Assemble ICO archives concurrently from the shared Rounded images.
	var (
		winICO     []byte
		webICO     []byte
		winICOErr  error
		webICOErr  error
		icoWG      sync.WaitGroup
	)
	if wantWindows {
		icoWG.Add(1)
		go func() {
			defer icoWG.Done()
			imgs := make([]image.Image, len(windowsSizes))
			for i, m := range roundedImgs {
				imgs[i] = m
			}
			var buf bytes.Buffer
			if err := goico.EncodeAll(&buf, imgs); err != nil {
				winICOErr = err
				return
			}
			winICO = buf.Bytes()
		}()
	}
	if wantWeb {
		icoWG.Add(1)
		go func() {
			defer icoWG.Done()
			imgs := make([]image.Image, len(webFaviconSize))
			if wantWindows {
				// windowsSizes = {16, 20, 24, 32, 40, 48, 64, 128, 256} -> indices 0, 3, 5
				imgs[0], imgs[1], imgs[2] = roundedImgs[0], roundedImgs[3], roundedImgs[5]
			} else {
				for i, m := range roundedImgs {
					imgs[i] = m
				}
			}
			var buf bytes.Buffer
			if err := goico.EncodeAll(&buf, imgs); err != nil {
				webICOErr = err
				return
			}
			webICO = buf.Bytes()
		}()
	}

	var macICNS []byte
	if wantMac {
		macICNS = encodeICNS(macPNGs)
	}
	icoWG.Wait()
	if winICOErr != nil {
		return nil, winICOErr
	}
	if webICOErr != nil {
		return nil, webICOErr
	}

	// Collect archive entries in deterministic order. Already-compressed PNG and ICNS payloads use zip.Store.
	entries := make([]exportEntry, 0, 20)
	entries = append(entries, exportEntry{name: "logo.svg", data: masterDoc, method: zip.Deflate})
	for _, f := range ready {
		switch f {
		case MacOS:
			entries = append(entries, exportEntry{name: "macos/AppIcon.icns", data: macICNS, method: zip.Store})
		case IOS:
			entries = append(entries, exportEntry{name: "ios/AppIcon-1024.png", data: iosPNG, method: zip.Store})
		case Android:
			const res = "android/res/"
			entries = append(entries, exportEntry{name: res + "mipmap-anydpi-v26/ic_launcher.xml", data: []byte(adaptiveIcon), method: zip.Deflate})
			for i, d := range androidDensities {
				entries = append(entries,
					exportEntry{name: res + "mipmap-" + d.name + "/ic_launcher_background.png", data: androidBG[i], method: zip.Store},
					exportEntry{name: res + "mipmap-" + d.name + "/ic_launcher_foreground.png", data: androidFG[i], method: zip.Store},
				)
			}
		case Windows:
			entries = append(entries, exportEntry{name: "windows/app.ico", data: winICO, method: zip.Deflate})
		case Web:
			entries = append(entries,
				exportEntry{name: "web/favicon.ico", data: webICO, method: zip.Deflate},
				exportEntry{name: "web/favicon.svg", data: roundedDoc, method: zip.Deflate},
				exportEntry{name: "web/apple-touch-icon.png", data: webTouch, method: zip.Store},
			)
		}
	}

	totalSize := 0
	for _, e := range entries {
		totalSize += len(e.data) + 128
	}
	var buf bytes.Buffer
	buf.Grow(totalSize)
	zw := zip.NewWriter(&buf)
	now := time.Now()
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: e.method, Modified: now})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(e.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type exportWork struct {
	run func() error
	err error
}

func runPool(items []*exportWork) {
	if len(items) == 0 {
		return
	}
	workers := min(max(runtime.GOMAXPROCS(0), 1), 8, len(items))
	if workers <= 1 {
		for _, it := range items {
			it.err = it.run()
		}
		return
	}
	jobs := make(chan *exportWork, len(items))
	for _, it := range items {
		jobs <- it
	}
	close(jobs)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for it := range jobs {
				it.err = it.run()
			}
		}()
	}
	wg.Wait()
}

// encodeICNS packs the 6 unique PNG bitmaps into a standard ICNS container, reusing 256px and 512px PNGs for their duplicate retina/non-retina OSTypes.
func encodeICNS(pngByIdx [6][]byte) []byte {
	indexForSize := func(sz uint) int {
		switch sz {
		case 32:
			return 0
		case 64:
			return 1
		case 128:
			return 2
		case 256:
			return 3
		case 512:
			return 4
		default:
			return 5
		}
	}
	total := 8
	for _, kind := range macIcons {
		total += 8 + len(pngByIdx[indexForSize(kind.Size)])
	}
	out := make([]byte, 0, total)
	out = append(out, 'i', 'c', 'n', 's')
	out = binary.BigEndian.AppendUint32(out, uint32(total))
	for _, kind := range macIcons {
		data := pngByIdx[indexForSize(kind.Size)]
		out = append(out, kind.ID[0], kind.ID[1], kind.ID[2], kind.ID[3])
		out = binary.BigEndian.AppendUint32(out, uint32(len(data)+8))
		out = append(out, data...)
	}
	return out
}

// Find returns the index of the concept with that name, or 0.
func Find(concepts []Concept, name string) int {
	return max(0, slices.IndexFunc(concepts, func(c Concept) bool { return c.Name == name }))
}
