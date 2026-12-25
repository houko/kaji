package logo

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/jackmordaunt/icns/v3"
	"github.com/nsgo-dev/nsgo/image/svg"
	goico "github.com/sergeymakinen/go-ico"
)

const (
	ground = `<g data-layer="background"><rect width="1024" height="1024" fill="#1f5f4a"/></g>`
	mark   = `<g data-layer="foreground"><circle cx="512" cy="512" r="300" fill="#ffffff"/></g>`
)

func drawing(name, body string) string {
	return `<svg data-logo="` + name + `" viewBox="0 0 1024 1024">` + body + `</svg>`
}

func front(body string) string { return ground + `<g data-layer="foreground">` + body + `</g>` }

func one(t *testing.T, svg string) Concept {
	t.Helper()
	all := Parse("<!doctype html><body>" + svg)
	if len(all) != 1 {
		t.Fatalf("%d concepts in %s", len(all), svg)
	}
	return all[0].Check()
}

func TestParseReadsEveryConcept(t *testing.T) {
	page := `<!doctype html><title>Logos</title><style>svg{width:200px}</style><main>
<section><h2>Harbour</h2>` + drawing("Harbour", `
  <defs><linearGradient id="a" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#123456"/><stop offset="1" stop-color="#abcdef"/></linearGradient></defs>
  <title>A boat</title><!-- layers -->
  <g data-layer="background"><rect width="1024" height="1024" fill="url(#a)"/></g>
  <g data-layer="foreground"><path d="M300 560h424l-80 120H380z" fill="#000"/></g>`) + `</section>
<svg viewBox="0 0 24 24"><path d="M0 0h24v24H0z"/></svg>
<section>` + drawing("  Harbour ", ground+mark) + drawing("", ground+mark) + `</section></main>`
	all := Parse(page)
	var names []string
	for _, c := range all {
		names = append(names, c.Name)
		if got := c.Check(); len(got.Issues) != 0 || !slices.Equal(got.Ready(), Formats) {
			t.Errorf("%s: %+v", c.Name, got.Issues)
		}
		for _, source := range [][]byte{c.Master(), c.Rounded(), c.Mac(), c.AndroidBackground(), c.AndroidForeground(), c.AndroidRound()} {
			if err := xml.Unmarshal(source, new(struct{})); err != nil {
				t.Errorf("%s: %v in %s", c.Name, err, source)
			}
		}
	}
	if want := []string{"Harbour", "Harbour 2", "3"}; !slices.Equal(names, want) {
		t.Fatalf("names %q, want %q", names, want)
	}
	if !strings.Contains(string(all[0].Master()), "<linearGradient") || strings.Contains(string(all[0].Master()), "A boat") {
		t.Fatalf("definitions lost or words kept: %s", all[0].Master())
	}
	if Find(all, "3") != 2 || Find(all, "gone") != 0 {
		t.Fatal("a concept is not found by its name")
	}
}

// A page comes from a session or from anywhere, so broken markup must end in a reason and never in a crash or an active file.
func TestParseSurvivesHostilePages(t *testing.T) {
	for _, page := range []string{
		"", "<svg", "plain text", "\x00\xff\xfe", "<svg data-logo>", `<svg data-logo="x" viewBox="0 0 1024 1024"><g data-layer="foreground"><path d="M`,
		strings.Repeat("<div>", 2000) + drawing("Deep", ground+mark),
		drawing("Nested", strings.Repeat("<g>", 2000)+ground),
		drawing("Broken path", front(`<path d="M0 0 banana" fill="#fff"/>`)),
		drawing("Out", front(`<p>out of the drawing</p>`)),
		drawing("Cycle", `<defs><g id="a"><use href="#a"/></g></defs>`+front(`<use href="#a"/>`)),
	} {
		for _, c := range Parse(page) {
			c = c.Check()
			if _, err := c.Export(); (err == nil) != (len(c.Ready()) > 0) {
				t.Errorf("%.60q: ready %v, export says %v", page, c.Ready(), err)
			}
		}
	}
	if n := len(Parse(strings.Repeat(drawing("Many", ground+mark), 200))); n != maxConcepts {
		t.Errorf("%d concepts of one page", n)
	}
	for _, body := range []string{
		`<script>alert(1)</script>`, `<rect width="9" height="9" onclick="alert(1)"/>`, `<a href="javascript:alert(1)"><rect width="9" height="9"/></a>`,
		`<foreignObject><iframe src="https://example.org"></iframe></foreignObject>`, `<use href="https://example.org/a.svg#x"/>`,
	} {
		c := one(t, drawing("Active", front(`<circle cx="512" cy="512" r="300" fill="#fff"/>`+body)))
		if len(c.Ready()) != 0 {
			t.Errorf("%s can be exported", body)
		}
		if m := string(c.Master()); strings.Contains(m, "alert") || strings.Contains(m, "example.org") {
			t.Errorf("%s is part of the picture: %s", body, m)
		}
	}
}

