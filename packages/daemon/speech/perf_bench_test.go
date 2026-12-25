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
