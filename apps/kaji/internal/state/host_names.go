package state

import (
	"cmp"
	"net/url"
	"slices"
	"strings"
)

// isContainerID reports whether s is a 12-character lowercase hex Docker container ID.
func isContainerID(s string) bool {
	if len(s) != 12 {
		return false
	}
	for i := 0; i < 12; i++ {
		b := s[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')) {
			return false
		}
	}
	return true
}

// URLHost extracts u.Host and u.Hostname() from raw without allocating a *url.URL for standard scheme://host[:port]/... URLs, falling back to url.Parse on unusual forms.
func URLHost(raw string) (hostPort, hostname string, ok bool) {
	if raw == "" {
		return "", "", true
	}
	// Validate ASCII scheme followed by "://".
	b0 := raw[0]
	if !((b0 >= 'a' && b0 <= 'z') || (b0 >= 'A' && b0 <= 'Z')) {
		return urlHostSlow(raw)
	}
	sep := -1
	for i := 1; i < len(raw); i++ {
		b := raw[i]
		if b == ':' {
			if i+2 < len(raw) && raw[i+1] == '/' && raw[i+2] == '/' {
				sep = i
			}
			break
		}
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.') {
			break
		}
	}
	if sep < 0 {
		return urlHostSlow(raw)
	}
	authStart := sep + 3
	authEnd := len(raw)
	for i := authStart; i < len(raw); i++ {
		b := raw[i]
		if b == '/' || b == '?' || b == '#' {
			authEnd = i
			break
		}
		if b <= ' ' || b == 0x7f || b == '@' || b == '%' || b == '\\' {
			return urlHostSlow(raw)
		}
	}
	// Reject control chars or percent escapes in the tail by falling back to url.Parse.
	for i := authEnd; i < len(raw); i++ {
		b := raw[i]
		if b < 0x20 || b == 0x7f || b == '%' {
			return urlHostSlow(raw)
		}
	}
	auth := raw[authStart:authEnd]
	if auth == "" {
		return "", "", true
	}
	if auth[0] == '[' {
		closeIdx := strings.IndexByte(auth, ']')
		if closeIdx < 0 {
			return urlHostSlow(raw)
		}
		rest := auth[closeIdx+1:]
		if rest != "" {
			if rest[0] != ':' {
				return urlHostSlow(raw)
			}
			for i := 1; i < len(rest); i++ {
				if rest[i] < '0' || rest[i] > '9' {
					return urlHostSlow(raw)
				}
			}
		}
		return auth, auth[1:closeIdx], true
	}
	colon := -1
	for i := 0; i < len(auth); i++ {
		b := auth[i]
		if b == '[' || b == ']' {
			return urlHostSlow(raw)
		}
		if b == ':' {
			if colon >= 0 {
				return urlHostSlow(raw)
			}
			colon = i
		}
	}
	if colon < 0 {
		return auth, auth, true
	}
	for i := colon + 1; i < len(auth); i++ {
		if auth[i] < '0' || auth[i] > '9' {
			return urlHostSlow(raw)
		}
	}
	return auth, auth[:colon], true
}

func urlHostSlow(raw string) (string, string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", false
	}
	return u.Host, u.Hostname(), true
}

// ReadableHostName is name, or the host's address when name is empty or a container's ID.
func ReadableHostName(name, address string) string {
	name = strings.TrimSpace(name)
	if name != "" && !isContainerID(name) {
		return name
	}
	if _, host, ok := URLHost(address); ok && host != "" {
		return host
	}
	return cmp.Or(name, address)
}

type hostNameEntry struct {
	firstID string
	multi   bool
}

func buildHostNameIndex(hosts []HostEntry) map[string]hostNameEntry {
	if len(hosts) == 0 {
		return nil
	}
	idx := make(map[string]hostNameEntry, len(hosts))
	for i := range hosts {
		h := &hosts[i]
		name := cmp.Or(ReadableHostName(h.Name, h.URL), h.ID)
		if cur, ok := idx[name]; ok {
			if cur.firstID != h.ID {
				cur.multi = true
				idx[name] = cur
			}
		} else {
			idx[name] = hostNameEntry{firstID: h.ID}
		}
	}
	return idx
}

// HasDuplicateHostName reports whether another saved host has the same readable name as h (tracked).
func (s *AppState) HasDuplicateHostName(h HostEntry) bool {
	name := cmp.Or(ReadableHostName(h.Name, h.URL), h.ID)
	if s.hostNameIndex != nil {
		e, ok := s.hostNameIndex.Get()[name]
		return ok && (e.multi || e.firstID != h.ID)
	}
	hosts := s.Hosts.Get()
	for i := range hosts {
		other := &hosts[i]
		if other.ID != h.ID && cmp.Or(ReadableHostName(other.Name, other.URL), other.ID) == name {
			return true
		}
	}
	return false
}

// RenameHost gives a paired computer the name the user calls it. An empty name changes nothing.
func (s *AppState) RenameHost(id, name string) {
	name = strings.TrimSpace(name)
	hosts := slices.Clone(s.Hosts.GetUntracked())
	i := slices.IndexFunc(hosts, func(h HostEntry) bool { return h.ID == id && !h.IsLocal })
	if i < 0 || name == "" || hosts[i].Name == name {
		return
	}
	hosts[i].Name = name
	s.Hosts.Set(hosts)
	s.persistRemoteHosts(hosts)
}

// OnLAN reports whether the host is reached at an address of the local network.
func (h HostEntry) OnLAN() bool {
	return h.Transport == "" && lanHost(h.URL) != ""
}
