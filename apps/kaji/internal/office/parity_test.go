package office

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func TestParallelSlidesAndLazyExcelizeParity(t *testing.T) {
	// Verify parallel PPTX loading (>= 4 slides) matches etree path exactly.
	const ns = `xmlns:p="p" xmlns:a="a" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	var sldIds, presRels strings.Builder
	parts := []string{
		"_rels/.rels", relsHead + `<Relationship Id="rId1" Type="` + relType + `officeDocument" Target="/ppt/presentation.xml"/></Relationships>`,
	}
	for i := 1; i <= 10; i++ {
		rid := fmt.Sprintf("rId%d", i)
		sldIds.WriteString(fmt.Sprintf(`<p:sldId id="%d" r:id="%s"/>`, 255+i, rid))
		presRels.WriteString(fmt.Sprintf(`<Relationship Id="%s" Type="%sslide" Target="slides/slide%d.xml"/>`, rid, relType, i))
		parts = append(parts,
			fmt.Sprintf("ppt/slides/slide%d.xml", i),
			fmt.Sprintf(`<p:sld %s><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:rPr b="1"/><a:t>Title %d &amp; Info</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`, ns, i),
			fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", i),
			relsHead+fmt.Sprintf(`<Relationship Id="n" Type="%snotesSlide" Target="../notesSlides/notesSlide%d.xml"/></Relationships>`, relType, i),
			fmt.Sprintf("ppt/notesSlides/notesSlide%d.xml", i),
			fmt.Sprintf(`<p:notes %s><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="body"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>Notes %d</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:notes>`, ns, i),
		)
	}
	parts = append(parts,
		"ppt/presentation.xml", `<p:presentation `+ns+`><p:sldIdLst>`+sldIds.String()+`</p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels", relsHead+presRels.String()+`</Relationships>`,
	)
	deck := pack(t, parts...)
	fast := load(t, "multi.pptx", deck, nil)
	if fast.texts != nil {
		t.Fatal("expected lazy d.texts to remain nil after read-only Load")
	}
	pkg, err := openArchive(deck)
	if err != nil {
		t.Fatal(err)
	}
	edits := Edits{}
	for p := range pkg.files {
		edits[p+"#999999"] = "unused"
	}
	slow := load(t, "multi.pptx", deck, edits)
	if !reflect.DeepEqual(fast.Blocks, slow.Blocks) {
		t.Fatalf("parallel slides blocks mismatch")
	}
	for k := range slow.texts {
		if fast.Text(k) != slow.Text(k) {
			t.Fatalf("Text(%q) = %q, want %q", k, fast.Text(k), slow.Text(k))
		}
		if !reflect.DeepEqual(fast.Runs(k), slow.Runs(k)) {
			t.Fatalf("Runs(%q) mismatch", k)
		}
	}

	// Verify read-only workbook with standard styles & simple SUM skips eager excelize open.
	f := excelize.NewFile()
	hdr, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F4E79"}}, Alignment: &excelize.Alignment{Horizontal: "center"}})
	dt, _ := f.NewStyle(&excelize.Style{NumFmt: 14})
	_ = f.SetCellStr("Sheet1", "A1", "Name")
	_ = f.SetCellStyle("Sheet1", "A1", "A1", hdr)
	_ = f.SetCellInt("Sheet1", "B1", 46023)
	_ = f.SetCellStyle("Sheet1", "B1", "B1", dt)
	_ = f.SetCellInt("Sheet1", "C1", 10)
	_ = f.SetCellInt("Sheet1", "C2", 20)
	_ = f.SetCellFormula("Sheet1", "C3", "SUM(C1:C2)")
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	wb := load(t, "fast.xlsx", buf.Bytes(), nil)
	if wb.book.file != nil {
		t.Fatal("expected fast workbook load to avoid opening excelize eagerly")
	}
	if got := wb.Sheets[0].Look(0, 0); !got.Bold || got.Color != "FFFFFF" || got.Fill != "1F4E79" || got.Align != "center" {
		t.Fatalf("fast style mismatch: %+v", got)
	}
	if got := wb.Sheets[0].Rows[2][2]; got != "30" {
		t.Fatalf("SUM formula = %q, want 30", got)
	}
	if got := wb.Text("Sheet1!B1"); got != "2026-01-01" {
		t.Fatalf("date input = %q, want 2026-01-01", got)
	}
	if wb.book.file != nil {
		t.Fatal("expected Look/Text on fast workbook not to trigger excelize fallback")
	}
	if rawOut, err := wb.Bytes(); err != nil || len(rawOut) == 0 {
		t.Fatalf("lazy Bytes() failed: len=%d err=%v", len(rawOut), err)
	}
}

