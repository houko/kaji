//go:build !js

package cmdutil

import (
	"bytes"
	"encoding"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"unicode/utf8"
	"unsafe"

	"go.yaml.in/yaml/v3"
)

// Global output options, mirroring Paseo's `-o/--format`, `-q/--quiet` and `--no-headers`.
var (
	FlagFormat    string
	FlagQuiet     bool
	FlagNoHeaders bool
)

const (
	FormatTable = "table"
	FormatJSON  = "json"
	FormatYAML  = "yaml"
)

// OutputFormat resolves the effective format; --json is an alias for --format json.
func OutputFormat() string {
	if FlagJSONOut {
		return FormatJSON
	}
	f := strings.ToLower(strings.TrimSpace(FlagFormat))
	if f == "" {
		return FormatTable
	}
	return f
}

func ValidateOutputFlags() error {
	switch OutputFormat() {
	case FormatTable, FormatJSON, FormatYAML:
		return nil
	default:
		return fmt.Errorf("unsupported --format %q (use table, json or yaml)", FlagFormat)
	}
}

// ValidateStreamFormat refuses YAML for a command that prints while something goes on: it has text or one JSON document per line.
func ValidateStreamFormat(command string) error {
	if OutputFormat() == FormatYAML {
		return fmt.Errorf("%s prints text or, with --json, one JSON document per line, but not yaml", command)
	}
	return nil
}

// StructuredOutput reports whether the command should print machine-readable data instead of human text.
func StructuredOutput() bool {
	return OutputFormat() != FormatTable
}

func PrintOutput(v any, human func()) {
	writeOutput(os.Stdout, v, human)
}

// PrintOutputIDs prints a result whose identifiers --quiet cannot find by itself, such as a list inside an object.
func PrintOutputIDs(v any, ids []string, human func()) {
	if FlagQuiet && !StructuredOutput() {
		for _, id := range ids {
			fmt.Println(id)
		}
		return
	}
	PrintOutput(v, human)
}

// PrintDone reports a finished action on one thing: its name and ID as data, or the sentence for people.
func PrintDone(action, id, sentence string) {
	res := map[string]any{"action": action}
	if id != "" {
		res["id"] = id
	}
	PrintOutput(res, func() { fmt.Println(sentence) })
}

func writeOutput(w io.Writer, v any, human func()) {
	// The daemon answers an empty list with null, which would break a script that iterates the output.
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.IsNil() {
		v = []any{}
	}
	switch OutputFormat() {
	case FormatJSON:
		b, _ := json.MarshalIndent(v, "", "  ")
		b = append(b, '\n')
		_, _ = w.Write(b)
		return
	case FormatYAML:
		b, err := ToYAML(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		_, _ = w.Write(b)
		return
	}
	if FlagQuiet {
		ids := quietIDs(v)
		if rv := reflect.ValueOf(v); len(ids) > 0 || (rv.Kind() == reflect.Slice && rv.Len() == 0) {
			for _, id := range ids {
				fmt.Fprintln(w, id)
			}
			return
		}
	}
	human()
}

// ToYAML renders through JSON first so YAML keys match the protocol's json tags.
func ToYAML(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	return yaml.Marshal(generic)
}

// quietKeys are the fields that identify a result, the most specific first: a script's ID names it, its workspace only says where it runs.
var quietKeys = []string{"id", "scriptId", "sessionId", "requestId", "permissionId", "terminalId", "pluginId", "mirrorId", "runId", "winnerWorkspaceId", "workspaceId", "projectId"}

// quietListKeys identify an entry of a list that has none of quietKeys. A single result with such a field is often text the user asked for, such as a file.
var quietListKeys = []string{"groupId", "hash", "seq", "token", "identifier", "number", "path", "name"}

// quietIDs extracts the identifier of each result for --quiet output.
func quietIDs(v any) []string {
	if v == nil {
		return nil
	}
	if ids, ok := quietIDsFast(reflect.ValueOf(v)); ok {
		return ids
	}
	return quietIDsViaJSON(v)
}

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	quietPlanCache    sync.Map // map[reflect.Type]*quietStructPlan
)

