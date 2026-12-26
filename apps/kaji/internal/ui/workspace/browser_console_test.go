package workspace

import "testing"

func TestMergeConsoleKeepsTheOrderOfTime(t *testing.T) {
	own := []ConsoleLine{{Text: "> 1+1", At: 20}, {Text: "2", At: 20}}
	page := []ConsoleLine{{Text: "loaded", At: 10}, {Text: "failed", At: 30}}
	if got := ConsoleWords(MergeConsole(own, page)); got != "loaded\n> 1+1\n2\nfailed" {
		t.Fatalf("lines = %q", got)
	}
	if own[0].Text != "> 1+1" || page[1].Text != "failed" {
		t.Fatal("the lines they came from changed")
	}
}
