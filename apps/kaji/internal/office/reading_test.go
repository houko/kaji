package office

import (
	"bytes"
	"context"
	"testing"

	"github.com/xuri/excelize/v2"
)

// results reads the saved value of each cell, as a viewer that calculates nothing does.
func results(t *testing.T, data []byte, cells ...string) []string {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	for _, cell := range cells {
		sheet, at := splitKey(cell)
		v, err := f.GetCellValue(sheet, at, rawValues)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func TestReadingFillsMissingResults(t *testing.T) {
	f := excelize.NewFile()
	for cell, v := range map[string]any{"A1": 2, "A2": 3.5, "B1": "x"} {
		if err := f.SetCellValue("Sheet1", cell, v); err != nil {
			t.Fatal(err)
		}
	}
	for cell, formula := range map[string]string{"C1": "SUM(A1:A2)", "C2": "C1*2", "C3": `"00"&7`, "C4": "A1>1", "C5": "1/0", "C6": "NOSUCHFUNCTION(A1)"} {
		if err := f.SetCellFormula("Sheet1", cell, formula); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	cells := []string{"Sheet1!C1", "Sheet1!C2", "Sheet1!C3", "Sheet1!C4", "Sheet1!C5"}
	out, err := Reading(t.Context(), "a.xlsx", buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"5.5", "11", "007", "1", "#DIV/0!"}
	for i, got := range results(t, out, cells...) {
		if got != want[i] {
			t.Errorf("%s is %q, want %q", cells[i], got, want[i])
		}
	}
	if got := results(t, out, "Sheet1!C6")[0]; got == "" {
		t.Error("a formula that cannot be calculated shows nothing")
	}
	// Nothing is missing any more, so the file is left alone.
	again, err := Reading(t.Context(), "a.xlsx", out, nil)
	if err != nil || !bytes.Equal(again, out) {
		t.Fatalf("a workbook with all its results was changed: %v", err)
	}
	edited, err := Reading(t.Context(), "a.xlsx", buf.Bytes(), Edits{"Sheet1!A1": "10"})
	if err != nil {
		t.Fatal(err)
	}
	if got := results(t, edited, "Sheet1!C1", "Sheet1!C2"); got[0] != "13.5" || got[1] != "27" {
		t.Fatalf("after an edit the results are %q", got)
	}
}

func TestReadingLeavesOtherFilesAlone(t *testing.T) {
	doc := docx(t, `<w:p><w:r><w:t>Hello</w:t></w:r></w:p>`)
	for name, data := range map[string][]byte{"a.docx": doc, "broken.xlsx": []byte("PK\x03\x04 cut off"), "locked.xlsx": []byte("\xd0\xcf\x11\xe0 encrypted")} {
		if out, err := Reading(context.Background(), name, data, nil); err != nil || !bytes.Equal(out, data) {
			t.Errorf("%s was changed: %v", name, err)
		}
	}
	out, err := Reading(context.Background(), "a.docx", doc, Edits{"word/document.xml#0": "Goodbye"})
	if err != nil {
		t.Fatal(err)
	}
	if got := load(t, "a.docx", out, nil).Text("word/document.xml#0"); got != "Goodbye" {
		t.Fatalf("the edited document says %q", got)
	}
}