type quietField struct {
	index        []int
	singleIdx    int // >= 0 when len(index) == 1
	offset       uintptr
	directOffset bool
	omitEmpty    bool
	plainString  bool // true when concrete non-custom-marshaler reflect.String
}

func makeQuietField(f taggedField) quietField {
	single := -1
	if len(f.index) == 1 {
		single = f.index[0]
	}
	plainStr := f.typ.Kind() == reflect.String && !implementsCustomMarshal(f.typ)
	return quietField{
		index:        f.index,
		singleIdx:    single,
		offset:       f.offset,
		directOffset: f.directOffset && plainStr,
		omitEmpty:    f.omitEmpty,
		plainString:  plainStr,
	}
}

type quietNestedField struct {
	index        []int
	singleIdx    int
	omitEmpty    bool
	idField      *quietField // non-nil when nested type is a direct struct/ptr with cached "id"
	directOffset bool        // true when nested field is non-pointer struct and idField is plainString with directOffset
	totalOffset  uintptr
}

type quietStructPlan struct {
	fallback           bool
	hasLines           bool
	linesField         quietField
	primary            []quietField
	nested             []quietNestedField
	list               []quietField
	actionFields       []quietField // "deleted", "removed"
	fastPrimaryOffset  uintptr
	hasFastPrimary     bool
	fastNestedIDOffset uintptr
	hasFastNestedID    bool
}

func implementsCustomMarshal(t reflect.Type) bool {
	if t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) {
		return true
	}
	if t.Kind() != reflect.Pointer {
		pt := reflect.PointerTo(t)
		if pt.Implements(jsonMarshalerType) || pt.Implements(textMarshalerType) {
			return true
		}
	}
	return false
}

func getQuietStructPlan(t reflect.Type) *quietStructPlan {
	if p, ok := quietPlanCache.Load(t); ok {
		return p.(*quietStructPlan)
	}
	p := buildQuietStructPlan(t)
	actual, _ := quietPlanCache.LoadOrStore(t, p)
	return actual.(*quietStructPlan)
}

type taggedField struct {
	index        []int
	typ          reflect.Type
	offset       uintptr
	directOffset bool
	omitEmpty    bool
	depth        int
	tagged       bool
}

func collectJSONFields(t reflect.Type) (map[string]taggedField, bool) {
	if implementsCustomMarshal(t) {
		return nil, true
	}
	type frame struct {
		typ          reflect.Type
		index        []int
		baseOffset   uintptr
		directOffset bool
		depth        int
	}
	fields := make(map[string]taggedField)
	conflicts := make(map[string]int) // name -> depth of conflict
	queue := []frame{{typ: t, directOffset: true, depth: 0}}
	visited := map[reflect.Type]bool{}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur.typ] {
			continue
		}
		visited[cur.typ] = true
		for i := 0; i < cur.typ.NumField(); i++ {
			sf := cur.typ.Field(i)
			isUnexported := sf.PkgPath != ""
			if isUnexported && !sf.Anonymous {
				continue
			}
			tag := sf.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if strings.Contains(","+opts+",", ",string,") {
				return nil, true
			}
			omitEmpty := strings.Contains(","+opts+",", ",omitempty,") || strings.Contains(","+opts+",", ",omitzero,")
			isPtr := sf.Type.Kind() == reflect.Pointer
			ft := sf.Type
			if isPtr {
				ft = ft.Elem()
			}
			idx := make([]int, len(cur.index)+1)
			copy(idx, cur.index)
			idx[len(cur.index)] = i

			if name == "" && sf.Anonymous && ft.Kind() == reflect.Struct {
				if implementsCustomMarshal(sf.Type) {
					return nil, true
				}
				queue = append(queue, frame{
					typ:          ft,
					index:        idx,
					baseOffset:   cur.baseOffset + sf.Offset,
					directOffset: cur.directOffset && !isPtr,
					depth:        cur.depth + 1,
				})
				continue
			}
			if isUnexported {
				continue
			}
			tagged := name != ""
			if name == "" {
				name = sf.Name
			}
			cand := taggedField{
				index:        idx,
				typ:          sf.Type,
				offset:       cur.baseOffset + sf.Offset,
				directOffset: cur.directOffset,
				omitEmpty:    omitEmpty,
				depth:        cur.depth,
				tagged:       tagged,
			}
			if prev, exists := fields[name]; !exists {
				fields[name] = cand
			} else if cand.depth < prev.depth {
				fields[name] = cand
				delete(conflicts, name)
			} else if cand.depth == prev.depth {
				if cand.tagged && !prev.tagged {
					fields[name] = cand
					delete(conflicts, name)
				} else if cand.tagged == prev.tagged {
					conflicts[name] = cand.depth
				}
			}
		}
	}
	for name, depth := range conflicts {
		if f, ok := fields[name]; ok && f.depth == depth {
			delete(fields, name)
		}
	}
	return fields, false
}

