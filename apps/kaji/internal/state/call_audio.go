package state

import (
	"math"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/clipperhouse/uax29/v2/sentences"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Levels are the root mean square of a piece of sound. Speech begins above the first and is over below the second. Without echo cancellation the speakers reach the microphone, so talking over the agent takes a level of its own.
const (
	callSpeechLevel = 0.030
	callQuietLevel  = 0.018
	callOverLevel   = 0.085

	callSpeechAfter = 120 * time.Millisecond
	callOverAfter   = 240 * time.Millisecond
	callQuietAfter  = 700 * time.Millisecond
	// callLeadIn is the sound kept from before speech was noticed, so that its first syllable is not lost.
	callLeadIn = 400 * time.Millisecond
	// callUtteranceMax ends an utterance before EveryAPI's limit of 120 seconds does.
	callUtteranceMax = 110 * time.Second
)

// turnDetector finds where the user begins and stops speaking.
type turnDetector struct {
	// echo means that the microphone hears the speakers.
	echo bool

	speaking bool
	loud     time.Duration
	quiet    time.Duration
	length   time.Duration
}

// hear takes the level of the next piece of sound, which lasts d; over means that the agent is speaking.
func (t *turnDetector) hear(level float32, d time.Duration, over bool) (began, ended bool) {
	if t.speaking {
		t.length += d
		if level < callQuietLevel {
			t.quiet += d
		} else {
			t.quiet = 0
		}
		if t.quiet >= callQuietAfter || t.length >= callUtteranceMax {
			t.reset()
			return false, true
		}
		return false, false
	}
	need, after := float32(callSpeechLevel), callSpeechAfter
	if over {
		after = callOverAfter
		if t.echo {
			need = callOverLevel
		}
	}
	if level >= need {
		t.loud += d
	} else {
		// The gaps between syllables take back a part only.
		t.loud = max(t.loud-d/2, 0)
	}
	if t.loud < after {
		return false, false
	}
	t.speaking, t.loud, t.quiet, t.length = true, 0, 0, 0
	return true, false
}

func (t *turnDetector) reset() { t.speaking, t.loud, t.quiet, t.length = false, 0, 0, 0 }

func soundLevel(samples []int16) float32 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, v := range samples {
		f := float64(v) / 32768
		sum += f * f
	}
	return float32(math.Sqrt(sum / float64(len(samples))))
}

// callMono turns captured sound into the 16-bit mono that the daemon takes.
func callMono(samples []float32, channels int) []int16 {
	channels = max(channels, 1)
	out := make([]int16, len(samples)/channels)
	for i := range out {
		var sum float32
		for c := range channels {
			sum += samples[i*channels+c]
		}
		out[i] = int16(max(-1, min(1, sum/float32(channels))) * 32767)
	}
	return out
}

// resampleMono converts decoded speech to the rate and one channel of the call.
func resampleMono(samples []float32, channels, from, to int) []float32 {
	channels = max(channels, 1)
	n := len(samples) / channels
	mono := make([]float32, n)
	for i := range mono {
		for c := range channels {
			mono[i] += samples[i*channels+c] / float32(channels)
		}
	}
	if from == to || from <= 0 || to <= 0 || n == 0 {
		return mono
	}
	out := make([]float32, int(int64(n)*int64(to)/int64(from)))
	step := float64(from) / float64(to)
	for i := range out {
		at := float64(i) * step
		j := min(int(at), n-1)
		k := min(j+1, n-1)
		f := float32(at - float64(j))
		out[i] = mono[j]*(1-f) + mono[k]*f
	}
	return out
}

var replyMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

