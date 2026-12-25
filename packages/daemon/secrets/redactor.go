package secrets

import (
	"encoding/base64"
	"net/url"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Redactor replaces every registered secret value, and its common encodings, with protocol.RedactedMarker of the secret's name. A nil Redactor redacts nothing.
type Redactor struct {
	replacer *strings.Replacer
	// patterns are the matched forms, longest first.
	patterns []string
}

// NewRedactor builds the redactor for values by secret name, or nil when there are none. Each value is matched as written, in standard and URL base64 (padded and not) and URL-escaped. Where two forms overlap the longest wins, and where two secrets share a form the first name in order does.
func NewRedactor(values map[string]string) *Redactor {
	pairs := make([]namedValue, 0, len(values))
	for name, v := range values {
		pairs = append(pairs, namedValue{name: name, value: v})
	}
	return newRedactor(pairs)
}

// namedValue is one secret value; a name may have several, as when a workspace secret hides a project secret of the same name that can still be printed from elsewhere.
type namedValue struct{ name, value string }

func newRedactor(values []namedValue) *Redactor {
	sort.SliceStable(values, func(i, j int) bool { return values[i].name < values[j].name })
	owner := make(map[string]string)
	for _, nv := range values {
		name, v := nv.name, nv.value
		if len(v) < protocol.MinSecretValueLen {
			continue
		}
		forms := []string{
			v,
			base64.StdEncoding.EncodeToString([]byte(v)),
			base64.URLEncoding.EncodeToString([]byte(v)),
			base64.RawStdEncoding.EncodeToString([]byte(v)),
			base64.RawURLEncoding.EncodeToString([]byte(v)),
			url.QueryEscape(v),
			url.PathEscape(v),
		}
		for _, f := range forms {
			if _, taken := owner[f]; !taken {
				owner[f] = name
			}
		}
	}
	if len(owner) == 0 {
		return nil
	}
	patterns := make([]string, 0, len(owner))
	for f := range owner {
		patterns = append(patterns, f)
	}
	sort.Slice(patterns, func(i, j int) bool {
		if len(patterns[i]) != len(patterns[j]) {
			return len(patterns[i]) > len(patterns[j])
		}
		return patterns[i] < patterns[j]
	})
	// strings.Replacer tries patterns in argument order at each position, so listing them longest first makes overlapping forms resolve to the longest match.
	oldnew := make([]string, 0, 2*len(patterns))
	for _, p := range patterns {
		oldnew = append(oldnew, p, protocol.RedactedMarker(owner[p]))
	}
	return &Redactor{replacer: strings.NewReplacer(oldnew...), patterns: patterns}
}

// Redact returns s with every secret value masked.
func (r *Redactor) Redact(s string) string {
	if r == nil || s == "" {
		return s
	}
	return r.replacer.Replace(s)
}

// RedactDetail masks secrets in every text of a tool call detail, its raw input included, and returns a copy; nil stays nil.
func (r *Redactor) RedactDetail(d *protocol.ToolCallDetail) *protocol.ToolCallDetail {
	if r == nil || d == nil {
		return d
	}
	out := *d
	for _, f := range []*string{&out.Command, &out.Cwd, &out.Output, &out.FilePath, &out.OldString, &out.NewString, &out.Content, &out.Query, &out.URL, &out.Description} {
		*f = r.Redact(*f)
	}
	out.RawInput = r.RedactMap(d.RawInput)
	return &out
}

// RedactMap masks secrets in every string of a decoded JSON object and returns a copy; nil stays nil.
func (r *Redactor) RedactMap(m map[string]any) map[string]any {
	if r == nil || m == nil {
		return m
	}
	out, _ := r.redactValue(m).(map[string]any)
	return out
}

// redactValue masks the strings of a decoded JSON value, copying maps and slices.
func (r *Redactor) redactValue(v any) any {
	switch t := v.(type) {
	case string:
		return r.Redact(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = r.redactValue(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = r.redactValue(x)
		}
		return out
	}
	return v
}

// Stream redacts text that arrives in pieces, such as a session's streamed reply, so a value split across pieces is still masked. Write holds back the end of what it was given while it could be the start of a value, and Flush releases it when the text ends.
type Stream struct {
	r     *Redactor
	carry string
}

// NewStream starts a stream over r; a nil Redactor's stream passes text through.
func (r *Redactor) NewStream() *Stream { return &Stream{r: r} }

// Write takes the next piece and returns the redacted text that is safe to show now, which may be empty.
func (st *Stream) Write(piece string) string {
	if st.r == nil {
		return piece
	}
	pending := st.carry + piece
	cut := st.r.SafeCut(pending)
	st.carry = pending[cut:]
	return st.r.Redact(pending[:cut])
}

// Flush returns the redacted text Write held back.
func (st *Stream) Flush() string {
	rest := st.carry
	st.carry = ""
	if st.r == nil {
		return rest
	}
	return st.r.Redact(rest)
}

// SafeCut is the length of the prefix of s that redacts the same whatever follows s: it ends before any tail of s that could begin a value still arriving, and before any whole value that would cross it.
func (r *Redactor) SafeCut(s string) int {
	cut := len(s)
	if r == nil {
		return cut
	}
	for _, p := range r.patterns {
		for i := max(0, len(s)-len(p)+1); i < cut; i++ {
			j := strings.IndexByte(s[i:cut], p[0])
			if j < 0 {
				break
			}
			i += j
			if strings.HasPrefix(p, s[i:]) {
				cut = i
				break
			}
		}
	}
	for moved := true; moved; {
		moved = false
		for _, p := range r.patterns {
			lo, hi := max(0, cut-len(p)+1), min(len(s), cut+len(p)-1)
			if lo >= hi {
				continue
			}
			// Any occurrence inside s[lo:hi] starts before cut and ends after it.
			if idx := strings.Index(s[lo:hi], p); idx >= 0 {
				cut = lo + idx
				moved = true
			}
		}
	}
	return cut
}

// ValueStart is where the secret value begins that i lies inside of in s, and i when it lies in none.
func (r *Redactor) ValueStart(s string, i int) int {
	if r == nil {
		return i
	}
	for moved := true; moved; {
		moved = false
		for _, p := range r.patterns {
			lo, hi := max(0, i-len(p)+1), min(len(s), i+len(p)-1)
			if lo >= hi {
				continue
			}
			// Any occurrence inside s[lo:hi] starts before i and ends after it.
			if idx := strings.Index(s[lo:hi], p); idx >= 0 {
				i = lo + idx
				moved = true
			}
		}
	}
	return i
}

// CutTail is the length of the longest beginning of s that could be the end of a value whose first part was dropped.
func (r *Redactor) CutTail(s string) int {
	if r == nil {
		return 0
	}
	longest := 0
	for _, p := range r.patterns {
		for n := min(len(p)-1, len(s)); n > longest; n-- {
			if strings.HasSuffix(p, s[:n]) {
				longest = n
			}
		}
	}
	return longest
}
