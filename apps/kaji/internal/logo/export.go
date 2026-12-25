package logo

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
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

// FileName is the name of the archive Export writes.
func (c Concept) FileName() string {
	name := strings.Join(strings.FieldsFunc(strings.ToLower(c.Name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
	if name == "" {
		name = "logo"
	}
	return name + "-icons.zip"
}

// Export returns a zip archive with the master drawing and the files of every format in Ready. c comes from Check.
func (c Concept) Export() ([]byte, error) {
	ready := c.Ready()
	if len(ready) == 0 {
		return nil, errors.New("no format can be exported")
	}
	var buf bytes.Buffer
	files := &archive{zip: zip.NewWriter(&buf), now: time.Now()}
	files.add("logo.svg", c.Master())
	write := map[Format]func(*archive){MacOS: c.macOS, IOS: c.iOS, Android: c.android, Windows: c.windows, Web: c.web}
	for _, f := range ready {
		write[f](files)
	}
	if files.err == nil {
		files.err = files.zip.Close()
	}
	if files.err != nil {
		return nil, files.err
	}
	return buf.Bytes(), nil
}

// archive keeps the first error, after which it does nothing.
type archive struct {
	zip *zip.Writer
	now time.Time
	err error
}

func (a *archive) add(name string, data []byte) {
	if a.err != nil {
		return
	}
	w, err := a.zip.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: a.now})
	if err == nil {
		_, err = w.Write(data)
	}
	a.err = err
}

func (a *archive) draw(source []byte, side int) *image.RGBA {
	if a.err != nil {
		return nil
	}
	m, err := svg.Rasterize(source, side, side)
	a.err = err
	return m
}

func (a *archive) addPNG(name string, m image.Image) {
	if a.err != nil {
		return
	}
	var buf bytes.Buffer
	a.err = png.Encode(&buf, m)
	a.add(name, buf.Bytes())
}

func (a *archive) addICO(name string, source []byte, sides ...int) {
	var images []image.Image
	for _, side := range sides {
		images = append(images, a.draw(source, side))
	}
	if a.err != nil {
		return
	}
	var buf bytes.Buffer
	a.err = goico.EncodeAll(&buf, images)
	a.add(name, buf.Bytes())
}

func (c Concept) macOS(a *archive) {
	set, source := icns.IconSet{}, c.Mac()
	drawn := make(map[uint]*image.RGBA)
	for _, kind := range macIcons {
		if drawn[kind.Size] == nil {
			drawn[kind.Size] = a.draw(source, int(kind.Size))
		}
		set.Icons = append(set.Icons, &icns.Icon{Type: kind, Image: drawn[kind.Size]})
	}
	if a.err != nil {
		return
	}
	var buf bytes.Buffer
	_, a.err = set.WriteTo(&buf)
	a.add("macos/AppIcon.icns", buf.Bytes())
}

func (c Concept) iOS(a *archive) { a.opaque("ios/AppIcon-1024.png", c.Master(), Canvas) }

// opaque writes a picture whose file has no alpha channel, which the App Store insists on.
func (a *archive) opaque(name string, source []byte, side int) {
	m := a.draw(source, side)
	if a.err == nil && !m.Opaque() {
		a.err = fmt.Errorf("%s is transparent", name)
	}
	a.addPNG(name, m)
}

func (c Concept) android(a *archive) {
	const res = "android/res/"
	a.add(res+"mipmap-anydpi-v26/ic_launcher.xml", []byte(adaptiveIcon))
	background, foreground := c.AndroidBackground(), c.AndroidForeground()
	for _, d := range androidDensities {
		a.addPNG(res+"mipmap-"+d.name+"/ic_launcher_background.png", a.draw(background, d.side))
		a.addPNG(res+"mipmap-"+d.name+"/ic_launcher_foreground.png", a.draw(foreground, d.side))
	}
}

func (c Concept) windows(a *archive) {
	a.addICO("windows/app.ico", c.Rounded(), 16, 20, 24, 32, 40, 48, 64, 128, 256)
}

func (c Concept) web(a *archive) {
	rounded := c.Rounded()
	a.addICO("web/favicon.ico", rounded, 16, 32, 48)
	a.add("web/favicon.svg", rounded)
	a.opaque("web/apple-touch-icon.png", c.Master(), 180)
}

// Find returns the index of the concept with that name, or 0.
func Find(concepts []Concept, name string) int {
	return max(0, slices.IndexFunc(concepts, func(c Concept) bool { return c.Name == name }))
}
