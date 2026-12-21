//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// piModelRoleArgs maps OMP's role model options onto its CLI flags (smolModel -> --smol, slowModel -> --slow, planModel -> --plan).
func piModelRoleArgs(opts map[string]any) []string {
	var args []string
	if v := optionString(opts, "smolModel"); v != "" {
		args = append(args, "--smol", v)
	}
	if v := optionString(opts, "slowModel"); v != "" {
		args = append(args, "--slow", v)
	}
	if v := optionString(opts, "planModel"); v != "" {
		args = append(args, "--plan", v)
	}
	return args
}

var piThinkingLevels = []protocol.AgentSelectOption{
	{ID: "off", Label: "Off", Description: "No extra reasoning"},
	{ID: "minimal", Label: "Minimal", Description: "Light reasoning"},
	{ID: "low", Label: "Low", Description: "Faster reasoning"},
	{ID: "medium", Label: "Medium", Description: "Balanced reasoning"},
	{ID: "high", Label: "High", Description: "Deeper reasoning"},
	{ID: "xhigh", Label: "XHigh", Description: "Very deep reasoning"},
	{ID: "max", Label: "Max", Description: "Extreme reasoning"},
}

type piModel struct {
	Provider         string             `json:"provider"`
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Reasoning        bool               `json:"reasoning"`
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap"`
	ContextWindow    int                `json:"contextWindow"`
}

// mapPiModel follows Paseo's resolvePiThinkingConfig: levels mapped to null are unsupported, xhigh/max need an explicit mapping, and the default clamps upward from medium.
func mapPiModel(providerID string, m piModel) protocol.AgentModelDefinition {
	label := m.Name
	if label == "" {
		label = m.ID
	}
	md := protocol.AgentModelDefinition{Provider: providerID, ID: m.Provider + "/" + m.ID, Label: label, Description: m.Provider + "/" + m.ID, IsSelectable: true, ContextWindowMaxTokens: m.ContextWindow}
	if !m.Reasoning {
		return md
	}
	var supported []protocol.AgentSelectOption
	for _, opt := range piThinkingLevels {
		mapped, present := m.ThinkingLevelMap[opt.ID]
		if present && mapped == nil {
			continue
		}
		if (opt.ID == "xhigh" || opt.ID == "max") && !present {
			continue
		}
		supported = append(supported, opt)
	}
	def := ""
	mediumIdx := 3
	for _, opt := range supported {
		if levelIndex(opt.ID) >= mediumIdx {
			def = opt.ID
			break
		}
	}
	if def == "" && len(supported) > 0 {
		def = supported[len(supported)-1].ID
	}
	for i := range supported {
		supported[i].IsDefault = supported[i].ID == def
	}
	md.ThinkingOptions = supported
	md.DefaultThinkingOptionID = def
	return md
}

func levelIndex(id string) int {
	for i, opt := range piThinkingLevels {
		if opt.ID == id {
			return i
		}
	}
	return -1
}

// piProbe talks Pi's JSONL-RPC (`{"id","type"}` commands answered by `{"type":"response"}` frames) for catalog and command queries.
type piProbe struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[string]chan piRPCResponse
	// readErr is why reading Pi's output failed; set before pending calls are released.
	readErr error
	done    chan struct{}
}

