package workspace

import "testing"

func TestMergeConsoleKeepsTheOrderOfTime(t *testing.T) {
	own := []consoleLine{{text: "> 1+1", at: 20}, {text: "2", at: 20}}
	page := []consoleLine{{text: "loaded", at: 10}, {text: "failed", at: 30}}
	if got := consoleWords(mergeConsole(own, page)); got != "loaded\n> 1+1\n2\nfailed" {
		t.Fatalf("lines = %q", got)
	}
	if own[0].text != "> 1+1" || page[1].text != "failed" {
		t.Fatal("the lines they came from changed")
	}
}