// speakable is what a reply says aloud: its words without the markup, each block on its own line. Code blocks, tables, pictures and bare addresses are for the eye and left out.
func speakable(markdown string) string {
	src := []byte(markdown)
	var b strings.Builder
	_ = ast.Walk(replyMarkdown.Parser().Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		switch n := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.HTMLBlock, *extast.Table, *ast.Image, *ast.AutoLink, *ast.RawHTML:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			if entering {
				b.Write(n.Segment.Value(src))
				if n.SoftLineBreak() || n.HardLineBreak() {
					b.WriteByte(' ')
				}
			}
		case *ast.String:
			if entering {
				b.Write(n.Value)
			}
		case *ast.Paragraph, *ast.Heading, *ast.TextBlock:
			if !entering {
				b.WriteByte('\n')
			}
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

// replyReader hands out a reply sentence by sentence while it is still being written.
type replyReader struct {
	seq  int64  // the row being read, 0 for none
	text string // its markdown so far
	read int    // how much of what it says was handed out
}

// next returns the sentences that are complete since the last call; done also takes the last one, which may otherwise still grow.
func (r *replyReader) next(done bool) string {
	said := speakable(r.text)
	if r.read >= len(said) {
		return ""
	}
	rest := said[r.read:]
	end, last := 0, 0
	for it := sentences.FromString(rest); it.Next(); {
		last = end
		end += len(it.Value())
	}
	if !done {
		end = last
	}
	r.read += end
	return rest[:end]
}

// callClip is a stretch of synthesized speech and the words it says.
type callClip struct {
	words   string
	samples []float32
}

// callVoice speaks what it is given, in order. Text that arrives while a piece is synthesized is spoken as one piece after it, which keeps the pauses natural and the requests few.
type callVoice struct {
	synthesize func(text string) ([]float32, error)
	failed     func(error)

	mu      sync.Mutex
	waiting string
	busy    bool
	clips   []callClip
	level   float32
	// turn counts the times the voice was silenced: speech that is ready only after that is dropped.
	turn int
	wake chan struct{}
}

// callPieceMax is how many characters are synthesized at once.
const callPieceMax = 240

func newCallVoice(synthesize func(string) ([]float32, error), failed func(error)) *callVoice {
	return &callVoice{synthesize: synthesize, failed: failed, wake: make(chan struct{}, 1)}
}

func (v *callVoice) say(words string) {
	if !strings.ContainsFunc(words, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
		return
	}
	v.mu.Lock()
	v.waiting += words
	v.mu.Unlock()
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// hush stops speaking at once.
func (v *callVoice) hush() {
	v.mu.Lock()
	v.waiting, v.clips, v.level = "", nil, 0
	v.turn++
	v.mu.Unlock()
}

// take removes the next piece from what waits.
func (v *callVoice) take() (words string, turn int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	end := 0
	for it := sentences.FromString(v.waiting); it.Next(); {
		if end > 0 && end+len(it.Value()) > callPieceMax {
			break
		}
		end += len(it.Value())
	}
	words, v.waiting = strings.TrimSpace(v.waiting[:end]), v.waiting[end:]
	v.busy = words != ""
	return words, v.turn
}

// run synthesizes until done is closed.
func (v *callVoice) run(done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case <-v.wake:
		}
		for {
			words, turn := v.take()
			if words == "" {
				break
			}
			samples, err := v.synthesize(words)
			v.mu.Lock()
			v.busy = false
			current := turn == v.turn
			if current && err == nil && len(samples) > 0 {
				v.clips = append(v.clips, callClip{words, samples})
			}
			v.mu.Unlock()
			select {
			case <-done:
				return
			default:
			}
			if err != nil && current {
				v.failed(err)
			}
		}
	}
}

// render fills buf, whose frames have channels samples each, and returns the frames written. The audio thread calls it.
func (v *callVoice) render(buf []float32, channels int) int {
	channels = max(channels, 1)
	frames := len(buf) / channels
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	var sum float64
	for n < frames && len(v.clips) > 0 {
		clip := &v.clips[0]
		m := min(frames-n, len(clip.samples))
		for i, s := range clip.samples[:m] {
			sum += float64(s) * float64(s)
			for c := range channels {
				buf[(n+i)*channels+c] = s
			}
		}
		n += m
		if clip.samples = clip.samples[m:]; len(clip.samples) == 0 {
			v.clips = v.clips[1:]
		}
	}
	v.level = 0
	if n > 0 {
		v.level = float32(math.Sqrt(sum / float64(n)))
	}
	return n
}

// now tells the words being spoken with their level, and whether more is to come or being spoken.
func (v *callVoice) now() (words string, level float32, active bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.clips) > 0 {
		return v.clips[0].words, v.level, true
	}
	return "", 0, false
}

// idle reports that nothing is spoken, synthesized or waiting.
func (v *callVoice) idle() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return !v.busy && v.waiting == "" && len(v.clips) == 0
}
