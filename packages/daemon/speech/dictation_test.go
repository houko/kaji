//go:build !js

package speech

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type eventLog struct {
	mu     sync.Mutex
	events []protocol.DictationStreamEvent
	ch     chan protocol.DictationStreamEvent
}

func newEventLog() *eventLog {
	return &eventLog{ch: make(chan protocol.DictationStreamEvent, 256)}
}

func (l *eventLog) emit(ev protocol.DictationStreamEvent) {
	l.mu.Lock()
	l.events = append(l.events, ev)
	l.mu.Unlock()
	l.ch <- ev
}

func (l *eventLog) waitKind(t *testing.T, kind string) protocol.DictationStreamEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-l.ch:
			if ev.Kind == kind {
				return ev
			}
			if ev.Kind == protocol.DictationEventError && kind != protocol.DictationEventError {
				t.Fatalf("unexpected error event: %+v", ev)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s event", kind)
		}
	}
}

func (l *eventLog) kinds() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.events))
	for _, ev := range l.events {
		out = append(out, ev.Kind)
	}
	return out
}

func tone(n int, amp float64) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(amp * 32767 * math.Sin(2*math.Pi*440*float64(i)/16000))
	}
	return out
}

func chunkMsg(id string, seq int, samples []int16) protocol.DictationChunkMessage {
	raw := make([]byte, len(samples)*2)
	for i, v := range samples {
		binary.LittleEndian.PutUint16(raw[i*2:], uint16(v))
	}
	return protocol.DictationChunkMessage{DictationID: id, Seq: seq, AudioBase64: base64.StdEncoding.EncodeToString(raw), Format: protocol.DictationPCMFormat}
}

// segmentCounter returns a transcriber that names each segment by call order and records the decoded sample counts.
func segmentCounter() (SegmentTranscriber, func() []int) {
	var mu sync.Mutex
	var lengths []int
	return func(_ context.Context, wav []byte, _, _ string) (string, error) {
			samples, rate, err := DecodeWAVPCM16(wav)
			if err != nil {
				return "", err
			}
			if rate != dictationSampleRate {
				return "", fmt.Errorf("unexpected rate %d", rate)
			}
			mu.Lock()
			lengths = append(lengths, len(samples))
			n := len(lengths)
			mu.Unlock()
			return fmt.Sprintf("segment%d", n), nil
		}, func() []int {
			mu.Lock()
			defer mu.Unlock()
			return append([]int(nil), lengths...)
		}
}

