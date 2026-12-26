package logo

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/image/svg"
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

type macIconSpec struct {
	id   [4]byte
	side int
}

// macIcons are the pictures of an .icns. The 16 and 32 px entries at the normal scale are left out: macOS shows PNGs scrambled there and takes them from the ones for a sharp screen.
var macIcons = [...]macIconSpec{
	{id: [4]byte{'i', 'c', '1', '1'}, side: 32},
	{id: [4]byte{'i', 'c', '1', '2'}, side: 64},
	{id: [4]byte{'i', 'c', '0', '7'}, side: 128},
	{id: [4]byte{'i', 'c', '0', '8'}, side: 256},
	{id: [4]byte{'i', 'c', '1', '3'}, side: 256},
	{id: [4]byte{'i', 'c', '0', '9'}, side: 512},
	{id: [4]byte{'i', 'c', '1', '4'}, side: 512},
	{id: [4]byte{'i', 'c', '1', '0'}, side: 1024},
}

var (
	windowsSides = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	faviconSides = []int{16, 32, 48}
)

var (
	pngSig   = [8]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	pngIEND  = [12]byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}
	zlibPool = sync.Pool{
		New: func() any {
			zw, _ := zlib.NewWriterLevel(nil, zlib.BestSpeed)
			return zw
		},
	}
	pngRowPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, (Canvas*4+1)*16)
			return &b
		},
	}
	idatBufPool = sync.Pool{
		New: func() any {
			b := new(bytes.Buffer)
			b.Grow(32 * 1024)
			return b
		},
	}
	rgbaArenaPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 8*1024*1024)
			return &b
		},
	}
)

// Static rounded-corner alpha masks cached once per process so Export derives Mac and Rounded
// directly from the rasterized Master image without re-parsing SVG or re-rasterizing the bezier clip path.
var (
	macCornerMask = sync.OnceValues(func() ([]uint8, error) {
		const margin = (Canvas - macContent) / 2
		m, err := svg.Rasterize(Concept{background: macScaleOpen + `<path d="` + corners + `"/></g>`}.Master(), Canvas, Canvas)
		if err != nil {
			return nil, err
		}
		mask := make([]uint8, macContent*macContent)
		for y := range macContent {
			srcRow := (y + margin) * m.Stride
			dstRow := y * macContent
			for x := range macContent {
				mask[dstRow+x] = m.Pix[srcRow+(x+margin)*4+3]
			}
		}
		return mask, nil
	})
	roundedCornerMask256 = sync.OnceValues(func() ([]uint8, error) {
		m, err := svg.Rasterize(Concept{background: `<path d="` + corners + `"/>`}.Master(), 256, 256)
		if err != nil {
			return nil, err
		}
		mask := make([]uint8, 256*256)
		for y := range 256 {
			srcRow := y * m.Stride
			dstRow := y * 256
			for x := range 256 {
				mask[dstRow+x] = m.Pix[srcRow+x*4+3]
			}
		}
		return mask, nil
	})
)

// FileName is the name of the archive Export writes.
func (c Concept) FileName() string {
	const suffix = "-icons.zip"
	var stackBuf [96]byte
	out := stackBuf[:0]
	if len(c.Name)+len(suffix) > len(stackBuf) {
		out = make([]byte, 0, len(c.Name)+len(suffix))
	}
	needDash := false
	ascii := true
	for i := 0; i < len(c.Name); i++ {
		ch := c.Name[i]
		if ch >= 0x80 {
			ascii = false
			break
		}
		if ch >= 'A' && ch <= 'Z' {
			ch += 'a' - 'A'
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			if needDash && len(out) > 0 {
				out = append(out, '-')
			}
			out = append(out, ch)
			needDash = false
		} else {
			needDash = true
		}
	}
	if !ascii {
		var b strings.Builder
		b.Grow(len(c.Name) + len(suffix))
		needDash = false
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
		b.WriteString(suffix)
		return b.String()
	}
	if len(out) == 0 {
		return "logo-icons.zip"
	}
	out = append(out, suffix...)
	return string(out)
}

type rasterVariant uint8

const (
	variantMaster rasterVariant = iota
	variantRounded
	variantMac
	variantAndroidBG
	variantAndroidFG
	variantCount
)

type rasterKey struct {
	variant rasterVariant
	side    int
}

type rasterJob struct {
	key   rasterKey
	img   *image.RGBA
	nrgba *image.NRGBA
	// encoded holds the cached PNG or ICO-entry bytes for variants shared across entries (macOS ICNS duplicate sizes, Windows/favicon ICO entries).
	encoded []byte
	encErr  error
}

type exportEntry struct {
	name   string
	data   []byte
	err    error
	store  bool
	encode func() ([]byte, error)
}

