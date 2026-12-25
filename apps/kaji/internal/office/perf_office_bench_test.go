package office

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func largeWorkbookBytes(b *testing.B) []byte {
	b.Helper()
	f := excelize.NewFile()
	headerStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F4E79"}},
		Alignment: &excelize.Alignment{Horizontal: "center"},
	})
	if err != nil {
		b.Fatal(err)
	}
	numStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Color: "222222"},
		Alignment: &excelize.Alignment{Horizontal: "right"},
	})
	if err != nil {
		b.Fatal(err)
	}
	dateStyle, err := f.NewStyle(&excelize.Style{NumFmt: 14})
	if err != nil {
		b.Fatal(err)
	}
	headers := make([]any, 16)
	for c := range headers {
		headers[c] = fmt.Sprintf("Column_%d", c+1)
	}
	if err := f.SetSheetRow("Sheet1", "A1", &headers); err != nil {
		b.Fatal(err)
	}
	if err := f.SetCellStyle("Sheet1", "A1", "P1", headerStyle); err != nil {
		b.Fatal(err)
	}
	for r := 2; r <= 301; r++ {
		row := make([]any, 16)
		row[0] = fmt.Sprintf("Item-%04d", r)
		row[1] = 45000 + r
		for c := 2; c < 14; c++ {
			if (r+c)%5 == 0 {
				row[c] = nil // sparse empty cell
			} else {
				row[c] = float64(r*c) * 1.25
			}
		}
		row[14] = fmt.Sprintf("Note for row %d", r)
		row[15] = r%2 == 0
		cell, _ := excelize.CoordinatesToCellName(1, r)
		if err := f.SetSheetRow("Sheet1", cell, &row); err != nil {
			b.Fatal(err)
		}
	}
	_ = f.SetCellStyle("Sheet1", "B2", "B301", dateStyle)
	_ = f.SetCellStyle("Sheet1", "C2", "N301", numStyle)
	for i := 0; i < 15; i++ {
		r := 305 + i*2
		_ = f.MergeCell("Sheet1", fmt.Sprintf("A%d", r), fmt.Sprintf("D%d", r+1))
		_ = f.SetCellStr("Sheet1", fmt.Sprintf("A%d", r), fmt.Sprintf("Section %d", i))
	}
	_ = f.SetCellFormula("Sheet1", "C302", "SUM(C2:C301)")
	_ = f.SetCellFormula("Sheet1", "D302", "SUM(D2:D301)")
	buf, err := f.WriteToBuffer()
	if err != nil {
		b.Fatal(err)
	}
	return buf.Bytes()
}

func largeDocxBytes(b *testing.B) []byte {
	b.Helper()
	var sb strings.Builder
	for i := range 250 {
		switch i % 10 {
		case 0:
			sb.WriteString(`<w:p><w:pPr><w:pStyle w:val="Mine"/><w:jc w:val="center"/></w:pPr><w:r><w:t>Section Heading `)
			sb.WriteString(strconv.Itoa(i))
			sb.WriteString(`</w:t></w:r></w:p>`)
		case 1, 2, 3:
			lvl := (i % 3) % 2
			sb.WriteString(`<w:p><w:pPr><w:numPr><w:ilvl w:val="`)
			sb.WriteString(strconv.Itoa(lvl))
			sb.WriteString(`"/><w:numId w:val="1"/></w:numPr></w:pPr>`)
			for j := range 8 {
				sb.WriteString(`<w:r><w:t xml:space="preserve">word`)
				sb.WriteString(strconv.Itoa(j))
				sb.WriteString(` </w:t></w:r>`)
			}
			sb.WriteString(`</w:p>`)
		case 9:
			sb.WriteString(`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Cell A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:rPr><w:b/><w:color w:val="112233"/></w:rPr><w:t>Cell B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`)
		default:
			sb.WriteString(`<w:p>`)
			for j := range 12 {
				if j%4 == 0 {
					sb.WriteString(`<w:r><w:rPr><w:b/><w:i/><w:color w:val="AA2211"/></w:rPr><w:t xml:space="preserve">bold`)
				} else {
					sb.WriteString(`<w:r><w:t xml:space="preserve">text`)
				}
				sb.WriteString(strconv.Itoa(j))
				sb.WriteString(` </w:t></w:r>`)
			}
			sb.WriteString(`</w:p>`)
		}
	}
	sb.WriteString(`<w:p><w:r><w:drawing><extent cx="1270000" cy="635000"/><a:blip r:embed="p"/></w:drawing></w:r></w:p>`)
	return docx(b, sb.String())
}