func buildQuietStructPlan(t reflect.Type) *quietStructPlan {
	fields, fallback := collectJSONFields(t)
	if fallback {
		return &quietStructPlan{fallback: true}
	}
	p := &quietStructPlan{}
	if f, ok := fields["lines"]; ok {
		p.hasLines = true
		p.linesField = makeQuietField(f)
	}
	for _, k := range quietKeys {
		if f, ok := fields[k]; ok {
			p.primary = append(p.primary, makeQuietField(f))
		}
	}
	for _, k := range []string{"session", "workspace", "project"} {
		if f, ok := fields[k]; ok {
			single := -1
			if len(f.index) == 1 {
				single = f.index[0]
			}
			nf := quietNestedField{index: f.index, singleIdx: single, omitEmpty: f.omitEmpty}
			isPtr := f.typ.Kind() == reflect.Pointer
			nt := f.typ
			if isPtr {
				nt = nt.Elem()
			}
			if nt.Kind() == reflect.Struct && !implementsCustomMarshal(nt) {
				if nfields, fb := collectJSONFields(nt); !fb {
					if idf, ok := nfields["id"]; ok {
						qf := makeQuietField(idf)
						nf.idField = &qf
						if f.directOffset && !isPtr && qf.directOffset {
							nf.directOffset = true
							nf.totalOffset = f.offset + qf.offset
						}
					}
				}
			}
			p.nested = append(p.nested, nf)
		}
	}
	for _, k := range quietListKeys {
		if f, ok := fields[k]; ok {
			p.list = append(p.list, makeQuietField(f))
		}
	}
	for _, k := range []string{"deleted", "removed"} {
		if f, ok := fields[k]; ok {
			p.actionFields = append(p.actionFields, makeQuietField(f))
		}
	}
	if len(p.primary) > 0 && p.primary[0].directOffset {
		p.hasFastPrimary = true
		p.fastPrimaryOffset = p.primary[0].offset
	}
	if !p.hasLines && len(p.primary) == 0 && len(p.nested) > 0 && p.nested[0].directOffset {
		p.hasFastNestedID = true
		p.fastNestedIDOffset = p.nested[0].totalOffset
	}
	return p
}

func fieldByIndexSafe(rv reflect.Value, index []int) (reflect.Value, bool) {
	for _, i := range index {
		if rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				return reflect.Value{}, false
			}
			rv = rv.Elem()
		}
		rv = rv.Field(i)
	}
	return rv, true
}

func isJSONEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}

