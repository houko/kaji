package office

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

const relsHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
const relType = `http://schemas.openxmlformats.org/officeDocument/2006/relationships/`

// pack zips parts, given as name and content in turn.
func pack(t testing.TB, parts ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < len(parts); i += 2 {
		w, err := zw.Create(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, parts[i+1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func unpack(t testing.TB, data []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

func docx(t testing.TB, body string) []byte {
	return pack(t,
		"_rels/.rels", relsHead+`<Relationship Id="rId1" Type="`+relType+`officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels", relsHead+`<Relationship Id="s" Type="`+relType+`styles" Target="styles.xml"/><Relationship Id="n" Type="`+relType+`numbering" Target="numbering.xml"/><Relationship Id="p" Type="`+relType+`image" Target="media/image1.png"/></Relationships>`,
		"word/document.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><w:body>`+body+`<w:sectPr/></w:body></w:document>`,
		"word/styles.xml", `<w:styles xmlns:w="w"><w:style w:type="paragraph" w:styleId="H2"><w:name w:val="heading 2"/></w:style><w:style w:type="paragraph" w:styleId="Mine"><w:name w:val="Mine"/><w:basedOn w:val="H2"/></w:style></w:styles>`,
		"word/numbering.xml", `<w:numbering xmlns:w="w"><w:abstractNum w:abstractNumId="7"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/></w:lvl><w:lvl w:ilvl="1"><w:numFmt w:val="lowerRoman"/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="7"/></w:num></w:numbering>`,
		"word/media/image1.png", "\x89PNG picture",
		"custom/unknown.bin", "kept as it is",
	)
}

func load(t testing.TB, name string, data []byte, edits Edits) *Document {
	t.Helper()
	d, err := Load(name, data, edits)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func saved(t testing.TB, d *Document) []byte {
	t.Helper()
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWordContent(t *testing.T) {
	d := load(t, "a.DOCX", docx(t, `
<w:p><w:pPr><w:pStyle w:val="Mine"/><w:jc w:val="center"/></w:pPr><w:r><w:t>Plan</w:t></w:r></w:p>
<w:p><w:r><w:t xml:space="preserve">a </w:t></w:r><w:r><w:rPr><w:b/><w:i w:val="0"/><w:color w:val="FF0000"/></w:rPr><w:t>bold</w:t><w:br/><w:t>line</w:t></w:r><w:del><w:r><w:delText>gone</w:delText></w:r></w:del><w:moveFrom><w:r><w:t>moved</w:t></w:r></w:moveFrom><w:ins><w:r><w:t>new</w:t></w:r></w:ins></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>one</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>sub</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>two</w:t></w:r></w:p>
<w:p><w:r><w:drawing><extent cx="1270000" cy="635000"/><a:blip r:embed="p"/></w:drawing></w:r></w:p>
<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`), nil)
	if len(d.Blocks) != 7 {
		t.Fatalf("%d blocks: %+v", len(d.Blocks), d.Blocks)
	}
	if p := d.Blocks[0].Paragraph; p.Heading != 2 || p.Align != "center" || p.Text() != "Plan" {
		t.Fatalf("heading = %+v", p)
	}
	want := []Run{{Text: "a "}, {Text: "bold\nline", Bold: true, Color: "FF0000"}, {Text: "new"}}
	if p := d.Blocks[1].Paragraph; !slices.Equal(p.Runs, want) {
		t.Fatalf("runs = %+v", p.Runs)
	}
	for i, marker := range []string{"1.", "i.", "2."} {
		if p := d.Blocks[2+i].Paragraph; p.Marker != marker {
			t.Errorf("list item %d has the marker %q, not %q", i, p.Marker, marker)
		}
	}
	pic := d.Blocks[5].Picture
	if pic == nil || pic.Width != 100 || pic.Height != 50 {
		t.Fatalf("picture = %+v", pic)
	}
	if b, err := d.Media(pic.Part); err != nil || string(b) != "\x89PNG picture" {
		t.Fatalf("media = %q, %v", b, err)
	}
	if c := d.Blocks[6].Table.Rows[0][0]; c.Span != 2 || c.Blocks[0].Paragraph.Text() != "cell" {
		t.Fatalf("cell = %+v", c)
	}
}

// Every edit must read back as what was typed, and leave the formatting of the words it does not touch.
func TestWordEdits(t *testing.T) {
	const mixed = `<w:p><w:pPr><w:jc w:val="left"/></w:pPr><w:bookmarkStart w:id="0"/><w:r><w:t xml:space="preserve">The </w:t></w:r><w:hyperlink><w:r><w:rPr><w:b/></w:rPr><w:t>big</w:t><w:tab/><w:t>red</w:t></w:r></w:hyperlink><w:r><w:t xml:space="preserve"> fox</w:t></w:r></w:p>`
	const old = "The big\tred fox"
	for _, text := range []string{
		"The big\tred foxes", "The big\tred", "big\tred fox", "", "The bigred fox", "The bigger\tred fox", "A\nThe big\tred fox", "The b\nig\tred fox",
		"The big\tred fox\n", "\tThe big\tred fox", "The big\t\tred fox", "completely\nnew\ttext", "The 大きい\tred fox", " x ", "The big\nred fox", "<&>\"'",
	} {
		data := docx(t, mixed+`<w:p><w:r><w:t>next</w:t></w:r></w:p>`)
		first := load(t, "a.docx", data, nil)
		key := first.Blocks[0].Paragraph.Key
		if first.Text(key) != old {
			t.Fatalf("text = %q", first.Text(key))
		}
		out := saved(t, load(t, "a.docx", data, Edits{key: text}))
		again := load(t, "a.docx", out, nil)
		if got := again.Text(key); got != text {
			t.Errorf("wrote %q, read %q", text, got)
		}
		if got := again.Blocks[1].Paragraph.Text(); got != "next" {
			t.Errorf("after %q the next paragraph reads %q", text, got)
		}
		before, after := unpack(t, data), unpack(t, out)
		for name := range before {
			if name != "word/document.xml" && before[name] != after[name] {
				t.Errorf("%s changed", name)
			}
		}
		if !strings.Contains(after["word/document.xml"], "bookmarkStart") || !strings.Contains(after["word/document.xml"], "<w:sectPr/>") {
			t.Errorf("after %q the document lost what is not text", text)
		}
	}
	d := load(t, "a.docx", docx(t, mixed), Edits{"word/document.xml#0": "The big\tred foxes"})
	if want := []Run{{Text: "The "}, {Text: "big\tred", Bold: true}, {Text: " foxes"}}; !slices.Equal(d.Blocks[0].Paragraph.Runs, want) {
		t.Fatalf("runs = %+v", d.Blocks[0].Paragraph.Runs)
	}
}

func TestWordEditOfEmptyParagraph(t *testing.T) {
	data := docx(t, `<w:p><w:pPr><w:rPr><w:b/></w:rPr></w:pPr></w:p><w:p/>`)
	d := load(t, "a.docx", data, Edits{"word/document.xml#0": "bold", "word/document.xml#1": "a\nb\x01"})
	if want := []Run{{Text: "bold", Bold: true}}; !slices.Equal(d.Blocks[0].Paragraph.Runs, want) {
		t.Fatalf("runs = %+v", d.Blocks[0].Paragraph.Runs)
	}
	if got := d.Blocks[1].Paragraph.Text(); got != "a\nb" {
		t.Fatalf("text = %q", got)
	}
}

func pptx(t testing.TB) []byte {
	const ns = `xmlns:p="p" xmlns:a="a" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	return pack(t,
		"_rels/.rels", relsHead+`<Relationship Id="rId1" Type="`+relType+`officeDocument" Target="/ppt/presentation.xml"/></Relationships>`,
		"ppt/presentation.xml", `<p:presentation `+ns+`><p:sldIdLst><p:sldId id="256" r:id="b"/><p:sldId id="257" r:id="a"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels", relsHead+`<Relationship Id="a" Type="`+relType+`slide" Target="slides/slide1.xml"/><Relationship Id="b" Type="`+relType+`slide" Target="slides/slide2.xml"/></Relationships>`,
		"ppt/slides/slide1.xml", `<p:sld `+ns+`><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>Second</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
		"ppt/slides/slide2.xml", `<p:sld `+ns+`><p:cSld><p:spTree>
<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:rPr b="1"/><a:t>Results</a:t></a:r><a:br/><a:r><a:t>2026</a:t></a:r><a:endParaRPr lang="en"/></a:p></p:txBody></p:sp>
<p:sp><p:nvSpPr><p:nvPr><p:ph idx="1"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:pPr lvl="1"/><a:r><a:t>Point</a:t></a:r></a:p><a:p><a:endParaRPr b="1"/></a:p></p:txBody></p:sp>
<p:sp><p:nvSpPr><p:nvPr><p:ph type="sldNum"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>7</a:t></a:r></a:p></p:txBody></p:sp>
<p:graphicFrame><a:graphic><a:graphicData><a:tbl><a:tr><a:tc><a:txBody><a:p><a:r><a:t>cell</a:t></a:r></a:p></a:txBody></a:tc></a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>
</p:spTree></p:cSld></p:sld>`,
		"ppt/slides/_rels/slide2.xml.rels", relsHead+`<Relationship Id="n" Type="`+relType+`notesSlide" Target="../notesSlides/notesSlide1.xml"/></Relationships>`,
		"ppt/notesSlides/notesSlide1.xml", `<p:notes `+ns+`><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="body"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>Say hello</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:notes>`,
	)
}

func TestSlides(t *testing.T) {
	data := pptx(t)
	d := load(t, "a.pptx", data, nil)
	var got []string
	for _, b := range d.Blocks {
		switch {
		case b.Slide > 0:
			got = append(got, "slide")
		case b.Notes:
			got = append(got, "notes")
		case b.Table != nil:
			got = append(got, "table:"+b.Table.Rows[0][0].Blocks[0].Paragraph.Text())
		default:
			got = append(got, b.Paragraph.Marker+b.Paragraph.Text())
		}
	}
	// The slides come in the presentation's order, which is not that of their file names, and the slide number is left out.
	if want := []string{"slide", "Results\n2026", "•Point", "", "table:cell", "notes", "•Say hello", "slide", "Second"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	const s2, notes = "ppt/slides/slide2.xml", "ppt/notesSlides/notesSlide1.xml"
	edits := Edits{s2 + "#0": "\nBest results\n2027", s2 + "#2": "Another\npoint", s2 + "#3": "4 < 5", notes + "#0": "Say goodbye"}
	out := saved(t, load(t, "a.pptx", data, edits))
	again := load(t, "a.pptx", out, nil)
	for key, text := range edits {
		if got := again.Text(key); got != text {
			t.Errorf("%s: wrote %q, read %q", key, text, got)
		}
	}
	after := unpack(t, out)
	if after["ppt/slides/slide1.xml"] != unpack(t, data)["ppt/slides/slide1.xml"] {
		t.Error("a slide without edits changed")
	}
	// The schema wants endParaRPr last.
	if x := after[s2]; strings.Contains(x, `<a:endParaRPr b="1"/><`) && !strings.Contains(x, `<a:endParaRPr b="1"/></a:p>`) {
		t.Errorf("text after the end of its paragraph: %s", x)
	}
}

func workbookFile(t testing.TB) []byte {
	t.Helper()
	f := excelize.NewFile()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "112233"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFEE00"}}, Alignment: &excelize.Alignment{Horizontal: "center"}})
	must(err)
	date, err := f.NewStyle(&excelize.Style{NumFmt: 14})
	must(err)
	asText, err := f.NewStyle(&excelize.Style{NumFmt: 49})
	must(err)
	must(f.SetSheetRow("Sheet1", "A1", &[]any{"Item", "Count", "Double"}))
	must(f.SetCellStyle("Sheet1", "A1", "C1", bold))
	for i, cell := range []string{"A2", "A3", "A4"} {
		must(f.SetCellStr("Sheet1", cell, string(rune('a'+i))))
	}
	must(f.SetCellInt("Sheet1", "B2", 1))
	must(f.SetCellInt("Sheet1", "B3", 2))
	must(f.SetCellInt("Sheet1", "B4", 3))
	kind, ref := excelize.STCellFormulaTypeShared, "C2:C4"
	must(f.SetCellFormula("Sheet1", "C2", "B2*2", excelize.FormulaOpts{Type: &kind, Ref: &ref}))
	must(f.SetCellFormula("Sheet1", "B5", "SUM(B2:B4)"))
	must(f.SetCellInt("Sheet1", "D2", 46023))
	must(f.SetCellStyle("Sheet1", "D2", "D2", date))
	must(f.SetCellStyle("Sheet1", "D3", "D3", asText))
	must(f.MergeCell("Sheet1", "A6", "B7"))
	must(f.SetCellStr("Sheet1", "A6", "merged"))
	_, err = f.NewSheet("It's! more")
	must(err)
	must(f.SetCellFormula("It's! more", "A1", "Sheet1!B5+1"))
	_, err = f.NewSheet("secret")
	must(err)
	must(f.SetSheetVisible("secret", false))
	must(f.AddChart("Sheet1", "F2", &excelize.Chart{Type: excelize.Col, Series: []excelize.ChartSeries{{Name: "Sheet1!$B$1", Values: "Sheet1!$B$2:$B$4"}}}))
	b, err := f.WriteToBuffer()
	must(err)
	return b.Bytes()
}

func TestWorkbook(t *testing.T) {
	data := workbookFile(t)
	d := load(t, "a.xlsx", data, nil)
	if len(d.Sheets) != 2 || d.Sheets[1].Name != "It's! more" {
		t.Fatalf("sheets = %+v", d.Sheets)
	}
	s := d.Sheets[0]
	// The file has no results for its formulas, so they are worked out.
	if s.Rows[1][2] != "2" || s.Rows[3][2] != "6" || s.Rows[4][1] != "6" || d.Sheets[1].Rows[0][0] != "7" {
		t.Fatalf("rows = %q, %q", s.Rows, d.Sheets[1].Rows)
	}
	if l := s.Look(0, 0); !l.Bold || l.Color != "112233" || l.Fill != "FFEE00" || l.Align != "center" {
		t.Fatalf("look = %+v", l)
	}
	if k := s.CellKey(6, 1); k != "Sheet1!A6" {
		t.Fatalf("a covered cell has the key %s", k)
	}
	for key, want := range map[string]string{"Sheet1!A2": "a", "Sheet1!B2": "1", "Sheet1!C3": "=B3*2", "Sheet1!D2": "2026-01-01", "Sheet1!Z99": "", "It's! more!A1": "=Sheet1!B5+1"} {
		if got := d.Text(key); got != want {
			t.Errorf("%s edits as %q, not %q", key, got, want)
		}
	}
}

func TestWorkbookEdits(t *testing.T) {
	data := workbookFile(t)
	edits := Edits{
		"Sheet1!B2": "10", "Sheet1!C2": "=B2*3", "Sheet1!A2": "", "Sheet1!D2": "2026-12-25", "Sheet1!D3": "12", "Sheet1!A3": "007", "Sheet1!A4": "'12",
		"Sheet1!E9": "7%", "Sheet1!E10": "TRUE", "Sheet1!E11": "4111111111111111", "Sheet1!E12": "-1.50", "Sheet1!E13": "1-2", "It's! more!B2": "=A1*2",
	}
	out := saved(t, load(t, "a.xlsx", data, edits))
	d := load(t, "a.xlsx", out, nil)
	for key, want := range map[string]string{
		"Sheet1!B2": "10", "Sheet1!C2": "=B2*3", "Sheet1!A2": "", "Sheet1!D2": "2026-12-25", "Sheet1!A3": "007", "Sheet1!A4": "'12", "Sheet1!E9": "0.07", "Sheet1!E10": "TRUE",
		"Sheet1!E11": "4111111111111111", "Sheet1!E12": "-1.5", "Sheet1!E13": "1-2",
		// The other cells of the shared formula C2 defined keep theirs.
		"Sheet1!C3": "=B3*2", "Sheet1!C4": "=B4*2",
	} {
		if got := d.Text(key); got != want {
			t.Errorf("%s edits as %q, not %q", key, got, want)
		}
	}
	s := d.Sheets[0]
	if s.Rows[1][2] != "30" || s.Rows[2][2] != "4" || s.Rows[4][1] != "15" || d.Sheets[1].Rows[1][1] != "32" {
		t.Fatalf("results = %q, %q", s.Rows, d.Sheets[1].Rows)
	}
	if !s.Look(0, 0).Bold {
		t.Error("the header lost its style")
	}
	after := unpack(t, out)
	if after["xl/charts/chart1.xml"] != unpack(t, data)["xl/charts/chart1.xml"] {
		t.Error("the chart changed")
	}
	if !strings.Contains(after["xl/workbook.xml"], `fullCalcOnLoad="1"`) && !strings.Contains(after["xl/workbook.xml"], `fullCalcOnLoad="true"`) {
		t.Error("Excel is not told to calculate the workbook")
	}
}

// What an editor shows for a cell must give the same cell when typed back.
func TestWorkbookInputRoundTrip(t *testing.T) {
	f := excelize.NewFile()
	for i, v := range []any{"text", "12", "007", "TRUE", "=not a formula", "'quoted", "2026-01-01", 12.5, 1e21, true, false, "50%"} {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetCellValue("Sheet1", cell, v); err != nil {
			t.Fatal(err)
		}
	}
	b, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	d := load(t, "a.xlsx", b.Bytes(), nil)
	edits := Edits{}
	for r := range 12 {
		key := d.Sheets[0].CellKey(r, 0)
		edits[key] = d.Text(key)
	}
	again := load(t, "a.xlsx", b.Bytes(), edits)
	for r := range d.Sheets[0].Rows {
		if !slices.Equal(d.Sheets[0].Rows[r], again.Sheets[0].Rows[r]) {
			t.Errorf("row %d was %q and is %q", r, d.Sheets[0].Rows[r], again.Sheets[0].Rows[r])
		}
		cell, _ := excelize.CoordinatesToCellName(1, r+1)
		was, _ := d.book.excelizeFile().GetCellType("Sheet1", cell)
		if is, _ := again.book.excelizeFile().GetCellType("Sheet1", cell); is != was {
			t.Errorf("%s was of type %v and is of %v", cell, was, is)
		}
	}
}

func TestDamagedFiles(t *testing.T) {
	good := docx(t, `<w:p/>`)
	for name, data := range map[string][]byte{"empty": nil, "text": []byte("hello"), "cut": good[:len(good)/2], "other zip": pack(t, "a.txt", "a")} {
		for _, kind := range []string{"a.docx", "a.xlsx", "a.pptx"} {
			if _, err := Load(kind, data, nil); err == nil {
				t.Errorf("%s opened as %s", name, kind)
			}
		}
	}
	if _, err := Load("a.docx", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1 encrypted"), nil); !errors.Is(err, ErrProtected) {
		t.Errorf("an encrypted file: %v", err)
	}
	if _, err := Load("a.pptx", good, nil); err == nil {
		t.Error("a Word document opened as a presentation")
	}
}

func TestEdits(t *testing.T) {
	e := Edits(nil).With("b", "2", "1").With("a", "x", "")
	if got := e.String(); got != `{"a":"x","b":"2"}` {
		t.Fatal(got)
	}
	back, err := ParseEdits(e.String())
	if err != nil || back["b"] != "2" {
		t.Fatal(back, err)
	}
	if got := back.With("a", "", "").With("b", "1", "1").String(); got != "" {
		t.Fatalf("no edits are %q", got)
	}
}

func FuzzSetText(f *testing.F) {
	f.Add("The big fox", "The\nbig\tfox")
	f.Add("a\nb", "\n")
	f.Fuzz(func(t *testing.T, first, second string) {
		data := docx(t, `<w:p><w:r><w:t>one</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:br/><w:t>two</w:t></w:r></w:p>`)
		for _, text := range []string{first, second} {
			out := saved(t, load(t, "a.docx", data, Edits{"word/document.xml#0": text}))
			if got := load(t, "a.docx", out, nil).Text("word/document.xml#0"); got != clean(text) {
				t.Fatalf("wrote %q, read %q", clean(text), got)
			}
			data = out
		}
	})
}
