//go:build !js

package terminal

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

const (
	// maxOpenQuestions bounds what a terminal's program can have asked at once; a newer question takes the place of the oldest.
	maxOpenQuestions = 32
	// answerWait is how long the attached apps have before the daemon answers in their place.
	answerWait = time.Second
	// questionLife is how long answers count as answers to a question. One that comes later passes, as anything typed does.
	questionLife = 5 * time.Second
)

// question is what a terminal's program asked its terminal.
type question struct {
	kind  string
	asked time.Time
	// owing holds the clients that saw the question and have not answered it yet.
	owing []string
	// own is what the daemon's emulator answers, once it did.
	own []byte
	// unattended is set when no client answers, so that the daemon does.
	unattended bool
	answered   bool
}

// answerBook gives each question of a terminal's program one answer. Every app that shows a terminal emulates it and answers what the program asks, such as where the cursor is, so two apps would answer twice and none at all; a program reads the answer it did not expect as keys, or waits for one that never comes. The first app's answer counts, and the daemon's own emulator answers when no app does. The zero value is ready to use.
type answerBook struct {
	// write sends the daemon's answer to the program; set before the first output.
	write func([]byte)

	mu     sync.Mutex
	output *ansi.Parser
	input  *ansi.Parser
	subs   map[string]*Subscriber
	open   []*question
}

// scan notes the questions in a program's output, which subs are about to see. It comes before the daemon's emulator gets the output.
func (b *answerBook) scan(output []byte, subs map[string]*Subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs = subs
	n := len(output)
	for i := 0; i < n; i++ {
		if b.output == nil || b.output.State() == parser.GroundState {
			esc := bytes.IndexByte(output[i:], ansi.ESC)
			if esc < 0 {
				break
			}
			i += esc
			// Inline fast-skip for complete CSI and OSC sequences that can never be terminal questions
			// (e.g. SGR color codes, cursor motion, OSC 0/2 titles, OSC 8 hyperlinks, OSC 633 shell markers).
			if i+1 < n {
				switch output[i+1] {
				case '[':
					j := i + 2
					for j < n && output[j]-0x30 <= 0x0f {
						j++
					}
					if j < n && output[j]-0x20 <= 0x0f {
						j++
						for j < n && output[j]-0x20 <= 0x0f {
							j++
						}
					}
					if j < n && output[j]-0x40 <= 0x3e {
						switch output[j] {
						case 'c', 'n', 'p', 't', 'S', 'u', 'q':
						default:
							i = j
							continue
						}
					}
				case ']':
					p := i + 2
					if p < n {
						c0 := output[p]
						if c0 != '1' && c0 != '4' && !(c0 == '2' && (p+1 >= n || output[p+1] == '1')) {
							t := scanOSCBodyBytes(output, p+1)
							if t < n {
								if output[t] == ansi.BEL {
									i = t
									continue
								}
								if output[t] == ansi.ESC && t+1 < n && output[t+1] == '\\' {
									i = t + 1
									continue
								}
							}
						}
					}
				}
			}
		}
		if b.output == nil {
			b.output = newAnswerParser()
			b.output.SetHandler(ansi.Handler{
				HandleCsi: func(cmd ansi.Cmd, params ansi.Params) {
					if kind := csiQuestion(cmd, params); kind != "" {
						b.askOne(kind)
					}
				},
				HandleEsc: func(cmd ansi.Cmd) {
					if cmd == 'Z' {
						b.askOne("device")
					}
				},
				HandleDcs: func(cmd ansi.Cmd, _ ansi.Params, data []byte) { b.ask(dcsQuestions(cmd, data)...) },
				HandleOsc: func(cmd int, data []byte) { b.ask(oscKinds(cmd, data, true)...) },
			})
		}
		b.output.Advance(output[i])
	}
	b.subs = nil
}

// ask notes questions of these kinds; b.mu is held.
func (b *answerBook) ask(kinds ...string) {
	for _, kind := range kinds {
		if kind != "" {
			b.askOne(kind)
		}
	}
}

func (b *answerBook) askOne(kind string) {
	b.prune()
	if len(b.open) == maxOpenQuestions {
		b.open[0].answered = true // so that its timer stays silent
		b.open = slices.Delete(b.open, 0, 1)
	}
	q := &question{kind: kind, asked: time.Now()}
	for _, sub := range b.subs {
		if sub.OnOutput != nil && sub.Client != "" && !slices.Contains(q.owing, sub.Client) {
			q.owing = append(q.owing, sub.Client)
		}
	}
	b.open = append(b.open, q)
	if len(q.owing) == 0 {
		q.unattended = true
		return
	}
	time.AfterFunc(answerWait, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		q.unattended = true
		b.settle(q)
	})
}

// settle answers a question that no client answers, once the daemon's emulator has; b.mu is held.
func (b *answerBook) settle(q *question) {
	if q.unattended && !q.answered && q.own != nil {
		q.answered = true
		b.write(q.own)
	}
}

