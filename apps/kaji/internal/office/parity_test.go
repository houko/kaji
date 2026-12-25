package office

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/xuri/excelize/v2"
)

// TestStreamingWordParity verifies that the streaming read-only Word parser matches the etree path
// on both synthetic documents and real testdata/report.docx.
func TestStreamingWordParity(t *testing.T) {
	realDocx, err := os.ReadFile(filepath.Join("testdata", "report.docx"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"synthetic": docx(t, `
<w:p><w:pPr><w:pStyle w:val="Mine"/><w:jc w:val="center"/></w:pPr><w:r><w:t>Plan &amp; &lt;Goals&gt;</w:t></w:r></w:p>
<w:p><w:r><w:t xml:space="preserve">a </w:t></w:r><w:r><w:rPr><w:b/><w:i w:val="0"/><w:u w:val="single"/><w:strike/><w:color w:val="FF0000"/></w:rPr><w:t>bold</w:t><w:tab/><w:br/><w:t><![CDATA[raw<tag>&amp;]]></w:t></w:r><w:del><w:r><w:delText>gone</w:delText></w:r></w:del><w:ins><w:r><w:t>new</w:t></w:r></w:ins></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>one</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>sub</w:t></w:r></w:p>
<w:p><w:r><w:drawing><extent cx="1270000" cy="635000"/><a:blip r:embed="p"/></w:drawing></w:r></w:p>
<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`),
		"testdata/report.docx": realDocx,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			fast := load(t, "test.docx", data, nil)
			// Force etree path by passing a non-matching edit targeting the same part.
			pkg, err := openArchive(data)
			if err != nil {
				t.Fatal(err)
			}
			mainPart, err := pkg.main()
			if err != nil {
				t.Fatal(err)
			}
			slow := load(t, "test.docx", data, Edits{mainPart + "#999999": "unused"})
			if !reflect.DeepEqual(fast.Blocks, slow.Blocks) {
				t.Fatalf("blocks mismatch between streaming and etree paths\nfast=%+v\nslow=%+v", fast.Blocks, slow.Blocks)
			}
			for key := range slow.texts {
				if fast.Text(key) != slow.Text(key) {
					t.Errorf("Text(%q) = %q, want %q", key, fast.Text(key), slow.Text(key))
				}
				if !reflect.DeepEqual(fast.Runs(key), slow.Runs(key)) {
					t.Errorf("Runs(%q) = %+v, want %+v", key, fast.Runs(key), slow.Runs(key))
				}
			}
		})
	}
}

// TestStreamingSlidesParity verifies that the streaming read-only PPTX parser matches the etree path
// on both synthetic decks and real testdata/deck.pptx.
func TestStreamingSlidesParity(t *testing.T) {
	realPptx, err := os.ReadFile(filepath.Join("testdata", "deck.pptx"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"synthetic":          pptx(t),
		"testdata/deck.pptx": realPptx,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			fast := load(t, "test.pptx", data, nil)
			pkg, err := openArchive(data)
			if err != nil {
				t.Fatal(err)
			}
			// Force etree path on every slide and notes part via non-matching paragraph keys.
			edits := Edits{}
			for part := range pkg.files {
				edits[part+"#999999"] = "unused"
			}
			slow := load(t, "test.pptx", data, edits)
			if !reflect.DeepEqual(fast.Blocks, slow.Blocks) {
				t.Fatalf("blocks mismatch between streaming and etree paths")
			}
			for key := range slow.texts {
				if fast.Text(key) != slow.Text(key) {
					t.Errorf("Text(%q) = %q, want %q", key, fast.Text(key), slow.Text(key))
				}
				if !reflect.DeepEqual(fast.Runs(key), slow.Runs(key)) {
					t.Errorf("Runs(%q) = %+v, want %+v", key, fast.Runs(key), slow.Runs(key))
				}
			}
		})
	}
}