func TestDictationReordersChunksAndFinalizes(t *testing.T) {
	transcribe, lengths := segmentCounter()
	m := NewDictationManager(transcribe, "")
	m.SilenceCommit = 0
	log := newEventLog()
	if _, err := m.Start("owner", protocol.DictationStartRequest{DictationID: "d1"}, log.emit); err != nil {
		t.Fatal(err)
	}
	// Deliver seq 2, 0, 1 out of order: acks only advance contiguously.
	m.Chunk(chunkMsg("d1", 2, tone(1600, 0.5)))
	if ev := log.waitKind(t, protocol.DictationEventAck); ev.AckSeq != -1 {
		t.Fatalf("ack after gap = %d, want -1", ev.AckSeq)
	}
	m.Chunk(chunkMsg("d1", 0, tone(1600, 0.5)))
	if ev := log.waitKind(t, protocol.DictationEventAck); ev.AckSeq != 0 {
		t.Fatalf("ack = %d, want 0", ev.AckSeq)
	}
	m.Chunk(chunkMsg("d1", 1, tone(1600, 0.5)))
	if ev := log.waitKind(t, protocol.DictationEventAck); ev.AckSeq != 2 {
		t.Fatalf("ack = %d, want 2", ev.AckSeq)
	}
	// Duplicate chunk is re-acked, not re-appended.
	m.Chunk(chunkMsg("d1", 1, tone(1600, 0.5)))
	log.waitKind(t, protocol.DictationEventAck)

	res, err := m.Finish(protocol.DictationFinishRequest{DictationID: "d1", FinalSeq: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.TimeoutMs < int(defaultDictationFinalTimeout/time.Millisecond) {
		t.Fatalf("timeout %d below base", res.TimeoutMs)
	}
	final := log.waitKind(t, protocol.DictationEventFinal)
	if final.Text != "segment1" {
		t.Fatalf("final = %q", final.Text)
	}
	if got := lengths(); len(got) != 1 || got[0] != 4800 {
		t.Fatalf("segment lengths = %v, want [4800]", got)
	}
	if m.Active() != 0 {
		t.Fatal("stream not cleaned up")
	}
}

func TestDictationAutoCommitEmitsPartialsAndDropsSilence(t *testing.T) {
	transcribe, lengths := segmentCounter()
	m := NewDictationManager(transcribe, "")
	m.AutoCommit = 500 * time.Millisecond
	m.SilenceCommit = 0
	log := newEventLog()
	if _, err := m.Start("owner", protocol.DictationStartRequest{DictationID: "d2"}, log.emit); err != nil {
		t.Fatal(err)
	}
	seq := 0
	send := func(s []int16) {
		m.Chunk(chunkMsg("d2", seq, s))
		seq++
	}
	// 0.5 s of speech commits segment 1, then 0.5 s of silence is discarded, then a speech tail.
	send(tone(8000, 0.5))
	if p := log.waitKind(t, protocol.DictationEventPartial); p.Text != "segment1" {
		t.Fatalf("partial = %q", p.Text)
	}
	send(make([]int16, 8000))
	send(tone(4000, 0.5))
	if _, err := m.Finish(protocol.DictationFinishRequest{DictationID: "d2", FinalSeq: seq - 1}); err != nil {
		t.Fatal(err)
	}
	final := log.waitKind(t, protocol.DictationEventFinal)
	if final.Text != "segment1 segment2" {
		t.Fatalf("final = %q", final.Text)
	}
	if got := lengths(); len(got) != 2 || got[0] != 8000 || got[1] != 4000 {
		t.Fatalf("segment lengths = %v", got)
	}
}

func TestDictationSilenceAfterSpeechCommitsEarly(t *testing.T) {
	transcribe, lengths := segmentCounter()
	m := NewDictationManager(transcribe, "")
	log := newEventLog()
	if _, err := m.Start("owner", protocol.DictationStartRequest{DictationID: "d3"}, log.emit); err != nil {
		t.Fatal(err)
	}
	m.Chunk(chunkMsg("d3", 0, tone(16000, 0.5)))
	m.Chunk(chunkMsg("d3", 1, make([]int16, 16000)))
	if p := log.waitKind(t, protocol.DictationEventPartial); p.Text != "segment1" {
		t.Fatalf("partial = %q", p.Text)
	}
	if got := lengths(); len(got) != 1 || got[0] != 32000 {
		t.Fatalf("segment lengths = %v", got)
	}
	m.Cancel("d3")
}

func TestDictationResamplesInput(t *testing.T) {
	transcribe, lengths := segmentCounter()
	m := NewDictationManager(transcribe, "")
	m.SilenceCommit = 0
	log := newEventLog()
	if _, err := m.Start("owner", protocol.DictationStartRequest{DictationID: "d4", Format: "audio/pcm;rate=48000;bits=16"}, log.emit); err != nil {
		t.Fatal(err)
	}
	msg := chunkMsg("d4", 0, tone(48000, 0.5))
	msg.Format = "audio/pcm;rate=48000;bits=16"
	m.Chunk(msg)
	if _, err := m.Finish(protocol.DictationFinishRequest{DictationID: "d4", FinalSeq: 0}); err != nil {
		t.Fatal(err)
	}
	log.waitKind(t, protocol.DictationEventFinal)
	got := lengths()
	if len(got) != 1 || got[0] < 15990 || got[0] > 16000 {
		t.Fatalf("resampled length = %v, want ~16000", got)
	}
}

func TestDictationFailures(t *testing.T) {
	t.Run("finish without chunks", func(t *testing.T) {
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "", nil }, "")
		m.FinalTimeout = 20 * time.Millisecond
		log := newEventLog()
		_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "x"}, log.emit)
		if _, err := m.Finish(protocol.DictationFinishRequest{DictationID: "x", FinalSeq: 3}); err != nil {
			t.Fatal(err)
		}
		if ev := log.waitKind(t, protocol.DictationEventError); !ev.Retryable || !strings.Contains(ev.Error, "no audio chunks were received") {
			t.Fatalf("error = %+v", ev)
		}
	})
	t.Run("finish overtakes its chunks", func(t *testing.T) {
		// The daemon handles each session message on its own goroutine, so finish can be processed before the chunks sent ahead of it.
		transcribe, _ := segmentCounter()
		m := NewDictationManager(transcribe, "")
		m.SilenceCommit = 0
		log := newEventLog()
		_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "late"}, log.emit)
		if _, err := m.Finish(protocol.DictationFinishRequest{DictationID: "late", FinalSeq: 1}); err != nil {
			t.Fatal(err)
		}
		m.Chunk(chunkMsg("late", 1, tone(1600, 0.5)))
		m.Chunk(chunkMsg("late", 0, tone(1600, 0.5)))
		if ev := log.waitKind(t, protocol.DictationEventFinal); ev.Text != "segment1" {
			t.Fatalf("final = %q", ev.Text)
		}
	})
	t.Run("unsupported sample rate", func(t *testing.T) {
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "", nil }, "")
		for _, format := range []string{"audio/pcm;rate=1;bits=16", "audio/pcm;rate=500000;bits=16"} {
			if _, err := m.Start("o", protocol.DictationStartRequest{DictationID: "r", Format: format}, nil); err == nil {
				t.Fatalf("%s: expected error", format)
			}
		}
		if m.Active() != 0 {
			t.Fatal("rejected start left a stream behind")
		}
	})
	t.Run("empty stream finalizes with empty text", func(t *testing.T) {
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "", nil }, "")
		log := newEventLog()
		_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "e"}, log.emit)
		if _, err := m.Finish(protocol.DictationFinishRequest{DictationID: "e", FinalSeq: -1}); err != nil {
			t.Fatal(err)
		}
		if ev := log.waitKind(t, protocol.DictationEventFinal); ev.Text != "" {
			t.Fatalf("final = %q", ev.Text)
		}
	})
	t.Run("format mismatch", func(t *testing.T) {
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "", nil }, "")
		log := newEventLog()
		_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "f"}, log.emit)
		msg := chunkMsg("f", 0, tone(10, 0.1))
		msg.Format = "audio/pcm;rate=8000"
		m.Chunk(msg)
		if ev := log.waitKind(t, protocol.DictationEventError); ev.Retryable || !strings.Contains(ev.Error, "Mismatched") {
			t.Fatalf("error = %+v", ev)
		}
	})
	t.Run("transcription error", func(t *testing.T) {
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "", errors.New("stt down") }, "")
		m.SilenceCommit = 0
		log := newEventLog()
		_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "t"}, log.emit)
		m.Chunk(chunkMsg("t", 0, tone(1600, 0.5)))
		_, _ = m.Finish(protocol.DictationFinishRequest{DictationID: "t", FinalSeq: 0})
		if ev := log.waitKind(t, protocol.DictationEventError); ev.Error != "stt down" {
			t.Fatalf("error = %+v", ev)
		}
	})
	t.Run("timeout budget counts pending segments", func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		m := NewDictationManager(func(ctx context.Context, _ []byte, _, _ string) (string, error) {
			select {
			case <-block:
			case <-ctx.Done():
			}
			return "", ctx.Err()
		}, "")
		m.SilenceCommit = 0
		m.FinalTimeout = 50 * time.Millisecond
		log := newEventLog()
		_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "to"}, log.emit)
		m.Chunk(chunkMsg("to", 0, tone(1600, 0.5)))
		// Shrink the per-segment budget by finishing before the segment resolves; the estimate includes one pending segment.
		res, _ := m.Finish(protocol.DictationFinishRequest{DictationID: "to", FinalSeq: 0})
		if res.TimeoutMs != int((50*time.Millisecond+dictationTimeoutPerPendingSeg)/time.Millisecond) {
			t.Fatalf("timeout = %d", res.TimeoutMs)
		}
		m.Cancel("to")
		if m.Active() != 0 {
			t.Fatal("cancel did not drop stream")
		}
	})
	t.Run("missing chunks time out", func(t *testing.T) {
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "", nil }, "")
		m.FinalTimeout = 20 * time.Millisecond
		log := newEventLog()
		_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "gap"}, log.emit)
		m.Chunk(chunkMsg("gap", 0, tone(160, 0.5)))
		res, err := m.Finish(protocol.DictationFinishRequest{DictationID: "gap", FinalSeq: 2})
		if err != nil {
			t.Fatal(err)
		}
		if res.TimeoutMs != 20+2*250+1500 { // base + two missing chunks + one second of uncommitted audio
			t.Fatalf("timeout = %d", res.TimeoutMs)
		}
		if ev := log.waitKind(t, protocol.DictationEventError); !strings.Contains(ev.Error, "Timed out") {
			t.Fatalf("error = %+v", ev)
		}
	})
	t.Run("cancel owner", func(t *testing.T) {
		m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "", nil }, "")
		_, _ = m.Start("a", protocol.DictationStartRequest{DictationID: "a1"}, nil)
		_, _ = m.Start("b", protocol.DictationStartRequest{DictationID: "b1"}, nil)
		m.CancelOwner("a")
		if m.Active() != 1 {
			t.Fatalf("active = %d, want 1", m.Active())
		}
		if m.Chunk(chunkMsg("a1", 0, tone(10, 0.1))) {
			t.Fatal("chunk for cancelled stream reported as known")
		}
	})
}

