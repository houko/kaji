package office

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/beevik/etree"
)

const maxPooledZipBuf = 4 << 20

var zipBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 32<<10)
		return &b
	},
}

// archive is the zip package of a document. Parts are parsed when asked for, and only those marked changed are written anew: every other entry is copied as it is.
type archive struct {
	zip     *zip.Reader
	files   map[string]*zip.File
	parsed  map[string]*etree.Document
	rels    map[string]map[string]link
	changed map[string]bool
}

func checkZipSize(data []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	var total uint64
	for _, f := range zr.File {
		if total += f.UncompressedSize64; f.UncompressedSize64 > maxUnpacked || total > maxUnpacked {
			return ErrTooLarge
		}
	}
	return nil
}

func openArchive(data []byte) (*archive, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	a := &archive{
		zip:     zr,
		files:   make(map[string]*zip.File, len(zr.File)),
		parsed:  map[string]*etree.Document{},
		rels:    map[string]map[string]link{},
		changed: map[string]bool{},
	}
	total := uint64(0)
	for _, f := range zr.File {
		// The reader fails an entry that unpacks to more than its header says.
		if total += f.UncompressedSize64; f.UncompressedSize64 > maxUnpacked || total > maxUnpacked {
			return nil, ErrTooLarge
		}
		a.files[f.Name] = f
	}
	return a, nil
}

func (a *archive) read(name string) ([]byte, error) {
	f := a.files[name]
	if f == nil {
		return nil, fmt.Errorf("the document has no part %s", name)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if sz := f.UncompressedSize64; sz > 0 && sz <= maxUnpacked {
		buf := make([]byte, int(sz))
		n, err := io.ReadFull(io.LimitReader(r, maxUnpacked), buf)
		if err == nil {
			return buf, nil
		}
		if err == io.ErrUnexpectedEOF || err == io.EOF {
			return buf[:n], nil
		}
		return nil, err
	}
	return io.ReadAll(io.LimitReader(r, maxUnpacked))
}

// readPooled reads a zip part into a pooled buffer for transient streaming scans.
// Callers must invoke release when finished and must not retain slices aliasing the returned buffer.
func (a *archive) readPooled(name string) (data []byte, release func(), err error) {
	f := a.files[name]
	if f == nil {
		return nil, nil, fmt.Errorf("the document has no part %s", name)
	}
	sz := f.UncompressedSize64
	if sz == 0 || sz > maxPooledZipBuf {
		b, err := a.read(name)
		return b, func() {}, err
	}
	r, err := f.Open()
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	bp := zipBufPool.Get().(*[]byte)
	buf := *bp
	want := int(sz)
	if cap(buf) < want {
		buf = make([]byte, want)
	} else {
		buf = buf[:want]
	}
	n, err := io.ReadFull(io.LimitReader(r, maxUnpacked), buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		*bp = buf[:0]
		zipBufPool.Put(bp)
		return nil, nil, err
	}
	*bp = buf[:n]
	return buf[:n], func() {
		*bp = (*bp)[:0]
		zipBufPool.Put(bp)
	}, nil
}

// xml returns the root element of a part.
func (a *archive) xml(name string) (*etree.Element, error) {
	doc := a.parsed[name]
	if doc == nil {
		data, err := a.read(name)
		if err != nil {
			return nil, err
		}
		doc = etree.NewDocument()
		doc.ReadSettings.PreserveCData = true
		if err := doc.ReadFromBytes(data); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		a.parsed[name] = doc
	}
	if doc.Root() == nil {
		return nil, fmt.Errorf("%s is empty", name)
	}
	return doc.Root(), nil
}

func (a *archive) bytes() ([]byte, error) {
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range a.zip.File {
		if !a.changed[f.Name] {
			if err := zw.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err := a.parsed[f.Name].WriteTo(w); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// link is a relationship of one part to another.
type link struct{ kind, target string }

// readLinks parses the relationships of part without mutating a.rels (safe for concurrent readers).
func (a *archive) readLinks(part string) map[string]link {
	relPart := "_rels/.rels"
	if part != "" {
		relPart = path.Join(path.Dir(part), "_rels", path.Base("/"+part)+".rels")
	}
	if a.files[relPart] == nil {
		return nil
	}
	data, release, err := a.readPooled(relPart)
	if err != nil {
		return nil
	}
	defer release()
	out := make(map[string]link, 4)
	baseDir := path.Dir(part)
	sc := newXMLScanner(data)
	depth := 0
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		switch kind {
		case xmlStart:
			depth++
			if depth == 2 && string(name) == "Relationship" {
				idB, typB, targetB, modeB := scanRelAttrs(attrs)
				if len(modeB) > 0 && equalFoldASCII(modeB, "External") {
					continue
				}
				target := xmlUnescapeString(targetB)
				if strings.HasPrefix(target, "/") {
					target = strings.TrimPrefix(path.Clean(target), "/")
				} else {
					target = path.Join(baseDir, target)
				}
				out[xmlUnescapeString(idB)] = link{path.Base(xmlUnescapeString(typB)), target}
			}
		case xmlEnd:
			depth--
		}
	}
	if sc.err != nil {
		return nil
	}
	return out
}

// links returns the relationships of part by ID, external ones left out. The package itself is the part "".
func (a *archive) links(part string) map[string]link {
	if cached, ok := a.rels[part]; ok {
		return cached
	}
	out := a.readLinks(part)
	a.rels[part] = out
	return out
}

// linked returns the first part that part has a relationship of kind to, "" for none.
func (a *archive) linked(part, kind string) string {
	for _, l := range a.links(part) {
		if l.kind == kind {
			return l.target
		}
	}
	return ""
}

// main returns the part the package opens with.
func (a *archive) main() (string, error) {
	if p := a.linked("", "officeDocument"); p != "" {
		return p, nil
	}
	return "", ErrNotDocument
}

// The helpers below find elements by local name: files in the strict variant of the format use other namespaces and any file may use other prefixes.

func child(e *etree.Element, names ...string) *etree.Element {
	for _, name := range names {
		if e == nil {
			return nil
		}
		var next *etree.Element
		for _, tok := range e.Child {
			if c, ok := tok.(*etree.Element); ok && c.Tag == name {
				next = c
				break
			}
		}
		e = next
	}
	return e
}

// attr returns the attribute of e by local name.
func attr(e *etree.Element, name string) string {
	if e != nil {
		for _, a := range e.Attr {
			if a.Key == name {
				return a.Value
			}
		}
	}
	return ""
}

// relAttr returns the attribute of e that names a relationship, which has the local name name and, unlike a plain attribute of that name, a prefix.
func relAttr(e *etree.Element, name string) string {
	if e != nil {
		for _, a := range e.Attr {
			if a.Key == name && a.Space != "" {
				return a.Value
			}
		}
	}
	return ""
}

// find returns the elements named name under e in document order, without the fallbacks that repeat content for older programs. It does not look inside the elements named in closed.
func find(e *etree.Element, name string, closed ...string) []*etree.Element {
	return findInto(nil, e, name, closed)
}

func findInto(out []*etree.Element, e *etree.Element, name string, closed []string) []*etree.Element {
	for _, tok := range e.Child {
		c, ok := tok.(*etree.Element)
		if !ok || c.Tag == "Fallback" {
			continue
		}
		if c.Tag == name {
			out = append(out, c)
		}
		if len(closed) == 0 || !slices.Contains(closed, c.Tag) {
			out = findInto(out, c, name, closed)
		}
	}
	return out
}