func scalarToQuietID(v reflect.Value, stringOnly bool) (string, bool) {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "", true
		}
		v = v.Elem()
	}
	if implementsCustomMarshal(v.Type()) {
		if num, ok := v.Interface().(json.Number); ok {
			if stringOnly {
				return "", true
			}
			return num.String(), true
		}
		return "", false
	}
	switch v.Kind() {
	case reflect.String:
		return v.String(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if stringOnly {
			return "", true
		}
		return strconv.FormatInt(v.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if stringOnly {
			return "", true
		}
		return strconv.FormatUint(v.Uint(), 10), true
	case reflect.Float32:
		if stringOnly {
			return "", true
		}
		return strconv.FormatFloat(v.Float(), 'f', -1, 32), true
	case reflect.Float64:
		if stringOnly {
			return "", true
		}
		return strconv.FormatFloat(v.Float(), 'f', -1, 64), true
	default:
		return "", true
	}
}

func pickQuietFields(rv reflect.Value, fields []quietField, stringOnly bool) (string, bool) {
	for i := range fields {
		f := &fields[i]
		var fv reflect.Value
		if f.singleIdx >= 0 {
			fv = rv.Field(f.singleIdx)
		} else {
			var ok bool
			fv, ok = fieldByIndexSafe(rv, f.index)
			if !ok {
				continue
			}
		}
		if f.plainString {
			if s := fv.String(); s != "" {
				return s, true
			}
			continue
		}
		if f.omitEmpty && isJSONEmpty(fv) {
			continue
		}
		id, fast := scalarToQuietID(fv, stringOnly)
		if !fast {
			return "", false
		}
		if id != "" {
			return id, true
		}
	}
	return "", true
}

func pickQuietFromStruct(rv reflect.Value, plan *quietStructPlan, isListElem bool) (string, bool) {
	if !isListElem && plan.hasLines {
		if fv, ok := fieldByIndexSafe(rv, plan.linesField.index); ok {
			if !plan.linesField.omitEmpty || !isJSONEmpty(fv) {
				return "", true
			}
		}
	}
	id, ok := pickQuietFields(rv, plan.primary, false)
	if !ok {
		return "", false
	}
	if id == "" {
		for i := range plan.nested {
			nf := &plan.nested[i]
			var fv reflect.Value
			if nf.singleIdx >= 0 {
				fv = rv.Field(nf.singleIdx)
			} else {
				var exists bool
				fv, exists = fieldByIndexSafe(rv, nf.index)
				if !exists {
					continue
				}
			}
			if nf.omitEmpty && isJSONEmpty(fv) {
				continue
			}
			for fv.Kind() == reflect.Interface || fv.Kind() == reflect.Pointer {
				if fv.IsNil() {
					fv = reflect.Value{}
					break
				}
				fv = fv.Elem()
			}
			if !fv.IsValid() {
				continue
			}
			if nf.idField != nil && fv.Kind() == reflect.Struct {
				var idv reflect.Value
				var exists bool
				if nf.idField.singleIdx >= 0 {
					idv, exists = fv.Field(nf.idField.singleIdx), true
				} else {
					idv, exists = fieldByIndexSafe(fv, nf.idField.index)
				}
				if exists {
					if nf.idField.plainString {
						if nid := idv.String(); nid != "" {
							id = nid
							break
						}
					} else if !nf.idField.omitEmpty || !isJSONEmpty(idv) {
						nid, fast := scalarToQuietID(idv, false)
						if !fast {
							return "", false
						}
						if nid != "" {
							id = nid
							break
						}
					}
				}
			} else if fv.Kind() == reflect.Map && fv.Type().Key().Kind() == reflect.String {
				mv := fv.MapIndex(reflect.ValueOf("id"))
				if mv.IsValid() {
					nid, fast := scalarToQuietID(mv, false)
					if !fast {
						return "", false
					}
					if nid != "" {
						id = nid
						break
					}
				}
			} else if fv.Kind() == reflect.Struct {
				nplan := getQuietStructPlan(fv.Type())
				if nplan.fallback {
					return "", false
				}
				nid, fast := pickQuietFields(fv, nplan.primary, false)
				if !fast {
					return "", false
				}
				if nid != "" {
					id = nid
					break
				}
			}
		}
	}
	if isListElem {
		if strings.TrimSpace(id) != "" {
			return id, true
		}
		lid, ok := pickQuietFields(rv, plan.list, false)
		if !ok {
			return "", false
		}
		if strings.TrimSpace(lid) != "" {
			return lid, true
		}
		return "", true
	}
	if id != "" {
		return id, true
	}
	return pickQuietFields(rv, plan.actionFields, true)
}

func pickQuietFromMap(m map[string]any, isListElem bool) (string, bool) {
	if !isListElem {
		if _, ok := m["lines"]; ok {
			return "", true
		}
	}
	pick := func(src map[string]any, keys []string, stringOnly bool) (string, bool) {
		for _, k := range keys {
			raw, ok := src[k]
			if !ok || raw == nil {
				continue
			}
			switch v := raw.(type) {
			case string:
				if v != "" {
					return v, true
				}
			case json.Number:
				if !stringOnly {
					return v.String(), true
				}
			case int:
				if !stringOnly {
					return strconv.Itoa(v), true
				}
			case int64:
				if !stringOnly {
					return strconv.FormatInt(v, 10), true
				}
			case uint64:
				if !stringOnly {
					return strconv.FormatUint(v, 10), true
				}
			case float64:
				if !stringOnly {
					return strconv.FormatFloat(v, 'f', -1, 64), true
				}
			default:
				id, fast := scalarToQuietID(reflect.ValueOf(raw), stringOnly)
				if !fast {
					return "", false
				}
				if id != "" {
					return id, true
				}
			}
		}
		return "", true
	}
	id, ok := pick(m, quietKeys, false)
	if !ok {
		return "", false
	}
	if id == "" {
		for _, nested := range []string{"session", "workspace", "project"} {
			inner, ok := m[nested]
			if !ok || inner == nil {
				continue
			}
			if im, ok := inner.(map[string]any); ok {
				nid, fast := pick(im, []string{"id"}, false)
				if !fast {
					return "", false
				}
				if nid != "" {
					id = nid
					break
				}
			} else {
				rv := reflect.ValueOf(inner)
				for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
					if rv.IsNil() {
						rv = reflect.Value{}
						break
					}
					rv = rv.Elem()
				}
				if rv.IsValid() && rv.Kind() == reflect.Struct {
					plan := getQuietStructPlan(rv.Type())
					if plan.fallback {
						return "", false
					}
					// Only "id" is checked inside nested session/workspace/project.
					fields, _ := collectJSONFields(rv.Type())
					if idf, has := fields["id"]; has {
						if idv, exists := fieldByIndexSafe(rv, idf.index); exists && (!idf.omitEmpty || !isJSONEmpty(idv)) {
							nid, fast := scalarToQuietID(idv, false)
							if !fast {
								return "", false
							}
							if nid != "" {
								id = nid
								break
							}
						}
					}
				}
			}
		}
	}
	if isListElem {
		if strings.TrimSpace(id) != "" {
			return id, true
		}
		lid, ok := pick(m, quietListKeys, false)
		if !ok {
			return "", false
		}
		if strings.TrimSpace(lid) != "" {
			return lid, true
		}
		return "", true
	}
	if id != "" {
		return id, true
	}
	return pick(m, []string{"deleted", "removed"}, true)
}