func TestChecksSayWhatIsWrong(t *testing.T) {
	for name, tc := range map[string]struct {
		svg   string
		want  Problem
		ready []Format
	}{
		"canvas":          {`<svg data-logo="x" viewBox="0 0 512 512">` + ground + mark + `</svg>`, BadCanvas, nil},
		"no canvas":       {`<svg data-logo="x">` + ground + mark + `</svg>`, BadCanvas, nil},
		"no background":   {drawing("x", mark), NoBackground, nil},
		"no foreground":   {drawing("x", ground), NoForeground, nil},
		"empty mark":      {drawing("x", front("<g/>")), NoForeground, nil},
		"loose shape":     {drawing("x", ground+mark+`<circle r="9"/>`), Loose, nil},
		"second ground":   {drawing("x", ground+ground+mark), Loose, nil},
		"filter":          {drawing("x", `<defs><filter id="f"><feGaussianBlur stdDeviation="9"/></filter></defs>`+ground+mark), Unsupported, nil},
		"filter use":      {drawing("x", front(`<circle cx="512" cy="512" r="300" filter="url(#f)"/>`)), Unsupported, nil},
		"mask":            {drawing("x", front(`<circle cx="512" cy="512" r="300" mask="url(#m)"/>`)), Unsupported, nil},
		"picture":         {drawing("x", front(`<image href="data:image/png;base64,AA=="/>`)), Unsupported, nil},
		"letters":         {drawing("x", front(`<text x="400" y="600">K</text>`)), Unsupported, nil},
		"script":          {drawing("x", front(`<script>1</script>`)), Unsupported, nil},
		"style sheet":     {drawing("x", `<style>.a{fill:red}</style>`+front(`<circle cx="512" cy="512" r="300"/>`)), Unsupported, nil},
		"class":           {drawing("x", front(`<circle class="a" cx="512" cy="512" r="300"/>`)), Unsupported, nil},
		"page colour":     {drawing("x", front(`<circle fill="currentColor" cx="512" cy="512" r="300"/>`)), Unsupported, nil},
		"remote paint":    {drawing("x", front(`<circle fill="url(https://example.org/#a)" cx="512" cy="512" r="300"/>`)), External, nil},
		"remote in style": {drawing("x", front(`<circle style="fill:url('//example.org/#a')" cx="512" cy="512" r="300"/>`)), External, nil},
		"lost paint":      {drawing("x", front(`<circle fill="url(#gone)" cx="512" cy="512" r="300"/>`)), Broken, nil},
		"transparent":     {drawing("x", `<g data-layer="background"><circle cx="512" cy="512" r="512" fill="#1f5f4a"/></g>`+mark), SeeThrough, []Format{MacOS, Windows}},
		"half opaque":     {drawing("x", `<g data-layer="background"><rect width="1024" height="1024" fill="#1f5f4a" opacity=".9"/></g>`+mark), SeeThrough, []Format{MacOS, Windows}},
		"at the edge":     {drawing("x", front(`<rect x="400" y="-10" width="200" height="600" fill="#fff"/>`)), Cut, nil},
		"in a corner":     {drawing("x", front(`<rect x="60" y="60" width="904" height="904" fill="#fff"/>`)), Cut, nil},
		"off centre":      {drawing("x", front(`<rect x="20" y="450" width="500" height="120" fill="#fff"/>`)), OutsideSafe, []Format{MacOS, IOS, Windows, Web}},
		"faint":           {drawing("x", front(`<circle cx="512" cy="512" r="300" fill="#276a54"/>`)), Faint, Formats},
		"hairline":        {drawing("x", front(`<circle cx="512" cy="512" r="300" fill="none" stroke="#fff" stroke-width="6"/>`)), Faint, Formats},
	} {
		t.Run(name, func(t *testing.T) {
			c := one(t, tc.svg)
			if !slices.ContainsFunc(c.Issues, func(i Issue) bool { return i.Problem == tc.want }) {
				t.Fatalf("issues %+v, want problem %d", c.Issues, tc.want)
			}
			if !slices.Equal(c.Ready(), tc.ready) {
				t.Fatalf("ready %v, want %v (%+v)", c.Ready(), tc.ready, c.Issues)
			}
		})
	}
	// A mark that fills the safe circle is as large as one may be.
	if c := one(t, drawing("x", front(`<circle cx="512" cy="512" r="466" fill="#fff"/>`))); len(c.Issues) != 0 {
		t.Errorf("the largest allowed mark: %+v", c.Issues)
	}
	if c := one(t, drawing("x", front(`<circle cx="512" cy="512" r="478" fill="#fff"/>`))); len(c.Issues) != 1 || c.Issues[0].Problem != OutsideSafe {
		t.Errorf("a mark over the safe circle: %+v", c.Issues)
	}
}

