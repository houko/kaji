//go:build !js && !ios && !android

package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	hostPlatform = runtime.GOOS + "/" + runtime.GOARCH
	// resultPrefix marks the result line of `kaji rollout apply`, which a login shell may surround with text of its own.
	resultPrefix = "KAJI-ROLLOUT "
	// nodeTimeout covers bringing the build there over a slow connection and rolling it in.
	nodeTimeout  = 20 * time.Minute
	probeTimeout = time.Minute
	turnedOff    = "the host is turned off in Kaji"
)

// Node is a computer whose daemon follows the rollout.
type Node interface {
	ID() string
	Name() string
	// Roll brings the build to the node and rolls it in. It can be repeated: a node that has the build reports Current, and one where it failed reports Failed again unless retry is set.
	Roll(ctx context.Context, b Build, retry bool) Result
}

// NodeOptions are the settings all nodes share.
type NodeOptions struct {
	// Home is that of the local daemon, and ServerID its ID.
	Home, ServerID string
	// Hostname is what events call this computer, since a reader elsewhere does not know which one "this" is.
	Hostname      string
	Soak          time.Duration
	ReplacePinned bool
	// Target is where the SSH hosts download the build. When it is nil or a Promoter they receive it over SSH.
	Target Target
}

// Nodes returns the local daemon, which proves a build first, and then a node for each saved host.
func Nodes(hosts []protocol.ConnectedHost, o NodeOptions) []Node {
	if _, ok := o.Target.(Promoter); ok {
		o.Target = nil
	}
	nodes := make([]Node, 1, len(hosts)+1)
	nodes[0] = localNode{o}
	for _, h := range hosts {
		n := sshNode{host: h, opts: o}
		switch {
		case h.Disabled:
			n.skip = turnedOff
		case !strings.HasPrefix(strings.TrimSpace(h.URL), "ssh://"):
			n.skip = "the host was not added over SSH, so no build can be sent to it"
		default:
			var err error
			if n.target, err = sshtunnel.ParseURI(h.URL); err != nil {
				n.skip = err.Error()
			}
		}
		nodes = append(nodes, n)
	}
	return nodes
}

type localNode struct{ opts NodeOptions }

func (localNode) ID() string   { return "local" }
func (localNode) Name() string { return "this computer" }

func (n localNode) Roll(ctx context.Context, b Build, retry bool) Result {
	bin, ok := b.Binaries[hostPlatform]
	if !ok {
		return Result{Outcome: Skipped, Detail: "no build for " + hostPlatform}
	}
	path, err := install(n.opts.Home, b.name(hostPlatform), bin)
	if err != nil {
		return Result{Outcome: Waiting, Detail: "install the build: " + err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, nodeTimeout)
	defer cancel()
	return Apply(ctx, ApplyOptions{Home: n.opts.Home, Binary: path, Version: b.Version, SHA256: bin.SHA256, Commit: b.Commit, Soak: n.opts.Soak, ReplacePinned: n.opts.ReplacePinned, Retry: retry})
}

type sshNode struct {
	host   protocol.ConnectedHost
	target sshtunnel.Target
	opts   NodeOptions
	// skip says why the node takes no builds.
	skip string
}

func (n sshNode) ID() string   { return n.host.ID }
func (n sshNode) Name() string { return n.host.Name }

func (n sshNode) Roll(ctx context.Context, b Build, retry bool) Result {
	if n.skip != "" {
		return Result{Outcome: Skipped, Detail: n.skip}
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	probe, err := sshtunnel.ProbeDaemon(pctx, n.target)
	cancel()
	if err != nil {
		return undelivered(err)
	}
	platform := probe.Platform.String()
	bin, ok := b.Binaries[platform]
	switch {
	case !probe.Installed:
		return Result{Outcome: Skipped, Detail: "no kaji was found: not in ~/.kaji/bin, not as a service and not on the PATH"}
	case !probe.DaemonRunning:
		return Result{Outcome: Skipped, Detail: "no daemon is running"}
	case probe.DesktopManaged:
		return Result{Outcome: Skipped, Version: probe.DaemonVersion, Detail: "the desktop app manages this daemon"}
	case !ok:
		return Result{Outcome: Skipped, Version: probe.DaemonVersion, Detail: "no build for " + platform}
	}
	ctx, cancel = context.WithTimeout(ctx, nodeTimeout)
	defer cancel()
	args := []string{"rollout", "apply", "--build-version", b.Version, "--sha256", bin.SHA256, "--commit", b.Commit, "--soak", n.opts.Soak.String()}
	if n.opts.ReplacePinned {
		args = append(args, "--replace-pinned")
	}
	if retry {
		args = append(args, "--retry")
	}
	var link sshtunnel.Link
	if n.opts.Target != nil {
		link = func(ctx context.Context) (string, error) { return n.opts.Target.Link(ctx, b, platform) }
	}
	out, err := sshtunnel.RunDelivered(ctx, n.target, sshtunnel.LocalBinary{Path: bin.Path, Platform: probe.Platform, Version: b.Version, SHA256: bin.SHA256, Size: bin.Size}, probe.Home, b.name(platform), link, args...)
	if err != nil {
		return undelivered(err)
	}
	res, err := ParseResult(out)
	if err != nil {
		return Result{Outcome: Failed, Version: probe.DaemonVersion, Detail: err.Error()}
	}
	return res
}

// undelivered is the result for a node that could not be told to roll, or whose answer got lost. The daemon there is healthy or being brought back by its load balancer, and the next try finds out which version runs.
func undelivered(err error) Result {
	var be *sshtunnel.BootstrapError
	if errors.As(err, &be) && be.Code == sshtunnel.ErrUnsupportedPlatform {
		return Result{Outcome: Skipped, Detail: err.Error()}
	}
	return Result{Outcome: Waiting, Detail: err.Error()}
}

func isPlainJSONString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' || c >= 0x7f {
			return false
		}
	}
	return true
}