func startPiProbe(ctx context.Context, bin string, args []string, dir string, env []string) (*piProbe, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	isolateProcessGroup(cmd)
	cmd.Cancel = func() error {
		killProcessGroup(cmd)
		return nil
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &piProbe{cmd: cmd, stdin: stdin, pending: make(map[string]chan piRPCResponse), done: make(chan struct{})}
	go func() {
		defer close(p.done)
		defer func() {
			p.mu.Lock()
			for k, ch := range p.pending {
				close(ch)
				delete(p.pending, k)
			}
			p.mu.Unlock()
		}()
		lines := stdiorpc.NewLineReader(stdout)
		for line := range lines.Lines() {
			var resp piRPCResponse
			if json.Unmarshal(line, &resp) != nil || resp.Type != "response" || resp.ID == "" {
				continue
			}
			p.mu.Lock()
			ch := p.pending[resp.ID]
			p.mu.Unlock()
			if ch != nil {
				ch <- resp
			}
		}
		p.readErr = lines.Err()
	}()
	return p, nil
}

func (p *piProbe) call(ctx context.Context, typ string) (json.RawMessage, error) {
	id := fmt.Sprintf("probe-%d", p.nextID.Add(1))
	ch := make(chan piRPCResponse, 1)
	p.mu.Lock()
	p.pending[id] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}()
	b, _ := json.Marshal(map[string]any{"id": id, "type": typ})
	p.writeMu.Lock()
	_, err := p.stdin.Write(append(b, '\n'))
	p.writeMu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			if p.readErr != nil {
				return nil, fmt.Errorf("%s: reading pi output: %w", typ, p.readErr)
			}
			return nil, fmt.Errorf("%s: process exited", typ)
		}
		if !resp.Success {
			return nil, fmt.Errorf("%s: %s", typ, resp.Error)
		}
		return resp.Data, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *piProbe) close() {
	_ = p.stdin.Close()
	killProcessGroup(p.cmd)
	<-p.done
	_ = p.cmd.Wait()
}

func (p *PiRPCProvider) startProbe(ctx context.Context, dir string, launch LaunchOverride) (*piProbe, error) {
	bin, prefix, ok := launch.resolve(p.conf.BinaryPath, p.spec.Command)
	if !ok {
		return nil, errNotInstalled
	}
	if dir == "" {
		dir = probeDir()
	}
	return startPiProbe(ctx, bin, append(prefix, p.spec.Args...), dir, launch.environ(probeEnv))
}

// FetchCatalog lists the models Pi/OMP can use (get_available_models), marking the model a fresh session starts on (get_state) as default.
func (p *PiRPCProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	probe, err := p.startProbe(ctx, "", launch)
	if err != nil {
		return ProviderCatalog{}, err
	}
	defer probe.close()
	raw, err := probe.call(ctx, "get_available_models")
	if err != nil {
		return ProviderCatalog{}, err
	}
	var data struct {
		Models []piModel `json:"models"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return ProviderCatalog{}, err
	}
	var configured struct {
		Model *piModel `json:"model"`
	}
	if stRaw, err := probe.call(ctx, "get_state"); err == nil {
		_ = json.Unmarshal(stRaw, &configured)
	}
	models := make([]protocol.AgentModelDefinition, 0, len(data.Models))
	for _, m := range data.Models {
		md := mapPiModel(p.spec.ID, m)
		if configured.Model != nil && configured.Model.Provider == m.Provider && configured.Model.ID == m.ID {
			md.IsDefault = true
		}
		models = append(models, md)
	}
	return ProviderCatalog{Models: models}, nil
}

// ListCommands returns Pi's extension, prompt and skill commands (get_commands).
func (p *PiRPCProvider) ListCommands(ctx context.Context, cwd string, launch LaunchOverride) ([]protocol.SlashCommand, error) {
	probe, err := p.startProbe(ctx, cwd, launch)
	if err != nil {
		return nil, err
	}
	defer probe.close()
	raw, err := probe.call(ctx, "get_commands")
	if err != nil {
		return nil, err
	}
	var data struct {
		Commands []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Input       *struct {
				Hint string `json:"hint"`
			} `json:"input"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	out := make([]protocol.SlashCommand, 0, len(data.Commands))
	for _, c := range data.Commands {
		cmd := protocol.SlashCommand{Name: "/" + strings.TrimPrefix(c.Name, "/"), Description: c.Description, Source: "provider"}
		if c.Input != nil {
			cmd.ArgsHint = c.Input.Hint
		}
		out = append(out, cmd)
	}
	return out, nil
}
