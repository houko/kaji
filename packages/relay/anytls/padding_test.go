//go:build !js

package anytls

import (
	"bytes"
	"testing"
)

func mustPadding(t *testing.T, text string) *padding {
	t.Helper()
	p, err := parsePadding(text)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// withoutWaste returns the frames in data except the waste that fills it up.
func withoutWaste(t *testing.T, data []byte) []byte {
	t.Helper()
	var out []byte
	for len(data) > 0 {
		if len(data) < headerSize {
			t.Fatalf("%d stray bytes", len(data))
		}
		end := headerSize + int(data[5])<<8 + int(data[6])
		if data[0] != cmdWaste {
			out = append(out, data[:end]...)
		}
		data = data[end:]
	}
	return out
}

func TestPaddingSplitsAndFills(t *testing.T) {
	p := mustPadding(t, "stop=4\n0=30-30\n1=100-100\n2=50-50,c,60-60,c,70-70\n3=9-9,80-80")
	sizes := func(n, payload int) []int {
		data := appendFrame(nil, cmdPSH, 1, bytes.Repeat([]byte{'x'}, payload-headerSize))
		var got []int
		var joined []byte
		for _, w := range p.split(n, data) {
			got = append(got, len(w))
			joined = append(joined, w...)
		}
		if !bytes.Equal(withoutWaste(t, joined), data) {
			t.Fatalf("packet %d of %d bytes lost data", n, payload)
		}
		return got
	}
	for _, c := range []struct {
		packet, payload int
		want            []int
	}{
		{1, 40, []int{100}},       // filled up
		{1, 100, []int{100}},      // exact
		{1, 95, []int{95}},        // no room for a waste header
		{1, 250, []int{100, 150}}, // the rest goes out in one piece
		{2, 40, []int{50}},        // stops at the check
		{2, 90, []int{50, 60}},    //
		{2, 200, []int{50, 60, 70, 20}},
		{3, 40, []int{9, 80}},
		{4, 40, []int{40}}, // after stop
	} {
		got := sizes(c.packet, c.payload)
		if len(got) != len(c.want) {
			t.Errorf("packet %d of %d bytes: %v, want %v", c.packet, c.payload, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("packet %d of %d bytes: %v, want %v", c.packet, c.payload, got, c.want)
				break
			}
		}
	}
	if n := p.authPadding(); n != 30 {
		t.Errorf("auth padding = %d", n)
	}
}

func TestInvalidPaddingIsRefused(t *testing.T) {
	for _, text := range []string{"", "1=100-200", "stop=x", "stop=2\n1=a-b", "stop=2\n1=5", "stop=2\n1=1-70000", "stop=2\n1=-5-5"} {
		if _, err := parsePadding(text); err == nil {
			t.Errorf("parsePadding(%q) succeeded", text)
		}
	}
	mustPadding(t, initialPadding)
}

func FuzzPadding(f *testing.F) {
	f.Add(initialPadding, 2, 300)
	f.Fuzz(func(t *testing.T, text string, n, size int) {
		p, err := parsePadding(text)
		if err != nil || size < 0 || size > maxPayload {
			return
		}
		data := appendFrame(nil, cmdPSH, 1, make([]byte, size))
		if len(p.packets[n]) > 64 {
			return
		}
		var joined []byte
		for _, w := range p.split(n, data) {
			joined = append(joined, w...)
		}
		if !bytes.Equal(withoutWaste(t, joined), data) {
			t.Fatal("lost data")
		}
	})
}
