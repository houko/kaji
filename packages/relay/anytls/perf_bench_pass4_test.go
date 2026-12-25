//go:build !js

package anytls

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestPaddingWriteSplitParity(t *testing.T) {
	p := mustPadding(t, "stop=4\n0=30-30\n1=100-100\n2=50-50,c,60-60,c,70-70\n3=9-9,80-80")
	var scratch []byte
	for _, tc := range []struct{ packet, payload int }{
		{1, 40}, {1, 100}, {1, 95}, {1, 250},
		{2, 40}, {2, 90}, {2, 200},
		{3, 40}, {4, 40},
	} {
		data := appendFrame(nil, cmdPSH, 1, bytes.Repeat([]byte{'x'}, tc.payload-headerSize))
		wantPieces := p.split(tc.packet, data)
		var gotPieces [][]byte
		err := p.writeSplit(tc.packet, data, &scratch, func(b []byte) error {
			cp := append([]byte(nil), b...)
			gotPieces = append(gotPieces, cp)
			return nil
		})
		if err != nil {
			t.Fatalf("packet %d payload %d: %v", tc.packet, tc.payload, err)
		}
		if len(gotPieces) != len(wantPieces) {
			t.Fatalf("packet %d payload %d: got %d pieces, want %d", tc.packet, tc.payload, len(gotPieces), len(wantPieces))
		}
		for i := range wantPieces {
			if !bytes.Equal(gotPieces[i], wantPieces[i]) {
				t.Fatalf("packet %d payload %d piece %d mismatch", tc.packet, tc.payload, i)
			}
		}
	}
}

func TestSocksAddressFormats(t *testing.T) {
	v4, err := socksAddress("127.0.0.1:6767")
	if err != nil || len(v4) != 7 || v4[0] != 1 || binary.BigEndian.Uint16(v4[5:7]) != 6767 {
		t.Fatalf("ipv4 socksAddress = %x, %v", v4, err)
	}
	v6, err := socksAddress("[2001:db8::1]:443")
	if err != nil || len(v6) != 19 || v6[0] != 4 || binary.BigEndian.Uint16(v6[17:19]) != 443 {
		t.Fatalf("ipv6 socksAddress = %x, %v", v6, err)
	}
	dom, err := socksAddress("box.lan:7000")
	if err != nil || len(dom) != 4+len("box.lan") || dom[0] != 3 || dom[1] != byte(len("box.lan")) || binary.BigEndian.Uint16(dom[2+len("box.lan"):]) != 7000 {
		t.Fatalf("domain socksAddress = %x, %v", dom, err)
	}
}

func BenchmarkPaddingWriteSplit_Padded(b *testing.B) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		b.Fatal(err)
	}
	data := make([]byte, 200)
	var scratch []byte
	discard := func([]byte) error { return nil }
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := pad.writeSplit(2, data, &scratch, discard); err != nil {
			b.Fatal(err)
		}
	}
}
