package state

import (
	"math"
	"testing"
)

func TestWAVEncodeDecodeRoundTrip(t *testing.T) {
	in := make([]int16, 320)
	for i := range in {
		in[i] = int16(math.Sin(float64(i)*0.2) * 16000)
	}
	wav := encodeWAVPCM16(in, 16000)
	out, rate, ch, err := decodeWAVFloat32(wav)
	if err != nil {
		t.Fatalf("decodeWAVFloat32: %v", err)
	}
	if rate != 16000 || ch != 1 || len(out) != len(in) {
		t.Fatalf("unexpected wav meta: rate=%d ch=%d len=%d", rate, ch, len(out))
	}
	for i := range in {
		want := float32(in[i]) / 32768.0
		if math.Abs(float64(out[i]-want)) > 1e-4 {
			t.Fatalf("sample %d mismatch: got %f want %f", i, out[i], want)
		}
	}
}
