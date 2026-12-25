package modals

import (
	"slices"
	"strings"
)

// paletteScope is what part of the command center a query searches.
type paletteScope uint8

const (
	// scopeAll searches every row; with no words it is the empty query, which shows Needs you, Recent and the actions that apply.
	scopeAll paletteScope = iota
	// scopeActions (">") searches the actions only.
	scopeActions
	// scopeSessions ("@") searches the sessions.
	scopeSessions
	// scopeForge ("#") searches the change requests and issues.
	scopeForge
	// scopeSettings (",") searches the settings of state.SettingsIndex and Settings' sections.
	scopeSettings
	// scopeWorkspaces searches the workspaces the label:, host: and is:archived filters keep.
	scopeWorkspaces
	scopeFiles
)

// palettePrefixes maps the first character of a query to the scope it narrows the search to.
var palettePrefixes = map[byte]paletteScope{'>': scopeActions, '@': scopeSessions, '#': scopeForge, ',': scopeSettings}

// paletteQuery is a command center query read: the scope its prefix or filters narrow it to, the words that match rows, and the workspace filters.
type paletteQuery struct {
	Scope paletteScope
	// Text is the query's words without its prefix and filters.
	Text string
	// Labels and Hosts are the lower-case values of its label: and host: filters, each a part of a label's or a host's name; Archived is is:archived.
	Labels   []string
	Hosts    []string
	Archived bool
}

// Empty reports whether the query is the empty query, which shows Needs you, Recent and the actions instead of a search.
func (q paletteQuery) Empty() bool { return q.Scope == scopeAll && q.Text == "" }

// sameScope reports whether a and b search the same rows, whatever their words.
func sameScope(a, b paletteQuery) bool {
	return a.Scope == b.Scope && a.Archived == b.Archived && slices.Equal(a.Labels, b.Labels) && slices.Equal(a.Hosts, b.Hosts)
}

// parsePaletteQuery reads query: a leading ">", "@", "#" or "," narrows it to the actions, the sessions, the change requests and issues or the settings; otherwise label:x, host:x and is:archived words narrow it to the workspaces they keep, and the other words match rows.
func parsePaletteQuery(query string) paletteQuery {
	query = strings.TrimSpace(query)
	if query == "" {
		return paletteQuery{}
	}
	if scope, ok := palettePrefixes[query[0]]; ok {
		return paletteQuery{Scope: scope, Text: strings.Join(strings.Fields(query[1:]), " ")}
	}
	var q paletteQuery
	var words []string
	for _, w := range strings.Fields(query) {
		lower := strings.ToLower(w)
		switch {
		case strings.HasPrefix(lower, "label:"):
			q.Labels = append(q.Labels, strings.TrimPrefix(lower, "label:"))
		case strings.HasPrefix(lower, "host:"):
			q.Hosts = append(q.Hosts, strings.TrimPrefix(lower, "host:"))
		case lower == "is:archived":
			q.Archived = true
		default:
			words = append(words, w)
		}
	}
	if q.Labels != nil || q.Hosts != nil || q.Archived {
		q.Scope = scopeWorkspaces
	}
	q.Text = strings.Join(words, " ")
	return q
}

// matchesAll reports whether every filter value is part of one of names, ignoring case; an empty value matches any name, and no names match no value.
func matchesAll(values, names []string) bool {
	for _, v := range values {
		if !slices.ContainsFunc(names, func(n string) bool { return strings.Contains(strings.ToLower(n), v) }) {
			return false
		}
	}
	return true
}

// paletteDigitKeys is how many Needs you rows the digit keys open: 1 to 6.
const paletteDigitKeys = 6

// digitTarget is the workspace digit n opens from the command center: the n-th of needs, while the query is empty, where a digit is otherwise typed as text; "" for none.
func digitTarget(query string, needs []string, n int) string {
	if query != "" || n < 1 || n > min(len(needs), paletteDigitKeys) {
		return ""
	}
	return needs[n-1]
}