func quietIDsFast(rv reflect.Value) ([]string, bool) {
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, true
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		if implementsCustomMarshal(rv.Type()) {
			return nil, false
		}
		n := rv.Len()
		if n == 0 {
			return nil, true
		}
		et := rv.Type().Elem()
		if et.Kind() == reflect.String && !implementsCustomMarshal(et) {
			out := make([]string, n)
			for i := 0; i < n; i++ {
				out[i] = rv.Index(i).String()
			}
			return out, true
		}
		if et == reflect.TypeOf((map[string]any)(nil)) {
			out := make([]string, 0, n)
			for i := 0; i < n; i++ {
				m, _ := rv.Index(i).Interface().(map[string]any)
				if m == nil {
					continue
				}
				id, ok := pickQuietFromMap(m, true)
				if !ok {
					return nil, false
				}
				if id != "" {
					out = append(out, id)
				}
			}
			return out, true
		}
		derefElem := et
		if derefElem.Kind() == reflect.Pointer {
			derefElem = derefElem.Elem()
		}
		if derefElem.Kind() == reflect.Struct {
			plan := getQuietStructPlan(derefElem)
			if plan.fallback {
				return nil, false
			}
			out := make([]string, 0, n)
			if rv.Kind() == reflect.Slice && et.Kind() == reflect.Struct && plan.hasFastPrimary {
				base := rv.UnsafePointer()
				stride := derefElem.Size()
				off := plan.fastPrimaryOffset
				for i := 0; i < n; i++ {
					s := *(*string)(unsafe.Add(base, uintptr(i)*stride+off))
					if s != "" && strings.TrimSpace(s) != "" {
						out = append(out, s)
						continue
					}
					id, ok := pickQuietFromStruct(rv.Index(i), plan, true)
					if !ok {
						return nil, false
					}
					if id != "" {
						out = append(out, id)
					}
				}
				return out, true
			}
			for i := 0; i < n; i++ {
				el := rv.Index(i)
				if el.Kind() == reflect.Pointer {
					if el.IsNil() {
						continue
					}
					el = el.Elem()
				}
				id, ok := pickQuietFromStruct(el, plan, true)
				if !ok {
					return nil, false
				}
				if id != "" {
					out = append(out, id)
				}
			}
			return out, true
		}
		return nil, false

	case reflect.Struct:
		plan := getQuietStructPlan(rv.Type())
		if plan.fallback {
			return nil, false
		}
		id, ok := pickQuietFromStruct(rv, plan, false)
		if !ok {
			return nil, false
		}
		if id == "" {
			return nil, true
		}
		return []string{id}, true

	case reflect.Map:
		if implementsCustomMarshal(rv.Type()) {
			return nil, false
		}
		if m, ok := rv.Interface().(map[string]any); ok {
			id, fast := pickQuietFromMap(m, false)
			if !fast {
				return nil, false
			}
			if id == "" {
				return nil, true
			}
			return []string{id}, true
		}
		return nil, false
	}
	if implementsCustomMarshal(rv.Type()) {
		return nil, false
	}
	return nil, true
}

