package state

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestTurnDetector(t *testing.T) {
	const step = 20 * time.Millisecond
	// hear feeds a level for a while and returns when speech began and ended, or -1.
	hear := func(d *turnDetector, level float32, long time.Duration, over bool) (began, ended time.Duration) {
		began, ended = -1, -1
		for at := step; at <= long; at += step {
			b, e := d.hear(level, step, over)
			if b {
				began = at
			}
			if e {
				ended = at
			}
		}
		return began, ended
	}
	d := &turnDetector{}
	if b, _ := hear(d, .01, 5*time.Second, false); b >= 0 {
		t.Fatal("a quiet room counts as speech")
	}
	if b, _ := hear(d, .2, 80*time.Millisecond, false); b >= 0 {
		t.Fatal("a click counts as speech")
	}
	hear(d, 0, time.Second, false)
	if b, _ := hear(d, .1, time.Second, false); b != callSpeechAfter {
		t.Fatalf("speech began after %v", b)
	}
	if _, e := hear(d, 0, 500*time.Millisecond, false); e >= 0 {
		t.Fatal("a pause for breath ended the utterance")
	}
	hear(d, .1, 200*time.Millisecond, false)
	if _, e := hear(d, 0, time.Second, false); e != callQuietAfter {
		t.Fatalf("the utterance ended after %v", e)
	}
	hear(d, .1, time.Second, false)
	if _, e := hear(d, .1, 2*time.Minute, false); e < 0 || e > callUtteranceMax {
		t.Fatalf("an endless utterance ended after %v", e)
	}

	// Talking over the agent takes longer, and more voice where the microphone hears the speakers.
	d = &turnDetector{}
	if b, _ := hear(d, .06, time.Second, true); b != callOverAfter {
		t.Fatalf("talking over the agent began after %v", b)
	}
	d = &turnDetector{echo: true}
	if b, _ := hear(d, .06, time.Second, true); b >= 0 {
		t.Fatal("the agent interrupts itself")
	}
	if b, _ := hear(d, .15, time.Second, true); b != callOverAfter {
		t.Fatalf("talking over the speakers began after %v", b)
	}
}

func TestSpeakable(t *testing.T) {
	const markdown = "## Done\n\nI fixed **two** bugs in `main.go`, see [the notes](https://example.com/a).\nAll tests pass.\n\n```go\nfunc secret() {}\n```\n\n- First item\n- Second item\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n![chart](x.png)\nhttps://example.com/bare\n"
	got := speakable(markdown)
	for _, want := range []string{"Done\n", "I fixed two bugs in main.go, see the notes. All tests pass.\n", "First item\nSecond item\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	for _, not := range []string{"secret", "example.com", "chart", "|", "*", "#", "`"} {
		if strings.Contains(got, not) {
			t.Errorf("%q says %q", got, not)
		}
	}
}

func TestReplyReader(t *testing.T) {
	const reply = "Sure. I will look at `main.go` first. 好的。我来看一下。\n\n```go\nx := 1\n```\n\nThat is **all** there is"
	r := &replyReader{}
	var pieces []string
	for i := range reply {
		r.text = reply[:i]
		if s := r.next(false); s != "" {
			pieces = append(pieces, s)
		}
	}
	r.text = reply
	early := strings.Join(pieces, "")
	if !strings.HasPrefix(early, "Sure. I will look at main.go first. 好的。") || strings.Contains(early, "all") {
		t.Fatalf("read while it was written: %q", pieces)
	}
	if len(pieces) < 4 {
		t.Fatalf("the sentences come together: %q", pieces)
	}
	all := early + r.next(true)
	if want := speakable(reply); all != want {
		t.Fatalf("read %q, want %q", all, want)
	}
	if s := r.next(true); s != "" {
		t.Fatalf("read twice: %q", s)
	}
}

func TestCallVoice(t *testing.T) {
	release := make(chan struct{})
	asked := make(chan string, 8)
	failures := make(chan error, 1)
	v := newCallVoice(func(text string) ([]float32, error) {
		asked <- text
		<-release
		if text == "Broken." {
			return nil, errors.New("no voice")
		}
		return []float32{.5, .5, .5}, nil
	}, func(err error) { failures <- err })
	done := make(chan struct{})
	defer close(done)
	go v.run(done)
	settle := func() {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			v.mu.Lock()
			ready := !v.busy && v.waiting == ""
			v.mu.Unlock()
			if ready {
				return
			}
			if time.Now().After(end) {
				t.Fatal("the voice does not get done")
			}
		}
	}

	v.say(" \n— ")
	v.say("One. ")
	if got := <-asked; got != "One." {
		t.Fatalf("asked for %q", got)
	}
	// What comes meanwhile is one piece.
	v.say("Two. ")
	v.say("Three. ")
	release <- struct{}{}
	if got := <-asked; got != "Two. Three." {
		t.Fatalf("asked for %q", got)
	}
	release <- struct{}{}
	settle()
	buf := make([]float32, 8)
	if n := v.render(buf, 2); n != 4 || buf[7] != .5 {
		t.Fatalf("rendered %d frames %v", n, buf)
	}
	if words, level, active := v.now(); words != "Two. Three." || !active || math.Abs(float64(level)-.5) > 1e-6 {
		t.Fatalf("now %q %v %v", words, level, active)
	}

	// Speech that is ready only after the voice was silenced is dropped.
	v.say("Four.")
	<-asked
	v.hush()
	release <- struct{}{}
	settle()
	if n := v.render(buf, 1); n != 0 || !v.idle() {
		t.Fatalf("%d frames after silence", n)
	}

	v.say("Broken.")
	<-asked
	release <- struct{}{}
	select {
	case <-failures:
	case <-time.After(5 * time.Second):
		t.Fatal("a failure is not told")
	}
}

func TestResampleMono(t *testing.T) {
	got := resampleMono([]float32{0, 1, 1, 0, 0, 1, 1, 0}, 2, 24000, 48000)
	if len(got) != 8 {
		t.Fatalf("%d samples", len(got))
	}
	for i, v := range got {
		if v != .5 {
			t.Fatalf("sample %d is %v", i, v)
		}
	}
	if n := len(callMono(make([]float32, 9), 2)); n != 4 {
		t.Fatalf("%d mono samples", n)
	}
}