// prune drops the questions that are done or too old; b.mu is held.
func (b *answerBook) prune() {
	b.open = slices.DeleteFunc(b.open, func(q *question) bool {
		return q.answered && len(q.owing) == 0 || time.Since(q.asked) > questionLife
	})
}

// fromEmulator takes what the daemon's emulator answers.
func (b *answerBook) fromEmulator(data []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune()
	answers, _ := b.answers(data)
	for _, a := range answers {
		// The emulator has no theme and no window, so it knows neither colors nor sizes in pixels.
		if strings.HasPrefix(a.kind, "color ") || strings.HasSuffix(a.kind, " pixels") {
			continue
		}
		if i := slices.IndexFunc(b.open, func(q *question) bool { return q.kind == a.kind && q.own == nil }); i >= 0 {
			b.open[i].own = bytes.Clone(a.data)
			b.settle(b.open[i])
		}
	}
}

// filter returns what of a client's input the program gets: all of it, except the answers to questions that are answered already. Only input that is nothing but complete answers is looked at, as an app sends its answers apart from what is typed or pasted.
func (b *answerBook) filter(client string, input []byte) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.open) == 0 {
		return input
	}
	b.prune()
	answers, ok := b.answers(input)
	if !ok {
		return input
	}
	var kept []byte
	for _, a := range answers {
		if !b.repeated(client, a) {
			kept = append(kept, a.data...)
		}
	}
	b.prune()
	return kept
}

// repeated notes a client's answer and reports whether the program has one already; b.mu is held.
func (b *answerBook) repeated(client string, a answer) bool {
	for _, q := range b.open {
		i := slices.Index(q.owing, client)
		if q.kind != a.kind || i < 0 {
			continue
		}
		// F3 with a modifier has the bytes of a cursor in the first row. It is the answer only where the daemon's emulator has the cursor too.
		if a.maybeKey && !bytes.Equal(a.data, q.own) {
			return false
		}
		q.owing = slices.Delete(q.owing, i, i+1)
		repeated := q.answered
		q.answered = true
		return repeated
	}
	return false
}

// forget drops what a client that goes away still owes. What nobody else owes, the daemon answers.
func (b *answerBook) forget(client string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, q := range b.open {
		if i := slices.Index(q.owing, client); i >= 0 {
			q.owing = slices.Delete(q.owing, i, i+1)
			if len(q.owing) == 0 {
				q.unattended = true
				b.settle(q)
			}
		}
	}
	b.prune()
}

// answer is one complete answer of a terminal.
type answer struct {
	kind string
	data []byte
	// maybeKey is set for a cursor report that a key sends as well.
	maybeKey bool
}

// answers splits input into the answers it consists of; ok is false if there is anything else in it. b.mu is held.
func (b *answerBook) answers(input []byte) (list []answer, ok bool) {
	if len(input) == 0 || input[0] != ansi.ESC {
		return nil, false
	}
	if b.input == nil {
		b.input = newAnswerParser()
	}
	for len(input) > 0 {
		seq, _, n, state := ansi.DecodeSequence(input, ansi.NormalState, b.input)
		if n == 0 || state != ansi.NormalState || input[0] != ansi.ESC {
			return nil, false
		}
		a := answer{data: seq}
		cmd, params := ansi.Cmd(b.input.Command()), b.input.Params()
		switch {
		case ansi.HasCsiPrefix(seq):
			a.kind = csiAnswer(cmd, params)
			if a.kind == "cursor" {
				row, _, _ := params.Param(0, 0)
				col, _, _ := params.Param(1, 0)
				a.maybeKey = row == 1 && col >= 2 && col <= 16
			}
		case !bytes.HasSuffix(seq, []byte("\x1b\\")) && seq[len(seq)-1] != ansi.BEL:
			// A string that something cut short.
		case ansi.HasDcsPrefix(seq):
			a.kind = dcsAnswer(cmd, b.input.Data())
		case ansi.HasOscPrefix(seq):
			a.kind = strings.Join(oscKinds(int(cmd), b.input.Data(), false), " ")
		}
		if a.kind == "" {
			return nil, false
		}
		list = append(list, a)
		input = input[n:]
	}
	return list, true
}

// newAnswerParser returns a parser for the short sequences that questions and answers are.
func newAnswerParser() *ansi.Parser {
	p := ansi.NewParser()
	p.SetDataSize(1024)
	return p
}

// cmdKey packs a sequence's non-zero prefix, intermediate, and final bytes into a uint32 without allocating.
func cmdKey(cmd ansi.Cmd) uint32 {
	var k uint32
	if c := cmd.Prefix(); c != 0 {
		k = uint32(c)
	}
	if c := cmd.Intermediate(); c != 0 {
		k = k<<8 | uint32(c)
	}
	if c := cmd.Final(); c != 0 {
		k = k<<8 | uint32(c)
	}
	return k
}