// Export returns a zip archive with the master drawing and the files of every format in Ready. c comes from Check.
func (c Concept) Export() ([]byte, error) {
	ready := c.Ready()
	if len(ready) == 0 {
		return nil, errors.New("no format can be exported")
	}

	master := c.Master()
	var sources [variantCount][]byte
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
	var variantJobs [variantCount][]int
	needRaster := func(v rasterVariant, side int) int {
		k := rasterKey{variant: v, side: side}
		if idx, ok := jobIndex[k]; ok {
			return idx
		}
		idx := len(jobs)
		jobIndex[k] = idx
		jobs = append(jobs, rasterJob{key: k})
		variantJobs[v] = append(variantJobs[v], idx)
		return idx
	}

	entries := make([]exportEntry, 0, 20)
	entries = append(entries, exportEntry{name: "logo.svg", data: master})

	var macJobIdxs []int
	var icoJobIdxs []int
	icoJobSeen := make(map[int]struct{}, len(windowsSides))
	trackICOJob := func(idx int) {
		if _, ok := icoJobSeen[idx]; !ok {
			icoJobSeen[idx] = struct{}{}
			icoJobIdxs = append(icoJobIdxs, idx)
		}
	}

	for _, f := range ready {
		switch f {
		case MacOS:
			idxs := make([]int, len(macIcons))
			macUnique := make(map[int]struct{}, 6)
			for i, kind := range macIcons {
				idx := needRaster(variantMac, kind.side)
				idxs[i] = idx
				if _, ok := macUnique[idx]; !ok {
					macUnique[idx] = struct{}{}
					macJobIdxs = append(macJobIdxs, idx)
				}
			}
			entries = append(entries, exportEntry{
				name:  "macos/AppIcon.icns",
				store: true,
				encode: func() ([]byte, error) {
					return packICNS(jobs, idxs)
				},
			})
		case IOS:
			idx := needRaster(variantMaster, Canvas)
			entries = append(entries, exportEntry{
				name:  "ios/AppIcon-1024.png",
				store: true,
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
						name:  res + "mipmap-" + d.name + "/ic_launcher_background.png",
						store: true,
						encode: func() ([]byte, error) {
							return encodeRGBAPNG(jobs[bgIdx].img)
						},
					},
					exportEntry{
						name:  res + "mipmap-" + d.name + "/ic_launcher_foreground.png",
						store: true,
						encode: func() ([]byte, error) {
							return encodeNRGBAPNG(jobs[fgIdx].nrgba, false)
						},
					},
				)
			}
		case Windows:
			idxs := make([]int, len(windowsSides))
			for i, side := range windowsSides {
				idx := needRaster(variantRounded, side)
				idxs[i] = idx
				trackICOJob(idx)
			}
			entries = append(entries, exportEntry{
				name: "windows/app.ico",
				encode: func() ([]byte, error) {
					return packICO(jobs, idxs)
				},
			})
		case Web:
			idxs := make([]int, len(faviconSides))
			for i, side := range faviconSides {
				idx := needRaster(variantRounded, side)
				idxs[i] = idx
				trackICOJob(idx)
			}
			rounded := getSource(variantRounded)
			touchIdx := needRaster(variantMaster, 180)
			entries = append(entries,
				exportEntry{
					name: "web/favicon.ico",
					encode: func() ([]byte, error) {
						return packICO(jobs, idxs)
					},
				},
				exportEntry{
					name: "web/favicon.svg",
					data: rounded,
				},
				exportEntry{
					name:  "web/apple-touch-icon.png",
					store: true,
					encode: func() ([]byte, error) {
						return encodeOpaquePNG("web/apple-touch-icon.png", jobs[touchIdx].img)
					},
				},
			)
		}
	}

	// Sort each variant's jobs descending by side.
	for v := range variantCount {
		idxs := variantJobs[v]
		if len(idxs) > 1 {
			slices.SortFunc(idxs, func(a, b int) int {
				return jobs[b].key.side - jobs[a].key.side
			})
		}
	}

	// Determine whether Mac/Rounded can be derived from Master (saves 2 full SVG parses and
	// eliminates per-export kaji-corners bezier clipPath rasterization).
	needMasterFromMac := len(variantJobs[variantMac]) > 0
	needMasterFromRounded := len(variantJobs[variantRounded]) > 0 && jobs[variantJobs[variantRounded][0]].key.side == 256
	masterRootSide := 0
	if len(variantJobs[variantMaster]) > 0 {
		masterRootSide = jobs[variantJobs[variantMaster][0]].key.side
	}
	if needMasterFromMac && masterRootSide < Canvas {
		masterRootSide = Canvas
	}
	if needMasterFromRounded && masterRootSide < 256 {
		masterRootSide = 256
	}

	// Phase 1a: rasterize only the independent SVG roots (at most 3: Master, AndroidBG, AndroidFG) concurrently.
	type rootTask struct {
		kind int // 0=master, 1=androidBG, 2=androidFG, 3=roundedDirect
		side int
		src  []byte
	}
	rootTasks := make([]rootTask, 0, 4)
	if masterRootSide > 0 {
		rootTasks = append(rootTasks, rootTask{kind: 0, side: masterRootSide, src: master})
	}
	if len(variantJobs[variantAndroidBG]) > 0 {
		rootTasks = append(rootTasks, rootTask{kind: 1, side: jobs[variantJobs[variantAndroidBG][0]].key.side, src: getSource(variantAndroidBG)})
	}
	if len(variantJobs[variantAndroidFG]) > 0 {
		rootTasks = append(rootTasks, rootTask{kind: 2, side: jobs[variantJobs[variantAndroidFG][0]].key.side, src: getSource(variantAndroidFG)})
	}
	if len(variantJobs[variantRounded]) > 0 && !needMasterFromRounded {
		rootTasks = append(rootTasks, rootTask{kind: 3, side: jobs[variantJobs[variantRounded][0]].key.side, src: getSource(variantRounded)})
	}

	var masterRoot, bgRoot, fgRoot, roundedDirectRoot *image.RGBA
	rootErrs := make([]error, len(rootTasks))
	runParallel(len(rootTasks), func(ti int) {
		t := rootTasks[ti]
		img, err := svg.Rasterize(t.src, t.side, t.side)
		if err != nil {
			rootErrs[ti] = err
			return
		}
		switch t.kind {
		case 0:
			masterRoot = img
		case 1:
			bgRoot = img
		case 2:
			fgRoot = img
		case 3:
			roundedDirectRoot = img
		}
	})
	for _, err := range rootErrs {
		if err != nil {
			return nil, err
		}
	}

	// Phase 1b: allocate one pooled pixel arena for all derived images (disjoint sub-slices assigned up front),
	// then derive each variant's pyramid and unpremultiply transparent variants concurrently.
	var deriveVariants []rasterVariant
	arenaBytes := 0
	for v := range variantCount {
		idxs := variantJobs[v]
		if len(idxs) == 0 {
			continue
		}
		deriveVariants = append(deriveVariants, v)
		var rootSide int
		switch v {
		case variantMaster:
			rootSide = masterRoot.Rect.Dx()
		case variantAndroidBG:
			rootSide = bgRoot.Rect.Dx()
		case variantAndroidFG:
			rootSide = fgRoot.Rect.Dx()
		case variantRounded:
			if !needMasterFromRounded {
				rootSide = roundedDirectRoot.Rect.Dx()
			}
		}
		for _, idx := range idxs {
			side := jobs[idx].key.side
			if side == rootSide {
				continue
			}
			arenaBytes += side * side * 4
		}
	}

	var arenaPtr *[]byte
	var arena []byte
	if arenaBytes > 0 {
		arenaPtr = rgbaArenaPool.Get().(*[]byte)
		arena = *arenaPtr
		if cap(arena) < arenaBytes {
			arena = make([]byte, arenaBytes)
		} else {
			arena = arena[:arenaBytes]
		}
		defer func() {
			*arenaPtr = arena[:0]
			rgbaArenaPool.Put(arenaPtr)
		}()
	}

	// Pre-assign disjoint *image.RGBA backing slices from arena before launching workers.
	arenaOff := 0
	for _, v := range deriveVariants {
		var rootSide int
		switch v {
		case variantMaster:
			rootSide = masterRoot.Rect.Dx()
		case variantAndroidBG:
			rootSide = bgRoot.Rect.Dx()
		case variantAndroidFG:
			rootSide = fgRoot.Rect.Dx()
		case variantRounded:
			if !needMasterFromRounded {
				rootSide = roundedDirectRoot.Rect.Dx()
			}
		}
		for _, idx := range variantJobs[v] {
			side := jobs[idx].key.side
			if side == rootSide {
				continue
			}
			n := side * side * 4
			jobs[idx].img = &image.RGBA{
				Pix:    arena[arenaOff : arenaOff+n],
				Stride: side * 4,
				Rect:   image.Rect(0, 0, side, side),
			}
			arenaOff += n
		}
	}

	deriveErrs := make([]error, len(deriveVariants))
	runParallel(len(deriveVariants), func(di int) {
		v := deriveVariants[di]
		idxs := variantJobs[v]
		var rootImg *image.RGBA
		switch v {
		case variantMaster:
			rootImg = masterRoot
		case variantMac:
			mask, err := macCornerMask()
			if err != nil {
				deriveErrs[di] = err
				return
			}
			deriveMacFromMasterInto(jobs[idxs[0]].img, masterRoot, mask)
			rootImg = jobs[idxs[0]].img
		case variantRounded:
			if needMasterFromRounded {
				mask, err := roundedCornerMask256()
				if err != nil {
					deriveErrs[di] = err
					return
				}
				deriveRounded256FromMasterInto(jobs[idxs[0]].img, masterRoot, mask)
				rootImg = jobs[idxs[0]].img
			} else {
				rootImg = roundedDirectRoot
			}
		case variantAndroidBG:
			rootImg = bgRoot
		case variantAndroidFG:
			rootImg = fgRoot
		}

		rootSide := rootImg.Rect.Dx()
		for k, dstIdx := range idxs {
			dstSide := jobs[dstIdx].key.side
			if dstSide == rootSide {
				jobs[dstIdx].img = rootImg
				continue
			}
			dst := jobs[dstIdx].img
			var halfSrc *image.RGBA
			for j := k - 1; j >= 0; j-- {
				if jobs[idxs[j]].key.side == dstSide*2 {
					halfSrc = jobs[idxs[j]].img
					break
				}
			}
			if halfSrc != nil {
				downsampleHalfRGBAInto(dst, halfSrc)
			} else if rootSide == dstSide*2 {
				downsampleHalfRGBAInto(dst, rootImg)
			} else if rootSide == dstSide*4 {
				downsampleQuarterRGBAInto(dst, rootImg)
			} else {
				downsampleBoxRGBAInto(dst, rootImg)
			}
		}

		// Unpremultiply transparent variants in-place AFTER downsampling so all box averaging stays premultiplied.
		if v == variantMac || v == variantAndroidFG || v == variantRounded {
			for _, idx := range idxs {
				jobs[idx].nrgba = rgbaToNRGBAInPlace(jobs[idx].img)
			}
		}
	})
	for _, err := range deriveErrs {
		if err != nil {
			return nil, err
		}
	}

	// Phase 2a: encode shared macOS PNGs (6 unique sizes instead of 8) and ICO entries (9 unique sizes shared with favicon.ico) in parallel.
	sharedTasks := len(macJobIdxs) + len(icoJobIdxs)
	runParallel(sharedTasks, func(i int) {
		if i < len(macJobIdxs) {
			idx := macJobIdxs[i]
			jobs[idx].encoded, jobs[idx].encErr = encodeNRGBAPNG(jobs[idx].nrgba, false)
			return
		}
		idx := icoJobIdxs[i-len(macJobIdxs)]
		jobs[idx].encoded, jobs[idx].encErr = encodeICOEntry(jobs[idx].nrgba)
	})
	for _, idx := range macJobIdxs {
		if jobs[idx].encErr != nil {
			return nil, jobs[idx].encErr
		}
	}
	for _, idx := range icoJobIdxs {
		if jobs[idx].encErr != nil {
			return nil, jobs[idx].encErr
		}
	}

	// Phase 2b: encode remaining PNG entries and pack ICNS/ICO archives concurrently.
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
	// Store already-compressed PNG and ICNS payloads uncompressed to avoid redundant deflate work.
	var totalBytes int
	for i := range entries {
		totalBytes += len(entries[i].data)
	}
	var buf bytes.Buffer
	buf.Grow(totalBytes + len(entries)*128)
	zw := zip.NewWriter(&buf)
	now := time.Now()
	for i := range entries {
		method := zip.Deflate
		if entries[i].store {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: entries[i].name, Method: method, Modified: now})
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