func largePptxBytes(b *testing.B) []byte {
	b.Helper()
	const ns = `xmlns:p="p" xmlns:a="a" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	const numSlides = 25
	var sldIds strings.Builder
	var presRels strings.Builder
	parts := []string{
		"_rels/.rels", relsHead + `<Relationship Id="rId1" Type="` + relType + `officeDocument" Target="/ppt/presentation.xml"/></Relationships>`,
	}
	for i := 1; i <= numSlides; i++ {
		rid := fmt.Sprintf("rId%d", i)
		sldIds.WriteString(fmt.Sprintf(`<p:sldId id="%d" r:id="%s"/>`, 255+i, rid))
		presRels.WriteString(fmt.Sprintf(`<Relationship Id="%s" Type="%sslide" Target="slides/slide%d.xml"/>`, rid, relType, i))
		var body strings.Builder
		for j := range 12 {
			body.WriteString(fmt.Sprintf(`<a:p><a:pPr lvl="%d"/><a:r><a:rPr b="1"/><a:t>Point %d.%d </a:t></a:r><a:r><a:t>details here for slide item</a:t></a:r></a:p>`, j%3, i, j))
		}
		slideXML := fmt.Sprintf(`<p:sld %s><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>Slide %d Title</a:t></a:r></a:p></p:txBody></p:sp><p:sp><p:nvSpPr><p:nvPr><p:ph idx="1"/></p:nvPr></p:nvSpPr><p:txBody>%s</p:txBody></p:sp></p:spTree></p:cSld></p:sld>`, ns, i, body.String())
		parts = append(parts, fmt.Sprintf("ppt/slides/slide%d.xml", i), slideXML)
		parts = append(parts, fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", i), relsHead+fmt.Sprintf(`<Relationship Id="n" Type="%snotesSlide" Target="../notesSlides/notesSlide%d.xml"/></Relationships>`, relType, i))
		parts = append(parts, fmt.Sprintf("ppt/notesSlides/notesSlide%d.xml", i), fmt.Sprintf(`<p:notes %s><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="body"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>Speaker notes for slide %d</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:notes>`, ns, i))
	}
	parts = append(parts,
		"ppt/presentation.xml", `<p:presentation `+ns+`><p:sldIdLst>`+sldIds.String()+`</p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels", relsHead+presRels.String()+`</Relationships>`,
	)
	return pack(b, parts...)
}

func BenchmarkLoadWorkbookLarge(b *testing.B) {
	data := largeWorkbookBytes(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc, err := Load("budget.xlsx", data, nil)
		if err != nil {
			b.Fatal(err)
		}
		if len(doc.Sheets) == 0 {
			b.Fatal("no sheets")
		}
	}
}

func BenchmarkWorkbookViewportLookWidthKey(b *testing.B) {
	data := largeWorkbookBytes(b)
	doc, err := Load("budget.xlsx", data, nil)
	if err != nil {
		b.Fatal(err)
	}
	sheet := doc.Sheets[0]
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for c := range 12 {
			_ = sheet.Width(c)
		}
		for r := range 40 {
			for c := range 12 {
				_ = sheet.Look(r, c)
				_ = sheet.CellKey(r, c)
			}
		}
	}
}

func BenchmarkWorkbookInputAndValue(b *testing.B) {
	data := largeWorkbookBytes(b)
	doc, err := Load("budget.xlsx", data, nil)
	if err != nil {
		b.Fatal(err)
	}
	keys := make([]string, 0, 100)
	for r := 1; r <= 25; r++ {
		for c := range 4 {
			keys = append(keys, doc.Sheets[0].CellKey(r, c))
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, k := range keys {
			_ = doc.Text(k)
		}
	}
}

func BenchmarkLoadWordLarge(b *testing.B) {
	data := largeDocxBytes(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc, err := Load("report.docx", data, nil)
		if err != nil {
			b.Fatal(err)
		}
		if len(doc.Blocks) == 0 {
			b.Fatal("no blocks")
		}
	}
}

func BenchmarkLoadSlidesLarge(b *testing.B) {
	data := largePptxBytes(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc, err := Load("deck.pptx", data, nil)
		if err != nil {
			b.Fatal(err)
		}
		if len(doc.Blocks) == 0 {
			b.Fatal("no blocks")
		}
	}
}