// TestFastWorkbookParity verifies that the single-pass fast workbook loader matches excelize's
// GetRows/GetMergeCells/GetCellStyle/input behavior on synthetic and real workbooks.
func TestFastWorkbookParity(t *testing.T) {
	realXlsx, err := os.ReadFile(filepath.Join("testdata", "budget.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"workbookFile":         workbookFile(t),
		"testdata/budget.xlsx": realXlsx,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			fast := load(t, "test.xlsx", data, nil)
			// Build reference via legacy excelize sheet() path.
			f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxUnpacked, UnzipXMLSizeLimit: maxUnpacked})
			if err != nil {
				t.Fatal(err)
			}
			refBook := &workbook{file: f, looks: map[int]Look{}, dates: map[int]bool{}, textFmt: map[int]bool{}}
			var refSheets []*Sheet
			for _, sname := range f.GetSheetList() {
				if visible, err := f.GetSheetVisible(sname); err == nil && !visible {
					continue
				}
				refSheets = append(refSheets, refBook.sheet(context.Background(), sname))
			}
			if len(fast.Sheets) != len(refSheets) {
				t.Fatalf("sheet count = %d, want %d", len(fast.Sheets), len(refSheets))
			}
			for i, fs := range fast.Sheets {
				rs := refSheets[i]
				if fs.Name != rs.Name || fs.Columns != rs.Columns {
					t.Fatalf("sheet %d meta: got (%q, %d), want (%q, %d)", i, fs.Name, fs.Columns, rs.Name, rs.Columns)
				}
				if !reflect.DeepEqual(fs.Rows, rs.Rows) {
					t.Fatalf("sheet %q rows mismatch:\nfast=%q\nref =%q", fs.Name, fs.Rows, rs.Rows)
				}
				if !reflect.DeepEqual(fs.merges, rs.merges) {
					t.Fatalf("sheet %q merges mismatch:\nfast=%+v\nref =%+v", fs.Name, fs.merges, rs.merges)
				}
				for c := 0; c < rs.Columns+2; c++ {
					if fw, rw := fs.Width(c), rs.Width(c); fw != rw {
						t.Errorf("%s Width(%d) = %v, want %v", fs.Name, c, fw, rw)
					}
				}
				for r := 0; r < len(rs.Rows)+2; r++ {
					for c := 0; c < rs.Columns+2; c++ {
						if fl, rl := fs.Look(r, c), rs.Look(r, c); fl != rl {
							t.Errorf("%s Look(%d,%d) = %+v, want %+v", fs.Name, r, c, fl, rl)
						}
						fk, rk := fs.CellKey(r, c), rs.CellKey(r, c)
						if fk != rk {
							t.Errorf("%s CellKey(%d,%d) = %q, want %q", fs.Name, r, c, fk, rk)
						}
						if ft, rt := fast.Text(fk), refBook.input(rk); ft != rt {
							t.Errorf("%s Text(%q) = %q, want %q", fs.Name, fk, ft, rt)
						}
					}
				}
			}
		})
	}
}

func TestXMLScannerEdgeCases(t *testing.T) {
	input := []byte(`<?xml version="1.0"?><!DOCTYPE root [<!ENTITY x "y">]><!-- comment --><ns:root a="1 &amp; &#65; &#x42;" r:id='v1'><child/><txt><![CDATA[a<b&amp;c]]></txt></ns:root>`)
	sc := newXMLScanner(input)
	var tags []string
	var attrA, attrRID, cdata string
	for {
		kind, name, attrs, text := sc.next()
		if kind == xmlEOF {
			break
		}
		switch kind {
		case xmlStart:
			tags = append(tags, "+"+string(name))
			if string(name) == "root" {
				attrA = xmlAttr(attrs, "a")
				attrRID = xmlAttrPrefixed(attrs, "id")
			}
		case xmlEnd:
			tags = append(tags, "-"+string(name))
		case xmlCData:
			cdata += string(text)
		}
	}
	if sc.err != nil {
		t.Fatalf("unexpected error: %v", sc.err)
	}
	wantTags := []string{"+root", "+child", "-child", "+txt", "-txt", "-root"}
	if !reflect.DeepEqual(tags, wantTags) {
		t.Fatalf("tags = %v, want %v", tags, wantTags)
	}
	if attrA != "1 & A B" || attrRID != "v1" || cdata != "a<b&amp;c" {
		t.Fatalf("attrs/cdata = %q, %q, %q", attrA, attrRID, cdata)
	}
	// Truncated XML must produce an error.
	bad := newXMLScanner([]byte(`<root><unclosed`))
	for {
		k, _, _, _ := bad.next()
		if k == xmlEOF {
			break
		}
	}
	if bad.err == nil {
		t.Fatal("expected error for truncated XML")
	}
}