func quietIDsViaJSON(v any) []string {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil
	}
	pick := func(m map[string]any, keys []string) string {
		for _, key := range keys {
			switch id := m[key].(type) {
			case string:
				if id != "" {
					return id
				}
			case json.Number:
				return id.String()
			}
		}
		return ""
	}
	pickNested := func(m map[string]any) string {
		if id := pick(m, quietKeys); id != "" {
			return id
		}
		for _, nested := range []string{"session", "workspace", "project"} {
			if inner, ok := m[nested].(map[string]any); ok {
				if id := pick(inner, []string{"id"}); id != "" {
					return id
				}
			}
		}
		return ""
	}
	switch t := generic.(type) {
	case []any:
		var out []string
		for _, el := range t {
			switch el := el.(type) {
			case string:
				out = append(out, el)
			case map[string]any:
				if id := FirstNonEmpty(pickNested(el), pick(el, quietListKeys)); id != "" {
					out = append(out, id)
				}
			}
		}
		return out
	case map[string]any:
		if _, ok := t["lines"]; ok {
			return nil
		}
		if id := pickNested(t); id != "" {
			return []string{id}
		}
		// An action may report its thing by what was done to it, such as {"removed": "acme"}.
		for _, key := range []string{"deleted", "removed"} {
			if id, ok := t[key].(string); ok && id != "" {
				return []string{id}
			}
		}
	}
	return nil
}

// PrintTable writes aligned columns, honoring --no-headers.
func PrintTable(headers []string, rows [][]string) {
	writeTable(os.Stdout, headers, rows)
}

var tableBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

const tableSpaces = "                                                                "

func appendSpaces(dst []byte, n int) []byte {
	for n > len(tableSpaces) {
		dst = append(dst, tableSpaces...)
		n -= len(tableSpaces)
	}
	if n > 0 {
		dst = append(dst, tableSpaces[:n]...)
	}
	return dst
}

// cellRuneWidth returns the rune count of s (matching text/tabwriter's cell width), whether s is pure ASCII,
// and false if s contains control bytes that require tabwriter's special handling (\t, \n, \v, \f, \xff).
func cellRuneWidth(s string) (width int, isASCII bool, ok bool) {
	n := len(s)
	i := 0
	// SWAR 8-byte printable ASCII fast path: all bytes in [0x20..0x7f] pass in 3 instructions.
	for ; i+8 <= n; i += 8 {
		w := binary.LittleEndian.Uint64(unsafe.Slice(unsafe.StringData(s[i:]), 8))
		if (w|(w-0x2020202020202020))&0x8080808080808080 != 0 {
			goto slow
		}
	}
	for ; i < n; i++ {
		c := s[i]
		if c < 0x20 || c >= utf8.RuneSelf {
			goto slow
		}
	}
	return n, true, true

slow:
	ascii := true
	for ; i < n; i++ {
		c := s[i]
		if c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == 0xff {
			return 0, false, false
		}
		if c >= utf8.RuneSelf {
			ascii = false
		}
	}
	if ascii {
		return n, true, true
	}
	return utf8.RuneCountInString(s), false, true
}

