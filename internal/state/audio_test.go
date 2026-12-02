package state

import (
	"math"
	"strings"
	"testing"
	"time"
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

func TestVADEndpointingAndBargeIn(t *testing.T) {
	vad := newVADDetector()
	t0 := time.Now()

	// 1. Ambient quiet while AI speaks does not trigger barge-in.
	if act := vad.step(0.01, t0, true); act != vadNone {
		t.Fatalf("expected vadNone for quiet chunk, got %v", act)
	}
	// 2. Single loud spike during AI TTS does not false-trigger.
	if act := vad.step(0.12, t0.Add(30*time.Millisecond), true); act != vadNone {
		t.Fatalf("expected single spike ignored, got %v", act)
	}
	// 3. Sustained loud speech triggers barge-in interruption.
	if act := vad.step(0.14, t0.Add(60*time.Millisecond), true); act != vadBargeIn {
		t.Fatalf("expected vadBargeIn on sustained user speech, got %v", act)
	}
	// 4. Continued speech while AI is now silent keeps utterance open.
	if act := vad.step(0.06, t0.Add(120*time.Millisecond), false); act != vadNone {
		t.Fatalf("expected vadNone during speech, got %v", act)
	}
	// 5. Short pause (< 1.2s) does not endpoint early.
	if act := vad.step(0.005, t0.Add(300*time.Millisecond), false); act != vadNone {
		t.Fatalf("expected vadNone at silence start, got %v", act)
	}
	if act := vad.step(0.005, t0.Add(900*time.Millisecond), false); act != vadNone {
		t.Fatalf("expected vadNone before silence window, got %v", act)
	}
	// 6. Full silence window (>= 1.2s) commits the utterance automatically.
	if act := vad.step(0.005, t0.Add(1600*time.Millisecond), false); act != vadUtteranceComplete {
		t.Fatalf("expected vadUtteranceComplete after silence window, got %v", act)
	}
}

func TestUtteranceStreamBuffersAndEndsOnce(t *testing.T) {
	u := &utteranceStream{chunks: make(chan []int16, 1), finish: make(chan struct{}), cancel: make(chan struct{})}
	u.push(make([]int16, 100))
	u.push(make([]int16, 50)) // channel full: dropped from the live stream, kept for the fallback
	if got := u.sampleCount(); got != 150 {
		t.Fatalf("sampleCount = %d, want 150", got)
	}
	if got := len(<-u.chunks); got != 100 {
		t.Fatalf("first chunk = %d samples", got)
	}
	u.end(true)
	u.end(false) // second end is a no-op
	select {
	case <-u.finish:
	default:
		t.Fatal("finish not signalled")
	}
	select {
	case <-u.cancel:
		t.Fatal("cancel must not fire after finish")
	default:
	}
}

func TestWrapSpokenInput(t *testing.T) {
	got := wrapSpokenInput("open the readme")
	if !strings.Contains(got, "<spoken-input>\nopen the readme\n</spoken-input>") {
		t.Fatalf("wrapSpokenInput = %q", got)
	}
}