func unpack(t *testing.T, c Concept) map[string][]byte {
	t.Helper()
	data, err := c.Export()
	if err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string][]byte)
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		rc.Close()
		files[f.Name] = content
	}
	return files
}

func decodePNG(t *testing.T, files map[string][]byte, name string, side int) image.Image {
	t.Helper()
	m, err := png.Decode(bytes.NewReader(files[name]))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if m.Bounds() != image.Rect(0, 0, side, side) {
		t.Fatalf("%s is %v, want %d", name, m.Bounds(), side)
	}
	return m
}

func alpha(m image.Image, x, y int) uint8 {
	return color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA).A
}

func near(t *testing.T, what string, got color.Color, want color.NRGBA) {
	t.Helper()
	c := color.NRGBAModel.Convert(got).(color.NRGBA)
	for _, d := range []int{int(c.R) - int(want.R), int(c.G) - int(want.G), int(c.B) - int(want.B), int(c.A) - int(want.A)} {
		if d < -3 || d > 3 {
			t.Errorf("%s is %v, want %v", what, c, want)
			return
		}
	}
}

func TestExportedFilesDecode(t *testing.T) {
	green, white := color.NRGBA{0x1f, 0x5f, 0x4a, 0xff}, color.NRGBA{0xff, 0xff, 0xff, 0xff}
	c := one(t, drawing("Green Harbour!", ground+mark))
	files := unpack(t, c)
	want := []string{"logo.svg", "macos/AppIcon.icns", "ios/AppIcon-1024.png", "windows/app.ico", "web/favicon.ico", "web/favicon.svg", "web/apple-touch-icon.png", "android/res/mipmap-anydpi-v26/ic_launcher.xml"}
	for _, d := range androidDensities {
		want = append(want, "android/res/mipmap-"+d.name+"/ic_launcher_background.png", "android/res/mipmap-"+d.name+"/ic_launcher_foreground.png")
	}
	for _, name := range want {
		if len(files[name]) == 0 {
			t.Errorf("%s is missing", name)
		}
	}
	if len(files) != len(want) {
		t.Errorf("%d files, want %d", len(files), len(want))
	}
	if c.FileName() != "green-harbour-icons.zip" || (Concept{Name: "../"}).FileName() != "logo-icons.zip" {
		t.Errorf("file name %q", c.FileName())
	}

	t.Run("macOS", func(t *testing.T) {
		kinds, err := icns.Probe(bytes.NewReader(files["macos/AppIcon.icns"]))
		if err != nil || len(kinds) != len(macIcons) {
			t.Fatalf("%d entries: %v", len(kinds), err)
		}
		all, err := icns.DecodeAll(bytes.NewReader(files["macos/AppIcon.icns"]))
		if err != nil {
			t.Fatal(err)
		}
		var sides []int
		for _, m := range all {
			sides = append(sides, m.Bounds().Dx())
		}
		if want := []int{1024, 512, 512, 256, 256, 128, 64, 32}; !slices.Equal(sides, want) {
			t.Fatalf("sizes %v, want %v", sides, want)
		}
		m := all[0]
		// The content is the middle 824 of 1024.
		for _, at := range []image.Point{{98, 512}, {925, 512}, {512, 98}, {512, 925}, {0, 0}} {
			if a := alpha(m, at.X, at.Y); a != 0 {
				t.Errorf("the margin has alpha %d at %v", a, at)
			}
		}
		for _, at := range []image.Point{{101, 512}, {922, 512}, {512, 101}, {512, 922}} {
			near(t, "the content's edge", m.At(at.X, at.Y), green)
		}
		// The mark's radius of 300 is scaled with the content.
		near(t, "inside the mark", m.At(512+238, 512), white)
		near(t, "outside the mark", m.At(512+245, 512), green)
		// Along the diagonal a corner of radius 185.4 starts 185.4*(1-1/√2) in from the content's corner on each axis.
		in := 100 + 185.4*(1-1/math.Sqrt2)
		if a, b := alpha(m, int(in)-4, int(in)-4), alpha(m, int(in)+4, int(in)+4); a != 0 || b != 255 {
			t.Errorf("the corner has alpha %d outside and %d inside its radius", a, b)
		}
		for i := range 512 { // all four corners alike
			a := alpha(m, 100+i/2, 100+i/4)
			for _, b := range []uint8{alpha(m, 923-i/2, 100+i/4), alpha(m, 100+i/2, 923-i/4), alpha(m, 923-i/2, 923-i/4)} {
				if d := int(a) - int(b); d < -12 || d > 12 {
					t.Fatalf("corners differ at %d: %d and %d", i, a, b)
				}
			}
		}
	})
	t.Run("iOS", func(t *testing.T) {
		for name, side := range map[string]int{"ios/AppIcon-1024.png": 1024, "web/apple-touch-icon.png": 180} {
			m := decodePNG(t, files, name, side)
			// Colour type 2 has no alpha channel at all.
			if kind := files[name][25]; kind != 2 {
				t.Errorf("%s has PNG colour type %d", name, kind)
			}
			near(t, name+"'s corner", m.At(0, 0), green)
			near(t, name+"'s mark", m.At(side/2, side/2), white)
		}
	})
	t.Run("Android", func(t *testing.T) {
		type layer struct {
			Drawable string `xml:"http://schemas.android.com/apk/res/android drawable,attr"`
		}
		var icon struct {
			XMLName    xml.Name `xml:"adaptive-icon"`
			Background layer    `xml:"background"`
			Foreground layer    `xml:"foreground"`
		}
		if err := xml.Unmarshal(files["android/res/mipmap-anydpi-v26/ic_launcher.xml"], &icon); err != nil {
			t.Fatal(err)
		}
		if icon.Background.Drawable != "@mipmap/ic_launcher_background" || icon.Foreground.Drawable != "@mipmap/ic_launcher_foreground" {
			t.Fatalf("layers %+v", icon)
		}
		for _, d := range androidDensities {
			dir := "android/res/mipmap-" + d.name + "/"
			back, front := decodePNG(t, files, dir+"ic_launcher_background.png", d.side), decodePNG(t, files, dir+"ic_launcher_foreground.png", d.side)
			for y := range d.side {
				for x := range d.side {
					if alpha(back, x, y) != 255 {
						t.Fatalf("%s: the background is transparent at %d,%d", d.name, x, y)
					}
					r := math.Hypot(float64(x)+0.5-float64(d.side)/2, float64(y)+0.5-float64(d.side)/2)
					if alpha(front, x, y) != 0 && r > float64(d.side)*33/108+1 {
						t.Fatalf("%s: the mark leaves the safe zone at %d,%d", d.name, x, y)
					}
				}
			}
			near(t, "the background's middle", back.At(d.side/2, d.side/2), green)
			near(t, "the foreground's middle", front.At(d.side/2, d.side/2), white)
		}
		// 300 of the canvas are 200 of 1024 on the layer.
		front := decodePNG(t, files, "android/res/mipmap-xxxhdpi/ic_launcher_foreground.png", 432)
		if in, out := alpha(front, 216+82, 216), alpha(front, 216+86, 216); in != 255 || out != 0 {
			t.Errorf("the mark's edge: %d inside, %d outside", in, out)
		}
	})
	t.Run("ICO", func(t *testing.T) {
		for name, want := range map[string][]int{"windows/app.ico": {16, 20, 24, 32, 40, 48, 64, 128, 256}, "web/favicon.ico": {16, 32, 48}} {
			all, err := goico.DecodeAll(bytes.NewReader(files[name]))
			if err != nil {
				t.Fatal(name, err)
			}
			var sides []int
			for _, m := range all {
				side := m.Bounds().Dx()
				sides = append(sides, side)
				if a := alpha(m, 0, 0); a > 8 {
					t.Errorf("%s: the corner at %d has alpha %d", name, side, a)
				}
				near(t, name, m.At(side/2, side/2), white)
				near(t, name+"'s edge", m.At(side/2, 0), green)
			}
			slices.Sort(sides)
			if !slices.Equal(sides, want) {
				t.Errorf("%s has %v, want %v", name, sides, want)
			}
		}
	})
	t.Run("SVG", func(t *testing.T) {
		for name, corner := range map[string]uint8{"logo.svg": 255, "web/favicon.svg": 0} {
			m, err := svg.Rasterize(files[name], 512, 512)
			if err != nil {
				t.Fatal(name, err)
			}
			if a := m.RGBAAt(1, 1).A; a != corner {
				t.Errorf("%s has alpha %d in its corner, want %d", name, a, corner)
			}
			near(t, name, m.At(256, 256), white)
		}
	})
}

