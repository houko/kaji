package browserauto

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestParseSnapshotRendersAriaYAML(t *testing.T) {
	raw := `{"marker":"__KAJI_ARIA_SNAPSHOT__","url":"http://localhost:3000/","title":"Demo","truncated":false,
	"root":{"kind":"role","role":"document","name":"Demo","attributes":[],"children":[
	  {"kind":"role","role":"heading","name":"Welcome","attributes":["level=1"],"children":[{"kind":"text","text":"Welcome"}]},
	  {"kind":"group","children":[{"kind":"role","role":"button","name":"Sign in","attributes":[],"ref":"@e1","children":[]}]},
	  {"kind":"role","role":"textbox","name":"Email","attributes":[],"ref":"@e2","children":[]}
	]},
	"refs":[{"ref":"@e1","fingerprint":{"role":"button","name":"Sign in","tagName":"button","type":"","ariaLabel":""}},
	        {"ref":"@e2","fingerprint":{"role":"textbox","name":"Email","tagName":"input","type":"email","ariaLabel":""}}],
	"stats":{"nodeCount":7,"refCount":2,"textLength":0,"iframeCount":0,"maxDepth":3}}`
	snap, err := ParseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`- document "Demo"`,
		`  - heading "Welcome" [level=1]`,
		`    - text: "Welcome"`,
		`  - button "Sign in" [ref=@e1]`,
		`  - textbox "Email" [ref=@e2]`,
	}, "\n")
	if snap.Text != want {
		t.Fatalf("rendered snapshot mismatch:\n%s\nwant:\n%s", snap.Text, want)
	}
	if snap.RefCount != 2 || snap.NodeCount != 7 || snap.Truncated || snap.Title != "Demo" {
		t.Fatalf("unexpected stats %+v", snap)
	}

	var store RefStore
	store.Set("tab", snap.Refs)
	expr, ok := store.ResolveExpression("tab", "@e2")
	if !ok || !strings.Contains(expr, `"@e2"`) || !strings.Contains(expr, `"tagName":"input"`) {
		t.Fatalf("bad resolve expression %q", expr)
	}
	if _, ok := store.ResolveExpression("tab", "@e9"); ok {
		t.Fatal("unknown ref must not resolve")
	}
	store.Clear("tab")
	if _, ok := store.ResolveExpression("tab", "@e1"); ok {
		t.Fatal("cleared tab must not resolve refs")
	}
}

