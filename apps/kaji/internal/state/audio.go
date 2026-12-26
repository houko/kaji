package state

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/yldm-ai/kaji/packages/protocol"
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

// StopAudioPlayback stops what is played or read aloud.
func (s *AppState) StopAudioPlayback() {
	s.mu.Lock()
	out, stopReading := s.audioOut, s.stopReading
	s.audioOut, s.stopReading = nil, nil
	s.mu.Unlock()
	if stopReading != nil {
		stopReading()
		s.Scope.StopSpeaking()
		s.ReadingAloud.Set("")
	}
	if out != nil {
		out.Close()
	}
	s.VoiceSpeaking.Set(false)
}

// PlayWAVBytes decodes a WAV buffer and plays it via NSGo's cross-platform audio.Output.
func (s *AppState) PlayWAVBytes(wav []byte) error {
	s.StopAudioPlayback()
	return s.playWAV(wav, func() { s.VoiceSpeaking.Set(false) })
}

// playWAV plays a WAV buffer and then runs done, unless it was stopped first.
func (s *AppState) playWAV(wav []byte, done func()) error {
	samples, rate, channels, err := decodeWAVFloat32(wav)
	if err != nil {
		return err
	}
	if len(samples) == 0 {
		done()
		return nil
	}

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
							played := s.audioOut == out
							if played {
								s.audioOut = nil
							}
							s.mu.Unlock()
							out.Close()
							if played {
								done()
							}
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
	if err := out.Start(); err != nil {
		s.StopAudioPlayback()
		return err
	}
	s.VoiceSpeaking.Set(true)
	return nil
}

// vadAction describes the outcome of processing one audio chunk through the VAD/Barge-In state machine.
type vadAction int

const (
	vadNone vadAction = iota
	vadBargeIn
	vadUtteranceComplete
)

// vadDetector implements real-time Voice Activity Detection (energy threshold + silence endpointing)
// and TTS Barge-In detection for hands-free continuous Voice Mode.
type vadDetector struct {
	speechThreshold  float32
	silenceThreshold float32
	bargeInThreshold float32
	silenceWindow    time.Duration

	bargeHits    int
	inSpeech     bool
	silenceStart time.Time
}

func newVADDetector() *vadDetector {
	return &vadDetector{
		speechThreshold:  0.035,
		silenceThreshold: 0.020,
		bargeInThreshold: 0.085,
		silenceWindow:    1200 * time.Millisecond,
	}
}

func (v *vadDetector) step(rms float32, now time.Time, aiSpeaking bool) vadAction {
	if aiSpeaking {
		if rms >= v.bargeInThreshold {
			v.bargeHits++
			if v.bargeHits >= 2 {
				v.bargeHits = 0
				v.inSpeech = true
				v.silenceStart = time.Time{}
				return vadBargeIn
			}
		} else {
			v.bargeHits = 0
		}
		return vadNone
	}

	v.bargeHits = 0
	if rms >= v.speechThreshold {
		v.inSpeech = true
		v.silenceStart = time.Time{}
		return vadNone
	}
	if v.inSpeech && rms <= v.silenceThreshold {
		if v.silenceStart.IsZero() {
			v.silenceStart = now
		} else if now.Sub(v.silenceStart) >= v.silenceWindow {
			v.inSpeech = false
			v.silenceStart = time.Time{}
			return vadUtteranceComplete
		}
	}
	return vadNone
}

// submitCapturedAudio uploads a whole utterance for one-shot transcription; used when the daemon cannot stream dictation.
func (s *AppState) submitCapturedAudio(draft *dictationDraft, captured []int16) {
	if len(captured) < 1600 { // < 0.1s
		s.finishUtteranceUI()
		return
	}
	cl := s.Client()
	if cl == nil {
		s.finishUtteranceUI()
		return
	}
	wav := encodeWAVPCM16(captured, 16000)
	b64 := base64.StdEncoding.EncodeToString(wav)
	site, _ := s.streamingSite()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		resp, err := cl.SpeechTranscribe(ctx, protocol.SpeechTranscribeRequest{
			AudioBase64: b64,
			MimeType:    "audio/wav",
			Site:        site,
		})
		s.Scope.Post(func() {
			s.finishTranscript(draft, resp.Text, err)
		})
	}()
}

// ToggleServerMicDictation records 16 kHz mono PCM from NSGo microphone.Capture with live RMS metering, streams it to the daemon's dictation session for partial transcripts (falling back to a one-shot upload when the daemon cannot stream), and in voice mode applies hands-free VAD endpointing and TTS barge-in.
func (s *AppState) ToggleServerMicDictation() {
	s.mu.Lock()
	active := s.micStream
	s.mu.Unlock()

	if active != nil {
		active.Stop()
		s.mu.Lock()
		s.micStream = nil
		s.micSamples = nil
		s.mu.Unlock()
		s.VoiceRecording.Set(false)
		s.VoiceLevel.Set(0)
		if s.endUtterance(true) {
			s.Speech.Phase.Set(VoicePhaseTranscribing)
		} else {
			s.VoiceLiveTranscript.Set("")
			s.Speech.Phase.Set(VoicePhaseIdle)
		}
		return
	}

	s.endUtterance(false)
	vad := newVADDetector()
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

		voiceMode := s.VoiceModeEnabled.GetUntracked()
		aiSpeaking := s.VoiceSpeaking.GetUntracked()
		action := vadNone
		if voiceMode {
			action = vad.step(rms, time.Now(), aiSpeaking)
		}

		if action == vadBargeIn {
			// User spoke over AI TTS: immediately interrupt playback and start a fresh utterance.
			s.endUtterance(false)
			s.currentUtterance(true).push(chunk)
			s.Scope.Post(func() {
				s.StopAudioPlayback()
				s.Speech.Phase.Set(VoicePhaseListening)
				s.VoiceLiveTranscript.Set("")
				s.VoiceLevel.Set(rms)
			})
			return
		}

		// While AI is speaking without barge-in, don't record echo.
		if voiceMode && aiSpeaking {
			s.Scope.Post(func() { s.VoiceLevel.Set(rms) })
			return
		}

		u := s.currentUtterance(true)
		u.push(chunk)
		if action == vadUtteranceComplete && u.sampleCount() >= 3200 {
			s.endUtterance(true)
			s.Scope.Post(func() { s.Speech.Phase.Set(VoicePhaseTranscribing) })
		}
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
	s.VoiceLiveTranscript.Set("")
	s.Speech.Phase.Set(VoicePhaseListening)
}