func TestArchivePooledStoreDeflateAndRelTargets(t *testing.T) {
	// Verify readPooled on both Store and Deflate zip methods, plus CRC mismatch fallback.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, tc := range []struct {
		name   string
		method uint16
		body   string
	}{
		{"stored.txt", zip.Store, "stored payload with utf-8 日本語"},
		{"deflated.txt", zip.Deflate, strings.Repeat("deflated payload ", 64)},
	} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: tc.name, Method: tc.method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, tc.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	pkg, err := openArchive(raw)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"stored.txt":   "stored payload with utf-8 日本語",
		"deflated.txt": strings.Repeat("deflated payload ", 64),
	} {
		got, bp, err := pkg.readPooled(name)
		if err != nil {
			t.Fatalf("readPooled(%s): %v", name, err)
		}
		if string(got) != want {
			releaseZipBuf(bp)
			t.Fatalf("readPooled(%s) mismatch", name)
		}
		releaseZipBuf(bp)
	}
	// Corrupt stored payload byte -> CRC mismatch must fail.
	corrupt := bytes.Clone(raw)
	idx := bytes.Index(corrupt, []byte("stored payload"))
	if idx < 0 {
		t.Fatal("stored payload not found in zip")
	}
	corrupt[idx] ^= 0xff
	badPkg, err := openArchive(corrupt)
	if err != nil {
		t.Fatal(err)
	}
	if _, bp, err := badPkg.readPooled("stored.txt"); err == nil {
		releaseZipBuf(bp)
		t.Fatal("expected CRC error on corrupted zip entry")
	}

	// Verify resolveRelTarget parity with path.Join / path.Clean.
	relCases := []struct {
		base, target, want string
	}{
		{"ppt/slides", "../notesSlides/notesSlide1.xml", "ppt/notesSlides/notesSlide1.xml"},
		{"ppt", "slides/slide1.xml", "ppt/slides/slide1.xml"},
		{".", "/ppt/presentation.xml", "ppt/presentation.xml"},
		{"word", "media/a&amp;b.png", "word/media/a&b.png"},
		{"word", "./styles.xml", "word/styles.xml"},
	}
	for _, tc := range relCases {
		if got := resolveRelTarget(tc.base, []byte(tc.target)); got != tc.want {
			t.Errorf("resolveRelTarget(%q, %q) = %q, want %q", tc.base, tc.target, got, tc.want)
		}
	}

	// Verify internRGB across >8 distinct colors (overflow map path) and invalid colors.
	var sh proseShared
	colors := []string{"112233", "223344", "334455", "445566", "556677", "667788", "778899", "8899AA", "99AABB", "AABBCC"}
	for _, c := range colors {
		if got := sh.internRGB([]byte(c)); got != c {
			t.Fatalf("internRGB(%q) = %q", c, got)
		}
		if got := sh.internRGB([]byte(c)); got != c {
			t.Fatalf("internRGB repeat(%q) = %q", c, got)
		}
	}
	for _, bad := range []string{"", "12345", "1234567", "GGGGGG"} {
		if got := sh.internRGB([]byte(bad)); got != "" {
			t.Fatalf("internRGB(%q) = %q, want empty", bad, got)
		}
	}
}