// FormatResult writes the line by which `kaji rollout apply` reports to the computer that runs the rollout.
func FormatResult(r Result) string {
	if isPlainJSONString(string(r.Outcome)) && isPlainJSONString(r.From) && isPlainJSONString(r.Version) && isPlainJSONString(r.Detail) {
		var b strings.Builder
		b.Grow(len(resultPrefix) + 48 + len(r.Outcome) + len(r.From) + len(r.Version) + len(r.Detail))
		b.WriteString(resultPrefix)
		b.WriteString(`{"outcome":"`)
		b.WriteString(string(r.Outcome))
		b.WriteByte('"')
		if r.From != "" {
			b.WriteString(`,"from":"`)
			b.WriteString(r.From)
			b.WriteByte('"')
		}
		if r.Version != "" {
			b.WriteString(`,"version":"`)
			b.WriteString(r.Version)
			b.WriteByte('"')
		}
		if r.Detail != "" {
			b.WriteString(`,"detail":"`)
			b.WriteString(r.Detail)
			b.WriteByte('"')
		}
		b.WriteByte('}')
		return b.String()
	}
	data, _ := json.Marshal(r)
	return resultPrefix + string(data)
}

func parseResultFast(s string, r *Result) bool {
	n := len(s)
	i := 0
	for i < n && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i >= n || s[i] != '{' {
		return false
	}
	i++
	parsed := *r
	for {
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= n {
			return false
		}
		if s[i] == '}' {
			i++
			for i < n && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			if i != n {
				return false
			}
			*r = parsed
			return true
		}
		if s[i] != '"' {
			return false
		}
		i++
		kStart := i
		for i < n && s[i] != '"' {
			if s[i] == '\\' || s[i] < 0x20 {
				return false
			}
			i++
		}
		if i >= n {
			return false
		}
		key := s[kStart:i]
		i++
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= n || s[i] != ':' {
			return false
		}
		i++
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= n || s[i] != '"' {
			return false
		}
		i++
		vStart := i
		for i < n && s[i] != '"' {
			if s[i] == '\\' || s[i] < 0x20 {
				return false
			}
			i++
		}
		if i >= n {
			return false
		}
		val := s[vStart:i]
		i++
		switch key {
		case "outcome":
			parsed.Outcome = Outcome(val)
		case "from":
			parsed.From = val
		case "version":
			parsed.Version = val
		case "detail":
			parsed.Detail = val
		default:
			return false
		}
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < n && s[i] == ',' {
			i++
			continue
		}
		if i < n && s[i] == '}' {
			continue
		}
		return false
	}
}

// ParseResult finds the line of FormatResult in the output of a node.
func ParseResult(out string) (Result, error) {
	var r Result
	if strings.Contains(out, resultPrefix) {
		for len(out) > 0 {
			var line string
			if nl := strings.IndexByte(out, '\n'); nl >= 0 {
				line = out[:nl]
				out = out[nl+1:]
			} else {
				line = out
				out = ""
			}
			if data, ok := strings.CutPrefix(strings.TrimSpace(line), resultPrefix); ok {
				if !parseResultFast(data, &r) {
					if err := json.Unmarshal([]byte(data), &r); err != nil {
						return r, fmt.Errorf("read the result of the node: %w", err)
					}
				}
			}
		}
	}
	if r.Outcome == "" {
		return r, errors.New("the node did not report a result")
	}
	return r, nil
}
