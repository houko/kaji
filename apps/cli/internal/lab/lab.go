package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type registry struct {
	Machine, Active, Previous string
	Groups                    map[string]*Group
	Followed, Failed          string
	Desktops                  map[int]string `json:",omitempty"`
}
type Lab struct {
	devrelease.Store
	registry
	lock *config.InstanceLock
}

type Group struct {
	Owner, Session, Cwd, Request, Listen string
	StoppedSessions                      []string
	Child                                *Child
	Move                                 *Transfer
	History                              []Transfer
	Rounds                               []Round
}

type Transfer struct {
	From, To, Phase    string
	Sessions           []string
	Automatic, Stopped bool
}

// A foreground command can arrive during a watcher pass. Back off while the registry has an owner, but never wait indefinitely.
func waitLab(ctx context.Context, base, machine string) (*Lab, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		l, err := openLab(base, machine)
		if !errors.Is(err, config.ErrDaemonRunning) {
			return l, err
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func openLab(dir, machine string) (*Lab, error) {
	if dir == "" || machine == "" {
		return nil, errors.New("missing local development identity")
	}
	root, err := filepath.Abs(filepath.Join(dir, "development", devrelease.Hash([]byte(machine))[:16]))
	if err != nil {
		return nil, err
	}
	mgr, err := config.Open(filepath.Join(root, "registry"))
	if err != nil {
		return nil, err
	}
	lock, err := mgr.AcquireLock()
	if err != nil {
		return nil, err
	}
	l := &Lab{Store: devrelease.Store{Root: root}, lock: lock, registry: registry{Machine: machine, Groups: map[string]*Group{}}}
	data, err := os.ReadFile(filepath.Join(root, "groups.json"))
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &l.registry)
	}
	if err == nil && (l.Machine != machine || l.Groups == nil) {
		err = errors.New("invalid machine registry")
	}
	if err == nil {
		for name, g := range l.Groups {
			if g == nil || name == "" || g.Owner == "" {
				err = errors.New("invalid task group in machine registry")
				break
			}
		}
	}
	if err != nil {
		lock.Release()
		return nil, err
	}
	return l, nil
}
func (l *Lab) save() error {
	return devrelease.WriteJSON(filepath.Join(l.Root, "groups.json"), l.registry)
}
func (l *Lab) home(group string) string {
	return filepath.Join(l.Root, "groups", devrelease.Hash([]byte(group)))
}
func (l *Lab) env(home, id string) []string {
	var env []string
	for _, line := range os.Environ() {
		if !strings.HasPrefix(line, "KAJI_") {
			env = append(env, line)
		}
	}
	return append(env, "KAJI_HOME="+home, "KAJI_CLI_PATH="+devrelease.Binary(l.Release(id), "kaji-cli"))
}

func (l *Lab) start(ctx context.Context, home, id string) (*client.Client, error) {
	m, err := l.Verify(id)
	if err != nil {
		return nil, err
	}
	// Reuse the group's loopback address so a connected desktop can replay after a writer change.
	listen := "127.0.0.1:0"
	var group *Group
	for name, g := range l.Groups {
		if home != l.home(name) {
			continue
		}
		group = g
		if g.Listen != "" {
			endpoint, err := netip.ParseAddrPort(g.Listen)
			if err != nil || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 {
				return nil, errors.New("invalid group address")
			}
			listen = g.Listen
		}
		break
	}
	res, err := control.Start(control.StartOptions{Home: home, Binary: devrelease.Binary(l.Release(id), "kaji-cli"), Args: []string{"--listen", listen}, Env: l.env(home, id), Timeout: 15 * time.Second})
	if err != nil {
		return nil, err
	}
	if !l.owns(res.Instance, id, m) {
		return nil, errors.New("a different release owns this task group")
	}
	cl, err := devrelease.Connect(ctx, res.Instance)
	if err != nil {
		return nil, err
	}
	if sha := cl.ServerInfo().BuildSHA256; sha != "" && sha != m.Server {
		cl.Close()
		return nil, errors.New("running server digest does not match this release")
	}
	if group != nil && group.Listen != res.Instance.ListenAddr {
		if group.Listen != "" {
			cl.Close()
			return nil, errors.New("group endpoint changed")
		}
		group.Listen = res.Instance.ListenAddr
		if err = l.save(); err != nil {
			cl.Close()
			return nil, err
		}
	}
	return cl, nil
}

// Trial probes both binaries in an empty home. No existing task group is stopped or rewritten.
func (l *Lab) activate(ctx context.Context, id string) error {
	latest, _ := l.latest()
	return l.trial(ctx, id, latest)
}

func (l *Lab) trial(ctx context.Context, id, latest string) error {
	err := l.Probe(ctx, id)
	if err != nil {
		return err
	}
	before := l.registry
	if l.Active != id {
		l.Previous, l.Active = l.Active, id
	}
	l.Failed = ""
	if latest != "" {
		l.Followed = latest
	}
	if err = l.save(); err != nil {
		l.registry = before
	}
	return err
}

func (l *Lab) route(ctx context.Context, name string) (*client.Client, error) {
	g := l.Groups[name]
	if g == nil {
		return nil, errors.New("unknown group")
	}
	if g.Move != nil {
		return nil, fmt.Errorf("group is %s, finish or abort its transfer first", g.Move.Phase)
	}
	cl, err := l.start(ctx, l.home(name), g.Owner)
	if err == nil && len(g.StoppedSessions) > 0 {
		g.StoppedSessions = nil
		if err = l.save(); err != nil {
			cl.Close()
			return nil, err
		}
	}
	return cl, err
}

func (l *Lab) launch(ctx context.Context, name, cwd, provider, prompt string) (string, error) {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(prompt) == "" || provider == "" || l.Active == "" {
		return "", errors.New("activate a build and specify a group, provider and prompt")
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", errors.New("workspace must be an existing directory")
	}
	key := devrelease.Hash([]byte(name + "\x00" + abs + "\x00" + provider + "\x00" + prompt))
	g := l.Groups[name]
	if g == nil {
		g = &Group{Owner: l.Active, Cwd: abs, Request: key}
		l.Groups[name] = g
		if err = l.save(); err != nil {
			return "", err
		}
	}
	if key != g.Request {
		return "", errors.New("this group already has a different initial task")
	}
	if g.Session != "" {
		return g.Session, nil
	}
	cl, err := l.route(ctx, name)
	if err != nil {
		return "", err
	}
	defer cl.Close()
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: abs, InitialSession: &protocol.SessionConfig{Provider: provider}, InitialPrompt: prompt, IdempotencyKey: "lab-" + key})
	if err != nil {
		return "", err
	}
	if resp.Session == nil {
		return "", errors.New("missing task receipt")
	}
	g.Session = resp.Session.ID
	return g.Session, l.save()
}

func (l *Lab) owns(inst control.Instance, id string, m devrelease.Manifest) bool {
	if inst.Version != devrelease.Version(m) || inst.Executable == "" {
		return false
	}
	expected, err := os.Stat(devrelease.Binary(l.Release(id), "kaji-cli"))
	if err != nil {
		return false
	}
	actual, err := os.Stat(inst.Executable)
	return err == nil && os.SameFile(expected, actual)
}