type axisSpan struct {
	start, end int
	wFirst     uint32
	wLast      uint32
}

func buildAxisSpans(srcSide, dstSide int) []axisSpan {
	spans := make([]axisSpan, dstSide)
	for d := range dstSide {
		s0 := d * srcSide
		s1 := s0 + srcSide
		start := s0 / dstSide
		end := (s1 - 1) / dstSide
		if start == end {
			spans[d] = axisSpan{start: start, end: end, wFirst: uint32(srcSide)}
		} else {
			wFirst := uint32((start+1)*dstSide - s0)
			wLast := uint32(s1 - end*dstSide)
			spans[d] = axisSpan{start: start, end: end, wFirst: wFirst, wLast: wLast}
		}
	}
	return spans
}

// deriveMacFromMasterInto scales master (1024x1024) directly into dst's centered 824x824 content box and applies the cached corner mask in one pass.
func deriveMacFromMasterInto(dst, master *image.RGBA, mask []uint8) {
	const margin = (Canvas - macContent) / 2
	clear(dst.Pix)
	srcSide := master.Rect.Dx()
	spans := buildAxisSpans(srcSide, macContent)
	fullW := uint32(macContent)
	totalArea := uint64(srcSide) * uint64(srcSide)
	// Fixed-point reciprocal avoids 4 slow 64-bit divisions per pixel; exact for all sums <= 255*1024*1024.
	invArea := ((uint64(1) << 36) + totalArea - 1) / totalArea
	const halfShift = uint64(1) << 35

	sp := master.Pix
	dp := dst.Pix
	sStride := master.Stride
	dStride := dst.Stride

	stripes := min(8, max(runtime.GOMAXPROCS(0), 1))
	rowsPerStripe := (macContent + stripes - 1) / stripes
	runParallel(stripes, func(st int) {
		yStart := st * rowsPerStripe
		yEnd := min(yStart+rowsPerStripe, macContent)
		for dy := yStart; dy < yEnd; dy++ {
			ys := spans[dy]
			dRow := (dy+margin)*dStride + margin*4
			mRow := dy * macContent
			yTwoTap := ys.end == ys.start+1
			r0 := ys.start * sStride
			r1 := r0 + sStride
			wy0, wy1 := ys.wFirst, ys.wLast
			for dx := range macContent {
				mv := mask[mRow+dx]
				if mv == 0 {
					continue
				}
				xs := spans[dx]
				var sr, sg, sb, sa uint32
				if yTwoTap && xs.end == xs.start+1 {
					w00, w01 := xs.wFirst*wy0, xs.wLast*wy0
					w10, w11 := xs.wFirst*wy1, xs.wLast*wy1
					x0 := xs.start * 4
					o00 := r0 + x0
					o01 := o00 + 4
					o10 := r1 + x0
					o11 := o10 + 4
					sr = uint32(sp[o00])*w00 + uint32(sp[o01])*w01 + uint32(sp[o10])*w10 + uint32(sp[o11])*w11
					sg = uint32(sp[o00+1])*w00 + uint32(sp[o01+1])*w01 + uint32(sp[o10+1])*w10 + uint32(sp[o11+1])*w11
					sb = uint32(sp[o00+2])*w00 + uint32(sp[o01+2])*w01 + uint32(sp[o10+2])*w10 + uint32(sp[o11+2])*w11
					sa = uint32(sp[o00+3])*w00 + uint32(sp[o01+3])*w01 + uint32(sp[o10+3])*w10 + uint32(sp[o11+3])*w11
				} else {
					for sy := ys.start; sy <= ys.end; sy++ {
						wy := fullW
						if sy == ys.start {
							wy = ys.wFirst
						} else if sy == ys.end {
							wy = ys.wLast
						}
						rowOff := sy * sStride
						for sx := xs.start; sx <= xs.end; sx++ {
							wx := fullW
							if sx == xs.start {
								wx = xs.wFirst
							} else if sx == xs.end {
								wx = xs.wLast
							}
							w := wx * wy
							off := rowOff + sx*4
							sr += uint32(sp[off]) * w
							sg += uint32(sp[off+1]) * w
							sb += uint32(sp[off+2]) * w
							sa += uint32(sp[off+3]) * w
						}
					}
				}
				r := uint32((uint64(sr)*invArea + halfShift) >> 36)
				g := uint32((uint64(sg)*invArea + halfShift) >> 36)
				b := uint32((uint64(sb)*invArea + halfShift) >> 36)
				a := uint32((uint64(sa)*invArea + halfShift) >> 36)
				di := dRow + dx*4
				if mv == 0xff {
					dp[di] = uint8(r)
					dp[di+1] = uint8(g)
					dp[di+2] = uint8(b)
					dp[di+3] = uint8(a)
				} else {
					m32 := uint32(mv)
					dp[di] = uint8((r*m32 + 127) / 255)
					dp[di+1] = uint8((g*m32 + 127) / 255)
					dp[di+2] = uint8((b*m32 + 127) / 255)
					dp[di+3] = uint8((a*m32 + 127) / 255)
				}
			}
		}
	})
}

