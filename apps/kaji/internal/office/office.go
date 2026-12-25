// Package office reads and edits Office documents: Excel workbooks (.xlsx), Word documents (.docx) and PowerPoint presentations (.pptx). It has no user interface and needs neither a file system nor Office.
//
// A document is loaded from its file's bytes and a set of Edits, so what a viewer shows is what Bytes writes. Only text and cell values are edited: everything else in the file is kept.
package office

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
)

// Kinds of documents.
const (
	KindWorkbook     = "xlsx"
	KindDocument     = "docx"
	KindPresentation = "pptx"
)

// maxUnpacked bounds what one document's archive may unpack to, so a small hostile file cannot take all memory.
const maxUnpacked = 256 << 20

var (
	// ErrProtected is the error for a file that is encrypted, or in the binary format Office used before 2007 whatever its name says.
	ErrProtected = errors.New("the document is password-protected or in an older Office format")
	// ErrTooLarge is the error for a document that unpacks to more than Kaji reads.
	ErrTooLarge = errors.New("the document is too large")
	// ErrNotDocument is the error for an archive that does not hold the document its name says.
	ErrNotDocument = errors.New("the file is not an Office document")
)

// KindOf returns the kind of the document at name by its extension, "" when it is none.
func KindOf(name string) string {
	switch ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), "."); ext {
	case KindWorkbook, KindDocument, KindPresentation:
		return ext
	}
	return ""
}

// Edits are the changes made to a document: the new text by the key of its paragraph or cell.
type Edits map[string]string

// ParseEdits reads what Edits.String wrote.
func ParseEdits(s string) (Edits, error) {
	if s == "" {
		return nil, nil
	}
	var e Edits
	return e, json.Unmarshal([]byte(s), &e)
}

// String writes e so that equal edits give equal strings, and none the empty one.
func (e Edits) String() string {
	if len(e) == 0 {
		return ""
	}
	b, _ := json.Marshal(map[string]string(e))
	return string(b)
}

// With returns e with the text of key set to text, or without that edit when text is original, which is what the file holds.
func (e Edits) With(key, text, original string) Edits {
	next := make(Edits, len(e)+1)
	for k, v := range e {
		next[k] = v
	}
	if text == original {
		delete(next, key)
	} else {
		next[key] = text
	}
	return next
}

// Document is a loaded document with its edits applied. It shows one state of the file: other edits take another Load. Use it from one goroutine at a time.
type Document struct {
	Kind string
	// Sheets are a workbook's visible worksheets.
	Sheets []*Sheet
	// Blocks are the content of a Word document or a presentation, in reading order.
	Blocks []Block

	texts map[string]*Paragraph
	pkg   *archive
	book  *workbook
}

// Load reads the document in data, whose name gives its kind, and applies edits.
func Load(name string, data []byte, edits Edits) (doc *Document, err error) {
	// The bytes come from anywhere, and a parser that panics on a damaged file must not take the app with it.
	defer func() {
		if r := recover(); r != nil {
			doc, err = nil, fmt.Errorf("damaged document: %v", r)
		}
	}()
	if bytes.HasPrefix(data, []byte("\xd0\xcf\x11\xe0")) {
		return nil, ErrProtected
	}
	kind := KindOf(name)
	switch kind {
	case KindWorkbook:
		doc = &Document{Kind: kind}
		err = doc.loadWorkbook(data, edits)
	case KindDocument, KindPresentation:
		var pkg *archive
		pkg, err = openArchive(data)
		if err != nil {
			return nil, err
		}
		doc = &Document{Kind: kind, pkg: pkg}
		if len(edits) > 0 {
			doc.texts = make(map[string]*Paragraph, 64)
		}
		if kind == KindDocument {
			err = doc.loadWord(edits)
		} else {
			err = doc.loadSlides(edits)
		}
	default:
		if _, err := openArchive(data); err != nil {
			return nil, err
		}
		err = fmt.Errorf("%s is not an Office document", name)
	}
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func (d *Document) ensureTexts() {
	if d.texts != nil {
		return
	}
	d.texts = make(map[string]*Paragraph, len(d.Blocks))
	indexBlockTexts(d.texts, d.Blocks)
}

func indexBlockTexts(m map[string]*Paragraph, blocks []Block) {
	for i := range blocks {
		b := &blocks[i]
		if b.Paragraph != nil {
			m[b.Paragraph.Key] = b.Paragraph
		} else if b.Table != nil {
			for r := range b.Table.Rows {
				for c := range b.Table.Rows[r] {
					indexBlockTexts(m, b.Table.Rows[r][c].Blocks)
				}
			}
		}
	}
}

// Text returns what an editor of key starts with: a paragraph's text, or what was typed into a cell.
func (d *Document) Text(key string) string {
	if d.book != nil {
		return d.book.input(key)
	}
	d.ensureTexts()
	if p := d.texts[key]; p != nil {
		return p.Text()
	}
	return ""
}

// Runs returns the formatted text of the paragraph key.
func (d *Document) Runs(key string) []Run {
	d.ensureTexts()
	if p := d.texts[key]; p != nil {
		return p.Runs
	}
	return nil
}

// Bytes writes the document as a file.
func (d *Document) Bytes() ([]byte, error) {
	if d.book != nil {
		return d.book.bytes()
	}
	return d.pkg.bytes()
}

// Media returns the contents of a picture that a Block names.
func (d *Document) Media(part string) ([]byte, error) {
	if d.pkg == nil {
		return nil, fmt.Errorf("the document has no part %s", part)
	}
	return d.pkg.read(part)
}