func writeTable(w io.Writer, headers []string, rows [][]string) {
	if writeTableFast(w, headers, rows) {
		return
	}
	writeTableTabwriter(w, headers, rows)
}

func writeTableFast(w io.Writer, headers []string, rows [][]string) bool {
	cols := 0
	if !FlagNoHeaders {
		cols = len(headers)
	} else if len(rows) > 0 {
		cols = len(rows[0])
	}
	if cols == 0 {
		if !FlagNoHeaders {
			_, _ = io.WriteString(w, "\n")
		}
		for range rows {
			_, _ = io.WriteString(w, "\n")
		}
		return true
	}
	var widthsBuf [16]int
	var widths []int
	if cols <= len(widthsBuf) {
		widths = widthsBuf[:cols]
	} else {
		widths = make([]int, cols)
	}
	totalBytes := 0
	allASCII := true
	if !FlagNoHeaders {
		for j, c := range headers {
			cw, ascii, ok := cellRuneWidth(c)
			if !ok {
				return false
			}
			if !ascii {
				allASCII = false
			}
			if j < cols-1 && cw > widths[j] {
				widths[j] = cw
			}
			totalBytes += len(c)
		}
		totalBytes += cols*2 + 1
	}
	for _, r := range rows {
		if len(r) != cols {
			return false
		}
		for j, c := range r {
			cw, ascii, ok := cellRuneWidth(c)
			if !ok {
				return false
			}
			if !ascii {
				allASCII = false
			}
			if j < cols-1 && cw > widths[j] {
				widths[j] = cw
			}
			totalBytes += len(c)
		}
		totalBytes += cols*2 + 1
	}
	// Account for padding bytes across rows.
	rowCount := len(rows)
	if !FlagNoHeaders {
		rowCount++
	}
	padEst := 0
	for j := 0; j < cols-1; j++ {
		padEst += widths[j] + 2
	}
	est := max(totalBytes, rowCount*(padEst+16))

	bp := tableBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	if cap(buf) < est {
		buf = make([]byte, 0, est)
	}
	lastCol := cols - 1
	if allASCII {
		appendRowASCII := func(cells []string) {
			for j, c := range cells {
				buf = append(buf, c...)
				if j < lastCol {
					buf = appendSpaces(buf, widths[j]-len(c)+2)
				}
			}
			buf = append(buf, '\n')
		}
		if !FlagNoHeaders {
			appendRowASCII(headers)
		}
		for _, r := range rows {
			appendRowASCII(r)
		}
	} else {
		appendRow := func(cells []string) {
			for j, c := range cells {
				buf = append(buf, c...)
				if j < lastCol {
					cw := len(c)
					for k := 0; k < len(c); k++ {
						if c[k] >= utf8.RuneSelf {
							cw = utf8.RuneCountInString(c)
							break
						}
					}
					buf = appendSpaces(buf, widths[j]-cw+2)
				}
			}
			buf = append(buf, '\n')
		}
		if !FlagNoHeaders {
			appendRow(headers)
		}
		for _, r := range rows {
			appendRow(r)
		}
	}
	_, _ = w.Write(buf)
	if cap(buf) <= 1<<20 {
		*bp = buf[:0]
		tableBufPool.Put(bp)
	}
	return true
}

func writeTableTabwriter(w io.Writer, headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	var line []byte
	writeRow := func(cells []string) {
		line = line[:0]
		for i, c := range cells {
			if i > 0 {
				line = append(line, '\t')
			}
			line = append(line, c...)
		}
		line = append(line, '\n')
		_, _ = tw.Write(line)
	}
	if !FlagNoHeaders {
		writeRow(headers)
	}
	for _, r := range rows {
		writeRow(r)
	}
	_ = tw.Flush()
}

func OrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