// deriveRounded256FromMasterInto downsamples master to 256x256 into dst and applies the cached rounded-corner alpha mask.
func deriveRounded256FromMasterInto(dst, master *image.RGBA, mask []uint8) {
	switch master.Rect.Dx() {
	case 256:
		copy(dst.Pix, master.Pix)
	case 1024:
		downsampleQuarterRGBAInto(dst, master)
	default:
		downsampleBoxRGBAInto(dst, master)
	}
	dp := dst.Pix
	stride := dst.Stride
	for y := range 256 {
		dRow := y * stride
		mRow := y * 256
		for x := range 256 {
			mv := mask[mRow+x]
			if mv == 0xff {
				continue
			}
			di := dRow + x*4
			if mv == 0 {
				dp[di] = 0
				dp[di+1] = 0
				dp[di+2] = 0
				dp[di+3] = 0
				continue
			}
			m32 := uint32(mv)
			dp[di] = uint8((uint32(dp[di])*m32 + 127) / 255)
			dp[di+1] = uint8((uint32(dp[di+1])*m32 + 127) / 255)
			dp[di+2] = uint8((uint32(dp[di+2])*m32 + 127) / 255)
			dp[di+3] = uint8((uint32(dp[di+3])*m32 + 127) / 255)
		}
	}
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

// downsampleHalfRGBAInto writes a side/2 x side/2 image by exact 2x2 box averaging of premultiplied RGBA pixels.
func downsampleHalfRGBAInto(dst, src *image.RGBA) {
	dstSide := dst.Rect.Dx()
	sp := src.Pix
	dp := dst.Pix
	sStride := src.Stride
	dStride := dst.Stride
	for y := range dstSide {
		r0 := (y * 2) * sStride
		r1 := r0 + sStride
		do := y * dStride
		for x := range dstSide {
			sx := x * 8
			i00 := r0 + sx
			i01 := i00 + 4
			i10 := r1 + sx
			i11 := i10 + 4
			dp[do] = uint8((uint32(sp[i00]) + uint32(sp[i01]) + uint32(sp[i10]) + uint32(sp[i11]) + 2) >> 2)
			dp[do+1] = uint8((uint32(sp[i00+1]) + uint32(sp[i01+1]) + uint32(sp[i10+1]) + uint32(sp[i11+1]) + 2) >> 2)
			dp[do+2] = uint8((uint32(sp[i00+2]) + uint32(sp[i01+2]) + uint32(sp[i10+2]) + uint32(sp[i11+2]) + 2) >> 2)
			dp[do+3] = uint8((uint32(sp[i00+3]) + uint32(sp[i01+3]) + uint32(sp[i10+3]) + uint32(sp[i11+3]) + 2) >> 2)
			do += 4
		}
	}
}

// downsampleQuarterRGBAInto writes a side/4 x side/4 image by exact 4x4 box averaging of premultiplied RGBA pixels.
func downsampleQuarterRGBAInto(dst, src *image.RGBA) {
	dstSide := dst.Rect.Dx()
	sp := src.Pix
	dp := dst.Pix
	sStride := src.Stride
	dStride := dst.Stride
	for y := range dstSide {
		baseRow := (y * 4) * sStride
		do := y * dStride
		for x := range dstSide {
			baseCol := x * 16
			var sr, sg, sb, sa uint32
			for dy := range 4 {
				row := baseRow + dy*sStride + baseCol
				sr += uint32(sp[row]) + uint32(sp[row+4]) + uint32(sp[row+8]) + uint32(sp[row+12])
				sg += uint32(sp[row+1]) + uint32(sp[row+5]) + uint32(sp[row+9]) + uint32(sp[row+13])
				sb += uint32(sp[row+2]) + uint32(sp[row+6]) + uint32(sp[row+10]) + uint32(sp[row+14])
				sa += uint32(sp[row+3]) + uint32(sp[row+7]) + uint32(sp[row+11]) + uint32(sp[row+15])
			}
			dp[do] = uint8((sr + 8) >> 4)
			dp[do+1] = uint8((sg + 8) >> 4)
			dp[do+2] = uint8((sb + 8) >> 4)
			dp[do+3] = uint8((sa + 8) >> 4)
			do += 4
		}
	}
}

// downsampleBoxRGBAInto writes a dstSide x dstSide image by exact integer area-box averaging of premultiplied RGBA pixels.
func downsampleBoxRGBAInto(dst, src *image.RGBA) {
	srcSide := src.Rect.Dx()
	dstSide := dst.Rect.Dx()
	if srcSide == dstSide {
		copy(dst.Pix, src.Pix)
		return
	}
	if srcSide == dstSide*2 {
		downsampleHalfRGBAInto(dst, src)
		return
	}
	if srcSide == dstSide*4 {
		downsampleQuarterRGBAInto(dst, src)
		return
	}
	sp := src.Pix
	dp := dst.Pix
	sStride := src.Stride
	dStride := dst.Stride
	spans := buildAxisSpans(srcSide, dstSide)

	fullW := uint32(dstSide)
	totalArea := uint64(srcSide) * uint64(srcSide)
	invArea := ((uint64(1) << 36) + totalArea - 1) / totalArea
	const halfShift = uint64(1) << 35

	for dy := range dstSide {
		ys := spans[dy]
		do := dy * dStride
		for dx := range dstSide {
			xs := spans[dx]
			var sr, sg, sb, sa uint32
			for sy := ys.start; sy <= ys.end; sy++ {
				wy := fullW
				if sy == ys.start {
					wy = ys.wFirst
				} else if sy == ys.end {
					wy = ys.wLast
				}
				rowOff := sy * sStride
				for sx := xs.start; sx <= xs.end; sx++ {
					wx := fullW
					if sx == xs.start {
						wx = xs.wFirst
					} else if sx == xs.end {
						wx = xs.wLast
					}
					w := wx * wy
					off := rowOff + sx*4
					sr += uint32(sp[off]) * w
					sg += uint32(sp[off+1]) * w
					sb += uint32(sp[off+2]) * w
					sa += uint32(sp[off+3]) * w
				}
			}
			dp[do] = uint8((uint64(sr)*invArea + halfShift) >> 36)
			dp[do+1] = uint8((uint64(sg)*invArea + halfShift) >> 36)
			dp[do+2] = uint8((uint64(sb)*invArea + halfShift) >> 36)
			dp[do+3] = uint8((uint64(sa)*invArea + halfShift) >> 36)
			do += 4
		}
	}
}

// rgbaToNRGBAInPlace unpremultiplies m's pixels in place, matching color.NRGBAModel.Convert exactly.
func rgbaToNRGBAInPlace(m *image.RGBA) *image.NRGBA {
	pix := m.Pix
	for i := 0; i < len(pix); i += 4 {
		a := pix[i+3]
		if a == 0xff {
			continue
		}
		if a == 0 {
			if pix[i]|pix[i+1]|pix[i+2] != 0 {
				pix[i] = 0
				pix[i+1] = 0
				pix[i+2] = 0
			}
			continue
		}
		au := uint32(a)
		pix[i] = uint8(((uint32(pix[i]) * 0xffff) / au) >> 8)
		pix[i+1] = uint8(((uint32(pix[i+1]) * 0xffff) / au) >> 8)
		pix[i+2] = uint8(((uint32(pix[i+2]) * 0xffff) / au) >> 8)
	}
	return &image.NRGBA{Pix: pix, Stride: m.Stride, Rect: m.Rect}
}

func isOpaquePix(pix []uint8) bool {
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 0xff {
			return false
		}
	}
	return true
}

