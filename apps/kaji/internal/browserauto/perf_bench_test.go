package browserauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"testing"
)

func makeBenchmarkSnapshotJSON(groups, childrenPerGroup int) string {
	type refEntry struct {
		Ref         string      `json:"ref"`
		Fingerprint Fingerprint `json:"fingerprint"`
	}
	root := snapshotNode{
		Kind: "role",
		Role: "document",
		Name: "Kaji Dashboard — Workspace Overview",
	}
	var refs []refEntry
	refID := 0
	for g := 0; g < groups; g++ {
		sec := snapshotNode{
			Kind:       "role",
			Role:       "region",
			Name:       fmt.Sprintf("Section %d", g+1),
			Attributes: []string{"expanded=true"},
		}
		for c := 0; c < childrenPerGroup; c++ {
			refID++
			ref := fmt.Sprintf("@e%d", refID)
			btn := snapshotNode{
				Kind:       "role",
				Role:       "button",
				Name:       fmt.Sprintf("Action %d-%d", g+1, c+1),
				Attributes: []string{"pressed=false"},
				Ref:        ref,
				Children: []snapshotNode{
					{Kind: "text", Text: fmt.Sprintf("Click to open item %d in section %d", c+1, g+1)},
				},
			}
			sec.Children = append(sec.Children, snapshotNode{
				Kind:     "group",
				Children: []snapshotNode{btn},
			})
			refs = append(refs, refEntry{
				Ref: ref,
				Fingerprint: Fingerprint{
					Role:    "button",
					Name:    btn.Name,
					TagName: "button",
				},
			})
		}
		root.Children = append(root.Children, sec)
	}
	payload := map[string]any{
		"marker":    snapshotMarker,
		"url":       "http://localhost:3000/dashboard",
		"title":     "Kaji Dashboard",
		"root":      root,
		"refs":      refs,
		"truncated": false,
		"stats": map[string]int{
			"nodeCount":   1 + groups*(1+childrenPerGroup*3),
			"iframeCount": 0,
			"maxDepth":    5,
		},
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

func makeNoisyPNG(b *testing.B, w, h int, seed uint32) []byte {
	b.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = uint8(seed >> 24)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	return buf.Bytes()
}

func BenchmarkParseSnapshot(b *testing.B) {
	raw := makeBenchmarkSnapshotJSON(25, 8)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := ParseSnapshot(raw)
		if err != nil || snap.RefCount == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkStitchPNG(b *testing.B) {
	segs := make([]Segment, 6)
	for i := range segs {
		segs[i] = Segment{
			PNG:     makeNoisyPNG(b, 320, 200, uint32(i+1)),
			OffsetY: float64(i * 200),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, err := StitchPNG(segs, 200)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStitchPNGWithin(b *testing.B) {
	segs := make([]Segment, 8)
	for i := range segs {
		segs[i] = Segment{
			PNG:     makeNoisyPNG(b, 200, 150, uint32(i+11)),
			OffsetY: float64(i * 150),
		}
	}
	two, _, _, err := StitchPNG(segs[:2], 150)
	if err != nil {
		b.Fatal(err)
	}
	budget := len(two) + 128
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, dropped, err := StitchPNGWithin(segs, 150, budget)
		if err != nil || !dropped {
			b.Fatalf("dropped=%v err=%v", dropped, err)
		}
	}
}

func BenchmarkCropPNGWithin(b *testing.B) {
	full := makeNoisyPNG(b, 160, 480, 99)
	budget := len(full) / 3
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, cropped, err := CropPNGWithin(full, budget)
		if err != nil || !cropped {
			b.Fatalf("cropped=%v err=%v", cropped, err)
		}
	}
}

func TestStitchPNGNRGBAPath(t *testing.T) {
	makeAlphaPNG := func(w, h int, r, g, b, a uint8) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = r, g, b, a
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	segs := []Segment{
		{PNG: makeAlphaPNG(32, 16, 200, 40, 20, 128), OffsetY: 0},
		{PNG: makeAlphaPNG(32, 16, 20, 180, 220, 128), OffsetY: 16},
	}
	out, w, h, err := StitchPNG(segs, 16)
	if err != nil {
		t.Fatal(err)
	}
	if w != 32 || h != 32 {
		t.Fatalf("got %dx%d, want 32x32", w, h)
	}
	decoded, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	top, ok := decoded.(*image.NRGBA)
	if !ok {
		t.Fatalf("expected *image.NRGBA, got %T", decoded)
	}
	if got := top.NRGBAAt(0, 0); got.R != 200 || got.G != 40 || got.B != 20 || got.A != 128 {
		t.Fatalf("top pixel mismatch: %+v", got)
	}
	if got := top.NRGBAAt(0, 20); got.R != 20 || got.G != 180 || got.B != 220 || got.A != 128 {
		t.Fatalf("bottom pixel mismatch: %+v", got)
	}
}

func TestStitchPNGWithinNRGBAPath(t *testing.T) {
	makeAlphaPNG := func(w, h int, seed uint32) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range img.Pix {
			seed = seed*1664525 + 1013904223
			img.Pix[i] = uint8(seed >> 24)
			if i%4 == 3 {
				img.Pix[i] = 180
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	segs := make([]Segment, 4)
	for i := range segs {
		segs[i] = Segment{PNG: makeAlphaPNG(64, 48, uint32(i+1)), OffsetY: float64(i * 48)}
	}
	two, _, _, err := StitchPNG(segs[:2], 48)
	if err != nil {
		t.Fatal(err)
	}
	out, w, h, dropped, err := StitchPNGWithin(segs, 48, len(two)+256)
	if err != nil || !dropped || w != 64 || h != 96 {
		t.Fatalf("got w=%d h=%d dropped=%v err=%v", w, h, dropped, err)
	}
	decoded, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded.(*image.NRGBA); !ok {
		t.Fatalf("expected *image.NRGBA, got %T", decoded)
	}
}

func TestSnapshotParseStringSWAREdgeCases(t *testing.T) {
	// Verify SWAR string scanning across 8-byte alignments, escapes, UTF-8, and invalid control chars.
	for n := 0; n <= 24; n++ {
		plain := `"` + string(bytes.Repeat([]byte{'a'}, n)) + `"`
		p := snapshotParser{s: plain}
		got, ok := p.parseString()
		if !ok || len(got) != n || p.pos != len(plain) {
			t.Fatalf("plain len=%d: got=%q ok=%v pos=%d", n, got, ok, p.pos)
		}
		// Control char at every offset must be rejected.
		for pos := 0; pos < n; pos++ {
			b := bytes.Repeat([]byte{'a'}, n)
			b[pos] = 0x1f
			p := snapshotParser{s: `"` + string(b) + `"`}
			if _, ok := p.parseString(); ok {
				t.Fatalf("control byte at %d/%d should fail", pos, n)
			}
		}
	}
	for raw, want := range map[string]string{
		`"hello \"world\""`:            `hello "world"`,
		`"line1\nline2\t\\end"`:        "line1\nline2\t\\end",
		`"abcdefgh\"ijklmno\\pqrstuv"`: "abcdefgh\"ijklmno\\pqrstuv",
		`"日本語テスト — Kaji"`:             "日本語テスト — Kaji",
	} {
		p := snapshotParser{s: raw}
		got, ok := p.parseString()
		if !ok || got != want || p.pos != len(raw) {
			t.Fatalf("parseString(%s) = (%q, %v, pos=%d), want %q", raw, got, ok, p.pos, want)
		}
	}
}
