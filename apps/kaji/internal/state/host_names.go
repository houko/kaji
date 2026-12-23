package state

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// containerName is what Docker names a container's host: the start of its ID, which tells nobody which computer it is.
var containerName = regexp.MustCompile(`^[0-9a-f]{12}$`)

// ReadableHostName is name, or the host's address when name is empty or a container's ID.
func ReadableHostName(name, address string) string {
	name = strings.TrimSpace(name)
	if name != "" && !containerName.MatchString(name) {
		return name
	}
	if u, err := url.Parse(address); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return cmp.Or(name, address)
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