// encodeFastPNG writes a standard PNG with single-pass Sub filtering and pooled zlib BestSpeed compression,
// avoiding image/png's 5-filter brute-force search (including Paeth) on every scanline.
func encodeFastPNG(pix []uint8, stride, w, h int, opaque bool) ([]byte, error) {
	colorType := byte(6) // TrueColorAlpha
	bpp := 4
	if opaque {
		colorType = 2 // TrueColor (no alpha channel)
		bpp = 3
	}

	rowLen := 1 + w*bpp
	batchRows := min(16, max(h, 1))
	batchCap := rowLen * batchRows
	rowPtr := pngRowPool.Get().(*[]byte)
	buf := *rowPtr
	if cap(buf) < batchCap {
		buf = make([]byte, batchCap)
	} else {
		buf = buf[:batchCap]
	}
	defer func() {
		*rowPtr = buf
		pngRowPool.Put(rowPtr)
	}()

	idat := idatBufPool.Get().(*bytes.Buffer)
	idat.Reset()
	defer func() {
		if idat.Cap() <= 1024*1024 {
			idatBufPool.Put(idat)
		}
	}()
	zw := zlibPool.Get().(*zlib.Writer)
	zw.Reset(idat)
	defer zlibPool.Put(zw)

	if opaque {
		for y0 := 0; y0 < h; y0 += batchRows {
			yEnd := min(y0+batchRows, h)
			off := 0
			for y := y0; y < yEnd; y++ {
				s := pix[y*stride : y*stride+w*4]
				row := buf[off : off+rowLen]
				_ = row[rowLen-1]
				row[0] = 1 // Sub filter
				var pr, pg, pb byte
				di := 1
				for si := 0; si < len(s); si += 4 {
					r, g, b := s[si], s[si+1], s[si+2]
					row[di] = r - pr
					row[di+1] = g - pg
					row[di+2] = b - pb
					pr, pg, pb = r, g, b
					di += 3
				}
				off += rowLen
			}
			if _, err := zw.Write(buf[:off]); err != nil {
				return nil, err
			}
		}
	} else {
		for y0 := 0; y0 < h; y0 += batchRows {
			yEnd := min(y0+batchRows, h)
			off := 0
			for y := y0; y < yEnd; y++ {
				s := pix[y*stride : y*stride+w*4]
				row := buf[off : off+rowLen]
				_ = row[rowLen-1]
				row[0] = 1 // Sub filter
				var pr, pg, pb, pa byte
				di := 1
				for si := 0; si < len(s); si += 4 {
					r, g, b, a := s[si], s[si+1], s[si+2], s[si+3]
					row[di] = r - pr
					row[di+1] = g - pg
					row[di+2] = b - pb
					row[di+3] = a - pa
					pr, pg, pb, pa = r, g, b, a
					di += 4
				}
				off += rowLen
			}
			if _, err := zw.Write(buf[:off]); err != nil {
				return nil, err
			}
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}

	idatBytes := idat.Bytes()
	// 8 (sig) + 25 (IHDR) + 12+len(idat) (IDAT) + 12 (IEND)
	out := make([]byte, 8+25+12+len(idatBytes)+12)
	copy(out[0:8], pngSig[:])

	// IHDR chunk
	binary.BigEndian.PutUint32(out[8:12], 13)
	copy(out[12:16], "IHDR")
	binary.BigEndian.PutUint32(out[16:20], uint32(w))
	binary.BigEndian.PutUint32(out[20:24], uint32(h))
	out[24] = 8 // bit depth
	out[25] = colorType
	// out[26]=0 (deflate), out[27]=0 (adaptive filter), out[28]=0 (no interlace)
	binary.BigEndian.PutUint32(out[29:33], crc32.ChecksumIEEE(out[12:29]))

	// IDAT chunk
	off := 33
	binary.BigEndian.PutUint32(out[off:off+4], uint32(len(idatBytes)))
	copy(out[off+4:off+8], "IDAT")
	copy(out[off+8:off+8+len(idatBytes)], idatBytes)
	crc := crc32.ChecksumIEEE(out[off+4 : off+8+len(idatBytes)])
	binary.BigEndian.PutUint32(out[off+8+len(idatBytes):off+12+len(idatBytes)], crc)

	// IEND chunk
	copy(out[off+12+len(idatBytes):], pngIEND[:])
	return out, nil
}

func encodeRGBAPNG(m *image.RGBA) ([]byte, error) {
	if isOpaquePix(m.Pix) {
		return encodeFastPNG(m.Pix, m.Stride, m.Rect.Dx(), m.Rect.Dy(), true)
	}
	nrgba := rgbaToNRGBAInPlace(m)
	return encodeFastPNG(nrgba.Pix, nrgba.Stride, nrgba.Rect.Dx(), nrgba.Rect.Dy(), false)
}

func encodeNRGBAPNG(m *image.NRGBA, forceRGBA bool) ([]byte, error) {
	opaque := !forceRGBA && isOpaquePix(m.Pix)
	return encodeFastPNG(m.Pix, m.Stride, m.Rect.Dx(), m.Rect.Dy(), opaque)
}

func encodeOpaquePNG(name string, m *image.RGBA) ([]byte, error) {
	if !isOpaquePix(m.Pix) {
		return nil, fmt.Errorf("%s is transparent", name)
	}
	return encodeFastPNG(m.Pix, m.Stride, m.Rect.Dx(), m.Rect.Dy(), true)
}

// packICNS writes an Apple .icns container directly from pre-encoded PNG payloads without re-encoding duplicates.
func packICNS(jobs []rasterJob, idxs []int) ([]byte, error) {
	total := 8
	for _, idx := range idxs {
		total += 8 + len(jobs[idx].encoded)
	}
	out := make([]byte, total)
	copy(out[0:4], "icns")
	binary.BigEndian.PutUint32(out[4:8], uint32(total))
	off := 8
	for i, kind := range macIcons {
		data := jobs[idxs[i]].encoded
		copy(out[off:off+4], kind.id[:])
		binary.BigEndian.PutUint32(out[off+4:off+8], uint32(8+len(data)))
		copy(out[off+8:], data)
		off += 8 + len(data)
	}
	return out, nil
}

// encodeICOEntry encodes one square icon entry: 256x256 as 32-bit RGBA PNG, smaller sizes as 32-bit BGRA DIB + 1-bit AND mask.
func encodeICOEntry(m *image.NRGBA) ([]byte, error) {
	side := m.Rect.Dx()
	if side == 256 {
		return encodeNRGBAPNG(m, true)
	}
	const dibHeaderLen = 40
	pixBytes := side * side * 4
	maskStride := ((side+7)/8 + 3) &^ 3
	maskBytes := maskStride * side
	out := make([]byte, dibHeaderLen+pixBytes+maskBytes)

	binary.LittleEndian.PutUint32(out[0:4], dibHeaderLen)
	binary.LittleEndian.PutUint32(out[4:8], uint32(side))
	binary.LittleEndian.PutUint32(out[8:12], uint32(side*2))
	binary.LittleEndian.PutUint16(out[12:14], 1)
	binary.LittleEndian.PutUint16(out[14:16], 32)
	binary.LittleEndian.PutUint32(out[20:24], uint32(pixBytes+maskBytes))

	src := m.Pix
	stride := m.Stride
	dstOff := dibHeaderLen
	maskOff := dibHeaderLen + pixBytes
	for y := side - 1; y >= 0; y-- {
		sRow := y * stride
		mRow := out[maskOff : maskOff+maskStride]
		for x := range side {
			si := sRow + x*4
			a := src[si+3]
			out[dstOff] = src[si+2]
			out[dstOff+1] = src[si+1]
			out[dstOff+2] = src[si]
			out[dstOff+3] = a
			dstOff += 4
			if a == 0 {
				mRow[x>>3] |= 1 << (7 - (x & 7))
			}
		}
		maskOff += maskStride
	}
	return out, nil
}

// packICO writes a Windows .ico container from pre-encoded ICO entries.
func packICO(jobs []rasterJob, idxs []int) ([]byte, error) {
	const (
		headerLen = 6
		dirLen    = 16
	)
	n := len(idxs)
	dataOff := headerLen + n*dirLen
	total := dataOff
	for _, idx := range idxs {
		total += len(jobs[idx].encoded)
	}
	out := make([]byte, total)
	out[2] = 1 // ICO type
	binary.LittleEndian.PutUint16(out[4:6], uint16(n))

	off := dataOff
	for i, idx := range idxs {
		side := jobs[idx].key.side
		data := jobs[idx].encoded
		dim := byte(side)
		if side >= 256 {
			dim = 0
		}
		dir := out[headerLen+i*dirLen : headerLen+(i+1)*dirLen]
		dir[0] = dim
		dir[1] = dim
		binary.LittleEndian.PutUint16(dir[4:6], 1)
		binary.LittleEndian.PutUint16(dir[6:8], 32)
		binary.LittleEndian.PutUint32(dir[8:12], uint32(len(data)))
		binary.LittleEndian.PutUint32(dir[12:16], uint32(off))
		copy(out[off:], data)
		off += len(data)
	}
	return out, nil
}

// Find returns the index of the concept with that name, or 0.
func Find(concepts []Concept, name string) int {
	return max(0, slices.IndexFunc(concepts, func(c Concept) bool { return c.Name == name }))
}
