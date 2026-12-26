//go:build !js

package speech

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkResampler48kTo16k(b *testing.B) {
	chunks := make([][]int16, 50)
	for i := range chunks {
		chunks[i] = tone(960, 0.4)
	}
	b.SetBytes(int64(50 * 960 * 2))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := newPCM16Resampler(48000, 16000)
		for _, ch := range chunks {
			_ = r.process(ch)
		}
	}
}

func BenchmarkEncodeWAV16_15s(b *testing.B) {
	samples := tone(16000*15, 0.5)
	b.SetBytes(int64(len(samples) * 2))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = encodeWAV16(samples, 16000)
	}
}

func BenchmarkDecodeWAVPCM16Mono_15s(b *testing.B) {
	wav := encodeWAV16(tone(16000*15, 0.5), 16000)
	b.SetBytes(int64(len(wav)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := DecodeWAVPCM16(wav); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParsePCMRate(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if got := parsePCMRate("audio/pcm;rate=48000;bits=16", 16000); got != 48000 {
			b.Fatalf("got %d", got)
		}
	}
}

func BenchmarkDictationStream48kChunks(b *testing.B) {
	// Pre-encode 50 x 100ms chunks at 48kHz (5 seconds of audio).
	const numChunks = 50
	rawSamples := tone(4800, 0.4)
	rawBytes := make([]byte, len(rawSamples)*2)
	for i, v := range rawSamples {
		binary.LittleEndian.PutUint16(rawBytes[i*2:], uint16(v))
	}
	encoded := base64.StdEncoding.EncodeToString(rawBytes)
	const format = "audio/pcm;rate=48000;bits=16"

	b.SetBytes(int64(numChunks * len(rawBytes)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		done := make(chan struct{})
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) {
			return "ok", nil
		}, "")
		m.SilenceCommit = 0
		m.AutoCommit = 0
		_, err := m.Start("bench", protocol.DictationStartRequest{DictationID: "d", Format: format}, func(ev protocol.DictationStreamEvent) {
			if ev.Kind == protocol.DictationEventFinal {
				close(done)
			}
		})
		if err != nil {
			b.Fatal(err)
		}
		for seq := 0; seq < numChunks; seq++ {
			m.Chunk(protocol.DictationChunkMessage{
				DictationID: "d",
				Seq:         seq,
				AudioBase64: encoded,
				Format:      format,
			})
		}
		if _, err := m.Finish(protocol.DictationFinishRequest{DictationID: "d", FinalSeq: numChunks - 1}); err != nil {
			b.Fatal(err)
		}
		<-done
	}
}

func BenchmarkResampler44kTo16k(b *testing.B) {
	chunks := make([][]int16, 50)
	for i := range chunks {
		chunks[i] = tone(882, 0.4)
	}
	b.SetBytes(int64(50 * 882 * 2))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := newPCM16Resampler(44100, 16000)
		var out []int16
		for _, ch := range chunks {
			out, _ = r.appendWithPeak(out, ch)
		}
	}
}

func TestAppendWithPeakParity(t *testing.T) {
	for _, rate := range []int{48000, 44100, 32000} {
		chunks := [][]int16{tone(960, 0.35), tone(960, 0.8), tone(960, 0.1)}
		rRef := newPCM16Resampler(rate, 16000)
		rFast := newPCM16Resampler(rate, 16000)
		var fastAll []int16
		for ci, ch := range chunks {
			ref := rRef.process(ch)
			prevLen := len(fastAll)
			var gotPeak int
			fastAll, gotPeak = rFast.appendWithPeak(fastAll, ch)
			got := fastAll[prevLen:]
			if len(got) != len(ref) {
				t.Fatalf("rate=%d chunk=%d: len=%d want=%d", rate, ci, len(got), len(ref))
			}
			for i := range ref {
				if got[i] != ref[i] {
					t.Fatalf("rate=%d chunk=%d idx=%d: got=%d want=%d", rate, ci, i, got[i], ref[i])
				}
			}
			if wantPeak := peakAbs(ref); gotPeak != wantPeak {
				t.Fatalf("rate=%d chunk=%d peak: got=%d want=%d", rate, ci, gotPeak, wantPeak)
			}
		}
	}
}

func TestParsePCMRateEdgeCases(t *testing.T) {
	cases := []struct {
		format string
		want   int
	}{
		{"audio/pcm;rate=48000;bits=16", 48000},
		{"audio/pcm;bits=16; RATE = 24000 ", 24000},
		{"rate=8000", 8000},
		{"audio/pcm;myrate=48000;rate=32000", 32000},
		{"audio/pcm;myrate=48000", 16000},
		{"audio/pcm;rate=0", 16000},
		{"audio/pcm;rate=abc", 16000},
		{"audio/pcm;rate=999999999999999999999999", 16000},
		{"audio/pcm;rate=48000hz", 16000},
		{"", 16000},
	}
	for _, tc := range cases {
		if got := parsePCMRate(tc.format, 16000); got != tc.want {
			t.Errorf("parsePCMRate(%q) = %d, want %d", tc.format, got, tc.want)
		}
	}
}

func TestScalePCM16SampleExhaustive(t *testing.T) {
	for v := -32768; v <= 32767; v++ {
		s := int16(v)
		got := scalePCM16Sample(s)
		want := s
		if s > 16384 {
			want = s - 1
		} else if s < -16384 {
			want = s + 1
		}
		if got != want {
			t.Fatalf("scalePCM16Sample(%d) = %d, want %d", s, got, want)
		}
	}
}
