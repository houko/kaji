package office

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/beevik/etree"
)

// archive is the zip package of a document. Parts are parsed when asked for, and only those marked changed are written anew: every other entry is copied as it is.
type archive struct {
	zip     *zip.Reader
	files   map[string]*zip.File
	parsed  map[string]*etree.Document
	changed map[string]bool
}

func openArchive(data []byte) (*archive, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	a := &archive{zip: zr, files: map[string]*zip.File{}, parsed: map[string]*etree.Document{}, changed: map[string]bool{}}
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
	return io.ReadAll(io.LimitReader(r, maxUnpacked))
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

// links returns the relationships of part by ID, external ones left out. The package itself is the part "".
func (a *archive) links(part string) map[string]link {
	out := map[string]link{}
	root, err := a.xml(path.Join(path.Dir(part), "_rels", path.Base("/"+part)+".rels"))
	if part == "" {
		root, err = a.xml("_rels/.rels")
	}
	if err != nil {
		return out
	}
	for _, r := range root.ChildElements() {
		if strings.EqualFold(r.SelectAttrValue("TargetMode", ""), "External") {
			continue
		}
		target := r.SelectAttrValue("Target", "")
		if strings.HasPrefix(target, "/") {
			target = strings.TrimPrefix(path.Clean(target), "/")
		} else {
			target = path.Join(path.Dir(part), target)
		}
		out[r.SelectAttrValue("Id", "")] = link{path.Base(r.SelectAttrValue("Type", "")), target}
	}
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
		for _, c := range e.ChildElements() {
			if c.Tag == name {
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
	var out []*etree.Element
	for _, c := range e.ChildElements() {
		if c.Tag == "Fallback" {
			continue
		}
		if c.Tag == name {
			out = append(out, c)
		}
		if !slices.Contains(closed, c.Tag) {
			out = append(out, find(c, name, closed...)...)
		}
	}
	return out
}
