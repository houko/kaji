package providers

import (
	"os"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

var pathRefresh struct {
	mu sync.Mutex
	at time.Time
}

// refreshPath adds to this process's PATH the folders an installer has added to the user's or the system's since it started. Windows keeps those in the registry, and a running program never sees a change there. What starts from here, a terminal or an agent, gets them too.
func refreshPath() {
	pathRefresh.mu.Lock()
	defer pathRefresh.mu.Unlock()
	if time.Since(pathRefresh.at) < 2*time.Second {
		return
	}
	pathRefresh.at = time.Now()
	path := os.Getenv("PATH")
	next := path
	for _, from := range []struct {
		root registry.Key
		key  string
	}{
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
		{registry.CURRENT_USER, `Environment`},
	} {
		next = addPathEntries(next, storedPath(from.root, from.key))
	}
	if next != path {
		_ = os.Setenv("PATH", next)
	}
}

func storedPath(root registry.Key, name string) string {
	key, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, kind, err := key.GetStringValue("Path")
	if err != nil {
		return ""
	}
	if kind == registry.EXPAND_SZ {
		if expanded, err := registry.ExpandString(value); err == nil {
			return expanded
		}
	}
	return value
}
