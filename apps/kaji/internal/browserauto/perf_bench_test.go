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