// Formats an error blocks are left out, and the others are still written.
func TestExportLeavesOutBlockedFormats(t *testing.T) {
	c := one(t, drawing("Off centre", front(`<rect x="20" y="450" width="500" height="120" fill="#fff"/>`)))
	for name := range unpack(t, c) {
		if strings.HasPrefix(name, "android/") {
			t.Errorf("%s was written", name)
		}
	}
	if _, err := one(t, drawing("x", mark)).Export(); err == nil {
		t.Error("a logo without a background was exported")
	}
}

// The layers may have clip paths of their own.
func TestLayersKeepTheirOwnClips(t *testing.T) {
	c := one(t, drawing("Clipped", `<defs><clipPath id="half" clipPathUnits="userSpaceOnUse"><rect x="0" y="0" width="512" height="1024"/></clipPath></defs>`+
		front(`<g clip-path="url(#half)"><circle cx="512" cy="512" r="300" fill="#ffffff"/></g>`)))
	if len(c.Issues) != 0 {
		t.Fatalf("%+v", c.Issues)
	}
	for name, source := range map[string][]byte{"master": c.Master(), "rounded": c.Rounded(), "mac": c.Mac(), "android": c.AndroidRound()} {
		m, err := svg.Rasterize(source, 256, 256)
		if err != nil {
			t.Fatal(name, err)
		}
		near(t, name+" left", m.At(100, 128), color.NRGBA{0xff, 0xff, 0xff, 0xff})
		near(t, name+" right", m.At(156, 128), color.NRGBA{0x1f, 0x5f, 0x4a, 0xff})
	}
}

