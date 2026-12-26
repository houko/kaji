//go:build !js

package terminal

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	nsterm "github.com/nsgo-dev/nsgo/base/terminal"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var cursorReport = regexp.MustCompile(`\x1b\[\d+;\d+R`)

// appConn joins an app's terminal to the manager, as a client connection does.
type appConn struct {
	*io.PipeReader
	write func([]byte) error
}

func (c appConn) Write(p []byte) (int, error) { return len(p), c.write(p) }

// showInApp attaches a terminal as the app of client shows it.
func showInApp(t *testing.T, m *Manager, info protocol.TerminalInfo, client string) {
	t.Helper()
	r, w := io.Pipe()
	_, _, detach, err := m.Attach(info.ID, client, Subscriber{Client: client, OnOutput: func(_ uint8, data []byte) { _, _ = w.Write(data) }})
	if err != nil {
		t.Fatal(err)
	}
	term, err := nsterm.New(nsterm.Options{Conn: appConn{r, func(p []byte) error { return m.WriteInputBySlot(info.Slot, client, p) }}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		detach()
		_ = w.Close()
		_ = term.Close()
	})
}

// askingTerminal starts a terminal whose program can ask it something with ask.
func askingTerminal(t *testing.T) (*Manager, protocol.TerminalInfo) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the asking program is a shell script")
	}
	if err := nsterm.Load(); err != nil {
		t.Skipf("libghostty-vt unavailable here: %v", err)
	}
	dir := t.TempDir()
	// Reads end once nothing came for two seconds.
	script := "stty raw -echo min 0 time 20\nprintf \"$1\"\ncat > answer.part\nstty sane\nmv answer.part answer\n"
	if err := os.WriteFile(filepath.Join(dir, "ask.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	t.Cleanup(m.CloseAll)
	info, err := m.Create(protocol.CreateTerminalRequest{Cwd: dir, Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	return m, info
}

// ask has the terminal's program print query, in the notation of printf, and returns what it got back.
func ask(t *testing.T, m *Manager, info protocol.TerminalInfo, query string) string {
	t.Helper()
	if err := m.WriteInput(info.ID, []byte("sh ask.sh '"+query+"'\r")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if got, err := os.ReadFile(filepath.Join(info.Cwd, "answer")); err == nil {
			return string(got)
		}
		if time.Now().After(deadline) {
			t.Fatal("the program did not end")
		}
	}
}

// A program that asks its terminal something gets one answer, however many apps show the terminal.
func TestTerminalQueryGetsOneAnswer(t *testing.T) {
	for _, apps := range []int{0, 1, 2} {
		t.Run(strconv.Itoa(apps)+" apps", func(t *testing.T) {
			m, info := askingTerminal(t)
			for i := range apps {
				showInApp(t, m, info, "app"+strconv.Itoa(i))
			}
			got := ask(t, m, info, `\033[6n\033[?2026$p\033[>q\033[?1;1;0S\033[c`)
			if !regexp.MustCompile(`^\x1b\[\d+;\d+R\x1b\[\?2026;2\$y\x1bP>\|libghostty\x1b\\\x1b\[\?1;0;256S\x1b\[\?[\d;]+c$`).MatchString(got) {
				t.Errorf("the program got %q, want one answer to each of its five questions", got)
			}
		})
	}
}

// An app stays attached after it closed the terminal, and then answers nothing.
func TestDaemonAnswersForASilentApp(t *testing.T) {
	m, info := askingTerminal(t)
	if _, _, _, err := m.Attach(info.ID, "silent", Subscriber{Client: "silent", OnOutput: func(uint8, []byte) {}}); err != nil {
		t.Fatal(err)
	}
	if got := ask(t, m, info, `\033[6n`); !cursorReport.MatchString(got) || len(cursorReport.FindString(got)) != len(got) {
		t.Errorf("the program got %q, want one cursor report", got)
	}
}

// An app attaches again without leaving, after a reconnect of its view or when it fell behind the output.
func TestAttachingAgainKeepsTheAnswerDue(t *testing.T) {
	m, info := askingTerminal(t)
	var leave []func()
	attach := func(subID string) {
		_, _, detach, err := m.Attach(info.ID, subID, Subscriber{Client: "app", OnOutput: func(uint8, []byte) {}})
		if err != nil {
			t.Fatal(err)
		}
		leave = append(leave, detach)
	}
	s, _ := m.lookupBySlot(info.Slot)
	due := func() int {
		s.answers.mu.Lock()
		defer s.answers.mu.Unlock()
		n := 0
		for _, q := range s.answers.open {
			n += len(q.owing)
		}
		return n
	}
	attach("first")
	s.mu.Lock()
	s.answers.scan([]byte("\x1b]11;?\a"), s.subs)
	s.mu.Unlock()
	attach("second")
	attach("second")
	for i, want := range []int{1, 1, 0} {
		leave[i]()
		if got := due(); got != want {
			t.Errorf("%d answers are due after leaving %d of 3 subscriptions, want %d", got, i+1, want)
		}
	}
}

// The daemon's emulator does not know the colors of the apps, so with no app attached nothing answers for them.
func TestDaemonAnswersNoColors(t *testing.T) {
	m, info := askingTerminal(t)
	if got := ask(t, m, info, `\033]11;?\007\033[?996n\033[14t\033[5n`); got != "\x1b[0n" {
		t.Errorf("the program got %q, want its status question answered only", got)
	}
}

// bookOf returns a book of a terminal that the clients show, and own, which returns what the daemon answered itself since the last call.
func bookOf(clients ...string) (b *answerBook, subs map[string]*Subscriber, own func() string) {
	subs = map[string]*Subscriber{}
	for _, client := range clients {
		subs[client] = &Subscriber{Client: client, OnOutput: func(uint8, []byte) {}}
	}
	var written []byte
	b = &answerBook{write: func(p []byte) { written = append(written, p...) }}
	return b, subs, func() string {
		b.mu.Lock()
		defer b.mu.Unlock()
		defer func() { written = nil }()
		return string(written)
	}
}

func wantInput(t *testing.T, b *answerBook, client, input, want string) {
	t.Helper()
	if got := string(b.filter(client, []byte(input))); got != want {
		t.Errorf("of %q from %s the program gets %q, want %q", input, client, got, want)
	}
}

func TestSecondAnswerIsDropped(t *testing.T) {
	for question, answer := range map[string]string{
		"\x1b[6n":                "\x1b[5;9R",
		"\x1b[?6n":               "\x1b[?5;9;1R",
		"\x1b[5n":                "\x1b[0n",
		"\x1b[c":                 "\x1b[?62;22c",
		"\x1bZ":                  "\x1b[?62;22c",
		"\x1b[>c":                "\x1b[>1;10;0c",
		"\x1b[=c":                "\x1bP!|00000000\x1b\\",
		"\x1b[>0q":               "\x1bP>|libghostty\x1b\\",
		"\x1b[?u":                "\x1b[?1u",
		"\x1b[?2026$p":           "\x1b[?2026;2$y",
		"\x1b[4$p":               "\x1b[4;2$y",
		"\x1b[14t":               "\x1b[4;384;640t",
		"\x1b[16t":               "\x1b[6;16;8t",
		"\x1b[18t":               "\x1b[8;24;80t",
		"\x1b[?996n":             "\x1b[?997;1n",
		"\x1bP$qm\x1b\\":         "\x1bP1$r0m\x1b\\",
		"\x1bP+q544e\x1b\\":      "\x1bP1+r544E=78\x1b\\",
		"\x1b]11;?\a":            "\x1b]11;rgb:1e1e/1e1e/1e1e\a",
		"\x1b]10;?;?\x1b\\":      "\x1b]10;rgb:0/0/0\x1b\\\x1b]11;rgb:1/1/1\x1b\\",
		"\x1b]4;1;?;2;?\a":       "\x1b]4;1;rgb:1/1/1\a\x1b]4;2;rgb:2/2/2\a",
		"\x1b]21;foreground=?\a": "\x1b]21;foreground=rgb:cc/cc/cc\a",
	} {
		b, subs, _ := bookOf("mac", "phone")
		// Output arrives in pieces of any size.
		for _, c := range []byte("text " + question + " text") {
			b.scan([]byte{c}, subs)
		}
		wantInput(t, b, "phone", answer, answer)
		wantInput(t, b, "mac", answer, "")
		// Whatever an app sends unasked is not an answer, such as a new color scheme.
		wantInput(t, b, "mac", answer, answer)
		if len(b.open) != 0 {
			t.Errorf("%q is still open after both answers", question)
		}
	}
}

func TestWhatIsTypedPasses(t *testing.T) {
	b, subs, _ := bookOf("mac", "phone")
	b.scan([]byte("\x1b[6n"), subs)
	wantInput(t, b, "phone", "\x1b[5;9R", "\x1b[5;9R")
	for _, input := range []string{
		"ls\r", "\x1b", "\x1b[A", "\x1b[1;2A", "\x03", "日本",
		"\x1b[5;9Rls", "ls\x1b[5;9R", "\x1b[200~\x1b[5;9R\x1b[201~", // pasted
		"\x1b[5;9", "\x1b[5;9R\x1b", "\x1b]11;rgb:1/1/1", "\x1b[0n", // in part, or to no question
	} {
		wantInput(t, b, "mac", input, input)
	}
	wantInput(t, b, "mac", "\x1b[5;9R", "")
}

func TestKeyThatLooksLikeACursorReport(t *testing.T) {
	const shiftF3 = "\x1b[1;2R"
	b, subs, _ := bookOf("mac", "phone")
	wantInput(t, b, "mac", shiftF3, shiftF3)

	b.scan([]byte("\x1b[6n"), subs)
	b.fromEmulator([]byte("\x1b[5;9R"))
	wantInput(t, b, "phone", "\x1b[5;9R", "\x1b[5;9R")
	wantInput(t, b, "mac", shiftF3, shiftF3)
	wantInput(t, b, "mac", "\x1b[5;9R", "")

	// With the cursor on that very cell it is the answer.
	b.scan([]byte("\x1b[6n"), subs)
	b.fromEmulator([]byte(shiftF3))
	wantInput(t, b, "phone", shiftF3, shiftF3)
	wantInput(t, b, "mac", shiftF3, "")
	wantInput(t, b, "mac", shiftF3, shiftF3)
}

func TestDaemonAnswersWhenNoAppDoes(t *testing.T) {
	const report = "\x1b[5;9R"
	synctest.Test(t, func(t *testing.T) {
		b, subs, own := bookOf("mac")
		b.scan([]byte("\x1b[6n"), subs)
		b.fromEmulator([]byte(report))
		time.Sleep(answerWait - time.Millisecond)
		if got := own(); got != "" {
			t.Errorf("the daemon answered %q while the app still had time", got)
		}
		time.Sleep(2 * time.Millisecond)
		if got := own(); got != report {
			t.Errorf("the daemon answered %q, want %q", got, report)
		}
		wantInput(t, b, "mac", report, "")

		// The app closes while the program waits for it.
		b.scan([]byte("\x1b[6n"), subs)
		b.fromEmulator([]byte(report))
		b.forget("mac")
		if got := own(); got != report {
			t.Errorf("the daemon answered %q once the app was gone, want %q", got, report)
		}
		time.Sleep(questionLife)
		if got := own(); got != "" {
			t.Errorf("the daemon answered again: %q", got)
		}

		// A question is over after a while.
		b.scan([]byte("\x1b[6n"), subs)
		time.Sleep(questionLife + time.Millisecond)
		wantInput(t, b, "mac", report, report)
	})
}

func TestOpenQuestionsAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, subs, own := bookOf("silent")
		b.scan([]byte(strings.Repeat("\x1b[5n", 10*maxOpenQuestions)+"\x1b[6n"), subs)
		if len(b.open) != maxOpenQuestions {
			t.Errorf("%d questions are open, want %d", len(b.open), maxOpenQuestions)
		}
		b.fromEmulator([]byte("\x1b[5;9R"))
		time.Sleep(2 * answerWait)
		if got := own(); got != "\x1b[5;9R" {
			t.Errorf("the daemon answered %q, want the newest question answered", got)
		}
	})
}