func TestDictationPartialsKeepSegmentOrder(t *testing.T) {
	release := make(chan struct{})
	m := NewDictationManager(func(ctx context.Context, wav []byte, _, _ string) (string, error) {
		samples, _, err := DecodeWAVPCM16(wav)
		if err != nil {
			return "", err
		}
		// Segments are told apart by loudness: the first chunk is louder. The first segment resolves only after the second one has finished.
		if peakAbs(samples) > 12000 {
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			return "first", nil
		}
		return "second", nil
	}, "")
	m.SilenceCommit = 0
	m.AutoCommit = 100 * time.Millisecond
	log := newEventLog()
	_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "ord"}, log.emit)
	m.Chunk(chunkMsg("ord", 0, tone(1600, 0.5)))
	m.Chunk(chunkMsg("ord", 1, tone(1600, 0.2)))
	// The second segment finishes first; its partial must not show text ahead of the unresolved first segment.
	if ev := log.waitKind(t, protocol.DictationEventPartial); ev.Text != "" {
		t.Fatalf("partial before first segment = %q, want empty", ev.Text)
	}
	close(release)
	if ev := log.waitKind(t, protocol.DictationEventPartial); ev.Text != "first second" {
		t.Fatalf("partial = %q, want %q", ev.Text, "first second")
	}
	if _, err := m.Finish(protocol.DictationFinishRequest{DictationID: "ord", FinalSeq: 1}); err != nil {
		t.Fatal(err)
	}
	if ev := log.waitKind(t, protocol.DictationEventFinal); ev.Text != "first second" {
		t.Fatalf("final = %q", ev.Text)
	}
}