func TestLuminanceLUTParity(t *testing.T) {
	for v := range 256 {
		s := float64(v) / 255
		var want float64
		if s <= 0.04045 {
			want = s / 12.92
		} else {
			want = math.Pow((s+0.055)/1.055, 2.4)
		}
		if got := srgbLinearLUT[v]; math.Abs(got-want) > 1e-15 {
			t.Fatalf("v=%d: got %g, want %g", v, got, want)
		}
	}
}

func TestHelpersParity(t *testing.T) {
	if !squareBox("0 0 1024 1024") || !squareBox("0, 0, 1024.0, 1024.0") {
		t.Fatal("valid viewBox rejected")
	}
	for _, bad := range []string{"", "0 0 1024", "0 0 1024 1024 0", "0 0 512 512", "0 0 1024 abc"} {
		if squareBox(bad) {
			t.Fatalf("invalid viewBox %q accepted", bad)
		}
	}
	if !external("URL('https://example.com/a')") || external("url(#local)") || external("URL( '#ok' )") {
		t.Fatal("external URL detection mismatch")
	}
	if !containsFoldASCII("fill: CurrentColor", "currentcolor") || !containsFoldASCII("VAR(--x)", "var(") {
		t.Fatal("case-insensitive attribute check mismatch")
	}
}

