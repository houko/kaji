package state

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/yldm/kaji/pkg/protocol"
)

// decodeWAVFloat32 parses a RIFF/WAVE payload (PCM 16-bit or IEEE float 32-bit) into interleaved float32 samples in [-1, 1].
func decodeWAVFloat32(data []byte) ([]float32, int, int, error) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, 0, 0, errors.New("invalid WAV header")
	}
	var (
		audioFormat uint16
		channels    uint16
		sampleRate  uint32
		bitsPerSamp uint16
		pcmData     []byte
	)
	off := 12
	for off+8 <= len(data) {
		chunkID := string(data[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		off += 8
		if chunkSize < 0 || off+chunkSize > len(data) {
			chunkSize = len(data) - off
		}
		chunk := data[off : off+chunkSize]
		switch chunkID {
		case "fmt ":
			if len(chunk) >= 16 {
				audioFormat = binary.LittleEndian.Uint16(chunk[0:2])
				channels = binary.LittleEndian.Uint16(chunk[2:4])
				sampleRate = binary.LittleEndian.Uint32(chunk[4:8])
				bitsPerSamp = binary.LittleEndian.Uint16(chunk[14:16])
			}
		case "data":
			pcmData = chunk
		}
		off += chunkSize
		if chunkSize%2 == 1 && off < len(data) {
			off++
		}
	}
	if len(pcmData) == 0 || sampleRate == 0 || channels == 0 {
		return nil, 0, 0, errors.New("WAV missing fmt or data chunk")
	}
	ch := int(channels)
	if ch > 2 {
		ch = 2
	}
	switch {
	case audioFormat == 1 && bitsPerSamp == 16:
		n := len(pcmData) / 2
		out := make([]float32, n)
		for i := 0; i < n; i++ {
			v := int16(binary.LittleEndian.Uint16(pcmData[i*2 : i*2+2]))
			out[i] = float32(v) / 32768.0
		}
		return out, int(sampleRate), ch, nil
	case audioFormat == 3 && bitsPerSamp == 32:
		n := len(pcmData) / 4
		out := make([]float32, n)
		for i := 0; i < n; i++ {
			out[i] = math.Float32frombits(binary.LittleEndian.Uint32(pcmData[i*4 : i*4+4]))
		}
		return out, int(sampleRate), ch, nil
	default:
		return nil, 0, 0, errors.New("unsupported WAV sample format (expected 16-bit PCM or 32-bit float)")
	}
}

// encodeWAVPCM16 writes 16-bit mono PCM samples into a standard RIFF/WAVE byte buffer.
func encodeWAVPCM16(samples []int16, sampleRate int) []byte {
	dataSize := len(samples) * 2
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))           // PCM subchunk size
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))            // PCM format
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))            // mono
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))   // sample rate
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*2)) // byte rate
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))            // block align
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))           // bits per sample
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))
	for _, s := range samples {
		_ = binary.Write(buf, binary.LittleEndian, s)
	}
	return buf.Bytes()
}

// StopAudioPlayback closes any currently playing NSGo audio.Output stream.
func (s *AppState) StopAudioPlayback() {
	s.mu.Lock()
	out := s.audioOut
	s.audioOut = nil
	s.mu.Unlock()
	if out != nil {
		out.Close()
	}
	s.VoiceSpeaking.Set(false)
}

// PlayWAVBytes decodes a WAV buffer and plays it via NSGo's cross-platform audio.Output.
func (s *AppState) PlayWAVBytes(wav []byte) error {
	samples, rate, channels, err := decodeWAVFloat32(wav)
	if err != nil {
		return err
	}
	if len(samples) == 0 {
		return nil
	}
	s.StopAudioPlayback()
	s.VoiceSpeaking.Set(true)

	var pos atomic.Int64
	doneNotified := atomic.Bool{}
	total := int64(len(samples))

	var out *audio.Output
	out, err = audio.NewOutput(s.Scope, audio.OutputConfig{
		SampleRate: rate,
		Channels:   channels,
		Render: func(buf []float32) int {
			start := pos.Load()
			if start >= total {
				if doneNotified.CompareAndSwap(false, true) {
					go func() {
						time.Sleep(120 * time.Millisecond)
						s.Scope.Post(func() {
							s.mu.Lock()
							if s.audioOut == out {
								s.audioOut = nil
							}
							s.mu.Unlock()
							s.VoiceSpeaking.Set(false)
							out.Close()
						})
					}()
				}
				return 0
			}
			n := int(total - start)
			if n > len(buf) {
				n = len(buf)
			}
			copy(buf[:n], samples[start:start+int64(n)])
			pos.Add(int64(n))
			return n / channels
		},
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.audioOut = out
	s.mu.Unlock()
	return out.Start()
}

// ToggleServerMicDictation records 16 kHz mono PCM from NSGo microphone.Capture and sends WAV to the daemon Whisper STT RPC.
func (s *AppState) ToggleServerMicDictation() {
	s.mu.Lock()
	active := s.micStream
	s.mu.Unlock()

	if active != nil {
		active.Stop()
		s.mu.Lock()
		s.micStream = nil
		captured := append([]int16(nil), s.micSamples...)
		s.micSamples = nil
		s.mu.Unlock()
		s.VoiceRecording.Set(false)
		s.VoiceLevel.Set(0)
		s.VoiceLiveTranscript.Set("")

		if len(captured) < 1600 { // < 0.1s
			return
		}
		cl := s.Client()
		if cl == nil {
			return
		}
		wav := encodeWAVPCM16(captured, 16000)
		b64 := base64.StdEncoding.EncodeToString(wav)
		baseDraft := s.ComposerDraft.GetUntracked()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			resp, err := cl.SpeechTranscribe(ctx, protocol.SpeechTranscribeRequest{
				AudioBase64: b64,
				MimeType:    "audio/wav",
			})
			s.Scope.Post(func() {
				if err != nil {
					s.NotifyError(err.Error())
					return
				}
				txt := strings.TrimSpace(resp.Text)
				if txt == "" {
					return
				}
				combined := strings.TrimSpace(baseDraft + " " + txt)
				s.ComposerDraft.Set(combined)
				if s.VoiceModeEnabled.GetUntracked() {
					s.SendPrompt(combined)
				}
			})
		}()
		return
	}

	s.mu.Lock()
	s.micSamples = s.micSamples[:0]
	s.mu.Unlock()

	stream, err := microphone.Capture(16000, func(chunk []int16) {
		if s.VoiceMuted.GetUntracked() {
			s.Scope.Post(func() { s.VoiceLevel.Set(0) })
			return
		}
		var sumSq float64
		for _, v := range chunk {
			f := float64(v) / 32768.0
			sumSq += f * f
		}
		var rms float32
		if len(chunk) > 0 {
			rms = float32(math.Sqrt(sumSq / float64(len(chunk))))
			if rms > 1 {
				rms = 1
			}
		}
		s.mu.Lock()
		// Cap at ~60 seconds of 16 kHz mono PCM to keep memory bounded.
		if len(s.micSamples) < 16000*60 {
			s.micSamples = append(s.micSamples, chunk...)
		}
		s.mu.Unlock()
		s.Scope.Post(func() { s.VoiceLevel.Set(rms) })
	})
	if err != nil {
		s.NotifyError(err.Error())
		return
	}
	s.mu.Lock()
	s.micStream = stream
	s.mu.Unlock()
	s.VoiceRecording.Set(true)
	s.VoiceLiveTranscript.Set("Recording (Whisper STT)…")
}