func cmdKey2(a, b byte) uint32    { return uint32(a)<<8 | uint32(b) }
func cmdKey3(a, b, c byte) uint32 { return uint32(a)<<16 | uint32(b)<<8 | uint32(c) }

// csiQuestion returns the kind of answer a control sequence of a program asks for, or "".
func csiQuestion(cmd ansi.Cmd, params ansi.Params) string {
	first, _, _ := params.Param(0, 0)
	switch cmdKey(cmd) {
	case uint32('c'):
		if first == 0 {
			return "device"
		}
	case cmdKey2('>', 'c'):
		if first == 0 {
			return "device>"
		}
	case cmdKey2('=', 'c'):
		if first == 0 {
			return "device="
		}
	case uint32('n'):
		switch first {
		case 5:
			return "status"
		case 6:
			return "cursor"
		}
	case cmdKey2('?', 'n'):
		switch first {
		case 6:
			return "cursor?"
		case 996:
			return "color scheme"
		}
	case cmdKey2('$', 'p'):
		return "mode" + strconv.Itoa(first)
	case cmdKey3('?', '$', 'p'):
		return "mode?" + strconv.Itoa(first)
	case uint32('t'):
		switch first {
		case 14:
			return "window pixels"
		case 16:
			return "cell pixels"
		case 18:
			return "window cells"
		}
	case cmdKey2('?', 'S'):
		return graphicsKind(first)
	case cmdKey2('?', 'u'):
		return "keyboard"
	case cmdKey2('>', 'q'):
		if first == 0 {
			return "version"
		}
	}
	return ""
}

// graphicsKind is the kind of the question for an attribute of the pictures a terminal takes (XTSMGRAPHICS) and of its answer.
func graphicsKind(item int) string {
	if item == 2 {
		return "picture pixels"
	}
	return "picture " + strconv.Itoa(item)
}

// csiAnswer returns the kind of a terminal's answer in the words of csiQuestion, or "".
func csiAnswer(cmd ansi.Cmd, params ansi.Params) string {
	first, _, _ := params.Param(0, 0)
	switch cmdKey(cmd) {
	case cmdKey2('?', 'S'):
		return graphicsKind(first)
	case cmdKey2('?', 'c'):
		return "device"
	case cmdKey2('>', 'c'):
		return "device>"
	case uint32('n'):
		return "status"
	case uint32('R'):
		if len(params) == 2 {
			return "cursor"
		}
	case cmdKey2('?', 'R'):
		return "cursor?"
	case cmdKey2('?', 'n'):
		if first == 997 {
			return "color scheme"
		}
	case cmdKey2('$', 'y'):
		return "mode" + strconv.Itoa(first)
	case cmdKey3('?', '$', 'y'):
		return "mode?" + strconv.Itoa(first)
	case uint32('t'):
		switch first {
		case 4:
			return "window pixels"
		case 6:
			return "cell pixels"
		case 8:
			return "window cells"
		}
	case cmdKey2('?', 'u'):
		return "keyboard"
	}
	return ""
}

// dcsQuestions returns the kinds of answer a device control string of a program asks for: a setting, or one answer for each capability it names.
func dcsQuestions(cmd ansi.Cmd, data []byte) []string {
	switch cmdKey(cmd) {
	case cmdKey2('$', 'q'):
		return []string{"setting"}
	case cmdKey2('+', 'q'):
		names := strings.Split(strings.ToUpper(string(data)), ";")
		for i, name := range names {
			names[i] = "capability " + name
		}
		return names
	}
	return nil
}

// dcsAnswer returns the kind of a terminal's answer in the words of dcsQuestions and csiQuestion, or "".
func dcsAnswer(cmd ansi.Cmd, data []byte) string {
	switch cmdKey(cmd) {
	case cmdKey2('!', '|'):
		return "device="
	case cmdKey2('>', '|'):
		return "version"
	case cmdKey2('$', 'r'):
		return "setting"
	case cmdKey2('+', 'r'):
		name, _, _ := strings.Cut(strings.ToUpper(string(data)), "=")
		return "capability " + name
	}
	return ""
}

// oscKinds returns the colors that an operating system command asks for, or with asked false the ones it tells.
func oscKinds(cmd int, data []byte, asked bool) []string {
	if cmd != 4 && cmd != 21 && (cmd < 10 || cmd > 19) {
		return nil
	}
	if cmd == 21 {
		if bytes.Contains(data, []byte("=?")) == asked {
			return []string{"color 21"}
		}
		return nil
	}
	fields := strings.Split(string(data), ";")[1:]
	var kinds []string
	if cmd == 4 {
		for i := 0; i+1 < len(fields); i += 2 {
			if (fields[i+1] == "?") == asked {
				kinds = append(kinds, "color 4;"+fields[i])
			}
		}
		return kinds
	}
	for i, field := range fields {
		if (field == "?") == asked {
			kinds = append(kinds, "color "+strconv.Itoa(cmd+i))
		}
	}
	return kinds
}