func TestDictationDebugRecording(t *testing.T) {
	dir := t.TempDir()
	m := NewDictationManager(func(context.Context, []byte, string, string) (string, error) { return "hi", nil }, dir)
	m.SilenceCommit = 0
	log := newEventLog()
	_, _ = m.Start("o", protocol.DictationStartRequest{DictationID: "dbg/1"}, log.emit)
	m.Chunk(chunkMsg("dbg/1", 0, tone(1600, 0.5)))
	_, _ = m.Finish(protocol.DictationFinishRequest{DictationID: "dbg/1", FinalSeq: 0})
	ev := log.waitKind(t, protocol.DictationEventFinal)
	if ev.DebugRecordingPath == "" || !strings.HasPrefix(ev.DebugRecordingPath, dir) {
		t.Fatalf("debug path = %q", ev.DebugRecordingPath)
	}
	data, err := os.ReadFile(ev.DebugRecordingPath)
	if err != nil {
		t.Fatal(err)
	}
	if samples, _, err := DecodeWAVPCM16(data); err != nil || len(samples) != 1600 {
		t.Fatalf("debug wav samples = %d, err = %v", len(samples), err)
	}
}

func TestResamplerAcrossChunks(t *testing.T) {
	r := newPCM16Resampler(32000, 16000)
	total := 0
	for i := 0; i < 10; i++ {
		total += len(r.process(tone(3200, 0.3)))
	}
	if total < 15990 || total > 16000 {
		t.Fatalf("resampled %d samples, want ~16000", total)
	}
	if got := parsePCMRate("audio/pcm;rate=44100;bits=16", 16000); got != 44100 {
		t.Fatalf("rate = %d", got)
	}
	if got := parsePCMRate("audio/pcm; RATE = 24000 , bits=16", 16000); got != 24000 {
		t.Fatalf("spaced uppercase rate = %d", got)
	}
	if got := parsePCMRate("audio/pcm;bitrate=48000", 16000); got != 16000 {
		t.Fatalf("bitrate must not match rate, got %d", got)
	}
	if got := parsePCMRate("audio/pcm", 16000); got != 16000 {
		t.Fatalf("fallback rate = %d", got)
	}
}

func TestScalePCM16SampleExact(t *testing.T) {
	const scale = 32767.0 / 32768.0
	for i := math.MinInt16; i <= math.MaxInt16; i++ {
		s := int16(i)
		want := int16(math.Round(float64(s) * scale))
		if got := scalePCM16Sample(s); got != want {
			t.Fatalf("scalePCM16Sample(%d) = %d, want %d", s, got, want)
		}
	}
}