func TestRGBAToNRGBAInPlaceParity(t *testing.T) {
	samples := []color.RGBA{
		{0, 0, 0, 0},
		{255, 255, 255, 255},
		{10, 20, 30, 255},
		{1, 0, 1, 1},
		{64, 32, 127, 127},
		{100, 50, 128, 128},
		{200, 150, 254, 254},
	}
	m := image.NewRGBA(image.Rect(0, 0, len(samples), 1))
	for i, c := range samples {
		m.SetRGBA(i, 0, c)
	}
	got := rgbaToNRGBAInPlace(m)
	for i, c := range samples {
		want := color.NRGBAModel.Convert(c).(color.NRGBA)
		if g := got.NRGBAAt(i, 0); g != want {
			t.Fatalf("sample %v: got %v, want %v", c, g, want)
		}
	}
}

func TestEncodeFastPNGParity(t *testing.T) {
	opaqueImg := image.NewRGBA(image.Rect(0, 0, 37, 29))
	alphaImg := image.NewNRGBA(image.Rect(0, 0, 37, 29))
	for y := range 29 {
		for x := range 37 {
			opaqueImg.SetRGBA(x, y, color.RGBA{R: uint8(x * 7), G: uint8(y * 9), B: uint8((x + y) * 3), A: 0xff})
			a := uint8((x * y * 5) & 0xff)
			alphaImg.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 6), G: uint8(y * 8), B: uint8(x ^ y), A: a})
		}
	}

	rawOpaque, err := encodeFastPNG(opaqueImg.Pix, opaqueImg.Stride, 37, 29, true)
	if err != nil {
		t.Fatal(err)
	}
	if rawOpaque[25] != 2 {
		t.Fatalf("opaque PNG color type = %d, want 2", rawOpaque[25])
	}
	decOpaque, err := png.Decode(bytes.NewReader(rawOpaque))
	if err != nil {
		t.Fatal(err)
	}
	for y := range 29 {
		for x := range 37 {
			if decOpaque.At(x, y) != opaqueImg.At(x, y) {
				t.Fatalf("opaque pixel (%d,%d) mismatch: got %v want %v", x, y, decOpaque.At(x, y), opaqueImg.At(x, y))
			}
		}
	}

	rawAlpha, err := encodeFastPNG(alphaImg.Pix, alphaImg.Stride, 37, 29, false)
	if err != nil {
		t.Fatal(err)
	}
	if rawAlpha[25] != 6 {
		t.Fatalf("alpha PNG color type = %d, want 6", rawAlpha[25])
	}
	decAlpha, err := png.Decode(bytes.NewReader(rawAlpha))
	if err != nil {
		t.Fatal(err)
	}
	for y := range 29 {
		for x := range 37 {
			if decAlpha.At(x, y) != alphaImg.At(x, y) {
				t.Fatalf("alpha pixel (%d,%d) mismatch: got %v want %v", x, y, decAlpha.At(x, y), alphaImg.At(x, y))
			}
		}
	}
}

func TestExportZipStoreAndReuseSafety(t *testing.T) {
	c := one(t, drawing("Harbour", ground+mark))
	first, err := c.Export()
	if err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.File {
		wantMethod := zip.Deflate
		if strings.HasSuffix(f.Name, ".png") || strings.HasSuffix(f.Name, ".icns") {
			wantMethod = zip.Store
		}
		if f.Method != wantMethod {
			t.Errorf("%s: zip method = %d, want %d", f.Name, f.Method, wantMethod)
		}
	}

	// Repeated exports reuse pooled arenas and buffers; decoded payloads must stay valid and identical.
	second, err := c.Export()
	if err != nil {
		t.Fatal(err)
	}
	r2, err := zip.NewReader(bytes.NewReader(second), int64(len(second)))
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.File) != len(r.File) {
		t.Fatalf("file count mismatch: %d vs %d", len(r2.File), len(r.File))
	}
	for i := range r.File {
		if r.File[i].Name != r2.File[i].Name || r.File[i].CRC32 != r2.File[i].CRC32 {
			t.Fatalf("entry %s differed across repeated Export calls", r.File[i].Name)
		}
	}
}
