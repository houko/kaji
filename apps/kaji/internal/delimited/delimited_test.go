package delimited

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for name, c := range map[string]struct {
		text    string
		tabs    bool
		header  []string
		rows    [][]string
		columns int
	}{
		"commas":                     {"name,price\nTea,3\n", false, []string{"name", "price"}, [][]string{{"Tea", "3"}}, 2},
		"decimal commas":             {"name;price\nTea;3,50\nJam;4,25\n", false, []string{"name", "price"}, [][]string{{"Tea", "3,50"}, {"Jam", "4,25"}}, 2},
		"commas in the text":         {"id;note\n1;red, green, blue\n2;none\n", false, []string{"id", "note"}, [][]string{{"1", "red, green, blue"}, {"2", "none"}}, 2},
		"tabs in a CSV":              {"a\tb\n1\t2\n", false, []string{"a", "b"}, [][]string{{"1", "2"}}, 2},
		"commas in a TSV":            {"a,b\tc\n1,2\t3\n", true, []string{"a,b", "c"}, [][]string{{"1,2", "3"}}, 2},
		"byte order mark, CRLF":      {"\ufeffa,b\r\n1,2\r\n", false, []string{"a", "b"}, [][]string{{"1", "2"}}, 2},
		"quotes and a line break":    {"a,b\n\"say \"\"hi\"\"\",\"two\nlines\"\n", false, []string{"a", "b"}, [][]string{{`say "hi"`, "two\nlines"}}, 2},
		"records of unequal lengths": {"a,b\n1\n1,2,3\n", false, []string{"a", "b"}, [][]string{{"1"}, {"1", "2", "3"}}, 3},
		"stray quote":                {"a,b\n5\" pipe,2\n", false, []string{"a", "b"}, [][]string{{`5" pipe`, "2"}}, 2},
		"one column":                 {"a\n1\n", false, []string{"a"}, [][]string{{"1"}}, 1},
		"nothing":                    {"\n", false, nil, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			got := Parse(c.text, c.tabs)
			if !reflect.DeepEqual(got.Header, c.header) || !reflect.DeepEqual(got.Rows, c.rows) || got.Columns != c.columns {
				t.Errorf("got %q, %q, %d columns", got.Header, got.Rows, got.Columns)
			}
		})
	}
	if short := Parse("a,b\n1\n", false); short.Cell(0, 1) != "" || short.Cell(3, 0) != "" {
		t.Error("a cell that is not in the text has text")
	}
}

func TestFind(t *testing.T) {
	const text = "\ufeffname,note,price\nTea,\"green\nand black\",3\n\nJam,plum,4\n"
	table := Parse(text, false)
	for word, want := range map[string][2]int{
		"note": {-1, 1}, "Tea": {0, 0}, "green": {0, 1}, "black": {0, 1}, "3": {0, 2}, "Jam": {1, 0}, "plum": {1, 1}, "4": {1, 2},
	} {
		at := strings.Index(text, word)
		line := strings.LastIndexByte(text[:at], '\n') + 1
		column := at - line
		if line == 0 {
			column -= len("\ufeff")
		}
		row, col, ok := table.Find(strings.Count(text[:at], "\n")+1, column)
		if !ok || [2]int{row, col} != want {
			t.Errorf("%q is in row %d, column %d (%v), want %v", word, row, col, ok, want)
		}
	}
	if _, _, ok := table.Find(90, 0); ok {
		t.Error("found a line that is not there")
	}
	if _, _, ok := Parse("", false).Find(1, 0); ok {
		t.Error("found a cell in an empty text")
	}
}