func TestParseSnapshotRejectsForeignResult(t *testing.T) {
	if _, err := ParseSnapshot(`{"marker":"other"}`); err == nil {
		t.Fatal("expected marker error")
	}
	if _, err := ParseSnapshot(`"not an object"`); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestParseSnapshotFastMatchesSlow(t *testing.T) {
	cases := []string{
		`{"marker":"__KAJI_ARIA_SNAPSHOT__","url":"http://localhost/","title":"Title \"quoted\" & <tag>","truncated":false,"root":{"kind":"role","role":"document","name":"Title \"quoted\" & <tag>","attributes":[],"children":[{"kind":"role","role":"button","name":"Say \"hi\"\nnow","attributes":["pressed=false"],"children":[{"kind":"text","text":"Line 1\t\\Line 2"}],"ref":"@e1","fingerprint":{"role":"button","name":"Say \"hi\"\nnow","tagName":"button","type":"","ariaLabel":""}},{"kind":"group","children":[{"kind":"role","role":"","name":"","attributes":null,"children":null,"ref":"@e2"}]}]},"refs":[{"ref":"@e1","fingerprint":{"role":"button","name":"Say \"hi\"\nnow","tagName":"button","type":"","ariaLabel":""}},{"ref":"@e2","fingerprint":{"role":"generic","name":"","tagName":"div","type":"","ariaLabel":"a\\b"}}],"stats":{"nodeCount":5,"refCount":2,"textLength":0,"iframeCount":1,"maxDepth":4}}`,
		`{"stats":{"nodeCount":1,"iframeCount":0,"maxDepth":1},"marker":"__KAJI_ARIA_SNAPSHOT__","truncated":true,"refs":null}`,
		`{"marker":"__KAJI_ARIA_SNAPSHOT__","root":{"kind":"group","children":[]},"refs":[]}`,
		`{"marker":"__KAJI_ARIA_SNAPSHOT__","url":"https://x.test","title":"Emoji 🚀","root":{"kind":"role","role":"document","name":"Emoji \uD83D\uDE80","children":[{"kind":"text","text":"hello \u003cworld\u003e"}]},"refs":[],"stats":{"nodeCount":2,"iframeCount":0,"maxDepth":2}}`,
	}
	for i, raw := range cases {
		fast, ok, err := parseSnapshotFast(raw)
		if !ok {
			t.Fatalf("case %d: expected fast path hit", i)
		}
		slow, slowErr := parseSnapshotSlow(raw)
		if (err != nil) != (slowErr != nil) {
			t.Fatalf("case %d: err mismatch fast=%v slow=%v", i, err, slowErr)
		}
		if err != nil {
			continue
		}
		if fast.URL != slow.URL || fast.Title != slow.Title || fast.Text != slow.Text ||
			fast.Truncated != slow.Truncated || fast.NodeCount != slow.NodeCount ||
			fast.RefCount != slow.RefCount || fast.IframeCount != slow.IframeCount ||
			fast.MaxDepth != slow.MaxDepth || len(fast.Refs) != len(slow.Refs) {
			t.Fatalf("case %d: mismatch:\nfast=%+v\nslow=%+v", i, fast, slow)
		}
		for k, v := range slow.Refs {
			if fast.Refs[k] != v {
				t.Fatalf("case %d: ref %q mismatch fast=%+v slow=%+v", i, k, fast.Refs[k], v)
			}
		}
	}
}

func TestCapRenderedMarksTruncation(t *testing.T) {
	text, truncated := capRendered("- document", true)
	if !truncated || !strings.HasSuffix(text, truncationMarker) {
		t.Fatalf("already-truncated snapshot should end with the marker: %q", text)
	}
	long := strings.Repeat("- text: \"abcdefghij\"\n", 6000)
	text, truncated = capRendered(long, false)
	if !truncated || len(text) > maxRenderedTextLength || !strings.HasSuffix(text, truncationMarker) {
		t.Fatalf("long snapshot not capped: len=%d", len(text))
	}
}

func TestFullPageOffsets(t *testing.T) {
	offsets, truncated := FullPageOffsets(500, 800)
	if len(offsets) != 1 || truncated {
		t.Fatalf("short page: %v %v", offsets, truncated)
	}
	offsets, truncated = FullPageOffsets(2000, 800)
	if truncated || len(offsets) != 3 || offsets[0] != 0 || offsets[1] != 800 || offsets[2] != 1200 {
		t.Fatalf("tall page offsets: %v", offsets)
	}
	offsets, truncated = FullPageOffsets(800*40, 800)
	if !truncated || len(offsets) != MaxFullPageSegments {
		t.Fatalf("very tall page should be capped: %d %v", len(offsets), truncated)
	}
}

func solidPNG(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStitchPNG(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	// Captures at 2x: a 100 CSS px viewport is 200 device pixels; the page is 150 CSS px.
	data, w, h, err := StitchPNG([]Segment{{PNG: solidPNG(t, 40, 200, red), OffsetY: 0}, {PNG: solidPNG(t, 40, 200, blue), OffsetY: 50}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if w != 40 || h != 300 {
		t.Fatalf("stitched size %dx%d, want 40x300", w, h)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := img.At(10, 50).RGBA(); r>>8 != 255 {
		t.Fatal("top should come from the first frame")
	}
	if _, _, b, _ := img.At(10, 250).RGBA(); b>>8 != 255 {
		t.Fatal("bottom should come from the last frame")
	}
	if pw, ph, err := PNGSize(data); err != nil || pw != 40 || ph != 300 {
		t.Fatalf("PNGSize = %d %d %v", pw, ph, err)
	}
}

func TestStitchPNGWithinDropsBottomFramesToFitBudget(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	segments := []Segment{
		{PNG: solidPNG(t, 40, 100, red), OffsetY: 0},
		{PNG: solidPNG(t, 40, 100, red), OffsetY: 100},
		{PNG: solidPNG(t, 40, 100, red), OffsetY: 200},
		{PNG: solidPNG(t, 40, 100, red), OffsetY: 300},
	}
	full, _, h, dropped, err := StitchPNGWithin(segments, 100, 1<<20)
	if err != nil || dropped || h != 400 {
		t.Fatalf("whole page should fit: h=%d dropped=%v err=%v", h, dropped, err)
	}
	half, _, _, err := StitchPNG(segments[:2], 100)
	if err != nil {
		t.Fatal(err)
	}
	data, _, h, dropped, err := StitchPNGWithin(segments, 100, len(half))
	if err != nil || !dropped || h != 200 || len(data) > len(half) || len(data) >= len(full) {
		t.Fatalf("over budget should keep the top half: h=%d dropped=%v err=%v", h, dropped, err)
	}
	if _, _, _, _, err := StitchPNGWithin(segments, 100, 10); err == nil {
		t.Fatal("a single frame over budget must fail instead of sending an oversized frame")
	}
	if _, _, _, _, err := StitchPNGWithin(nil, 100, 1<<20); err == nil {
		t.Fatal("no frames must fail")
	}
}

func TestBoundEvaluateJSON(t *testing.T) {
	s, truncated := BoundEvaluateJSON(`{"a":1}`)
	if truncated || s != `{"a":1}` {
		t.Fatal("small results stay whole")
	}
	s, truncated = BoundEvaluateJSON(strings.Repeat("日", 40_000))
	if !truncated || len(s) > maxEvaluateResultBytes || !strings.HasPrefix(s, "日") || strings.ContainsRune(s, '�') {
		t.Fatalf("large result not cut on a rune boundary: len=%d", len(s))
	}
}

func TestScriptsEmbedArguments(t *testing.T) {
	if s := FillScript("null", `a"b`); !strings.Contains(s, `"a\"b"`) {
		t.Fatal("fill value must be JSON-quoted")
	}
	if s := SyntheticClickScript("null", 1, 2, "right", true, []string{"Shift"}); !strings.Contains(s, "button: 2") || !strings.Contains(s, "shiftKey: true") || !strings.Contains(s, "if (true)") {
		t.Fatalf("click script missing options: %s", s)
	}
	if s := ParseDialogs(`[{"type":"confirm","message":"Sure?","action":"dismissed","timestamp":1}]`); len(s) != 1 || s[0].Action != "dismissed" {
		t.Fatalf("dialogs not parsed: %+v", s)
	}
}

func TestCropPNGWithinKeepsTheTopToFitBudget(t *testing.T) {
	// A noisy page compresses poorly, so its top half makes a smaller PNG than the whole.
	img := image.NewRGBA(image.Rect(0, 0, 64, 400))
	seed := uint32(1)
	for i := range img.Pix {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = uint8(seed >> 24)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	encode := func(m image.Image) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, m); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	full, half := encode(img), encode(img.SubImage(image.Rect(0, 0, 64, 200)))
	if len(half) >= len(full) {
		t.Fatalf("the top half is %d bytes, the whole %d", len(half), len(full))
	}
	same, w, h, cropped, err := CropPNGWithin(full, len(full))
	if err != nil || cropped || w != 64 || h != 400 || !bytes.Equal(same, full) {
		t.Fatalf("a page within the budget changed: %dx%d cropped %v: %v", w, h, cropped, err)
	}
	data, w, h, cropped, err := CropPNGWithin(full, len(half))
	if err != nil || !cropped || w != 64 || h != 200 || !bytes.Equal(data, half) {
		t.Fatalf("crop = %dx%d, %d bytes, cropped %v: %v", w, h, len(data), cropped, err)
	}
	if _, _, _, _, err := CropPNGWithin(full, 10); err == nil {
		t.Fatal("a budget no row fits should fail")
	}
}
