//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// ACPProviderSpec configures a generic ACP / JSON-line CLI coding agent provider.
type ACPProviderSpec struct {
	ID          string
	Label       string
	Description string
	Command     string
	Args        []string
	Env         map[string]string
	DocsURL     string
	Source      string
	Models      []protocol.AgentModelDefinition
}

// ACPProvider runs an ACP or streaming CLI agent subprocess.
type ACPProvider struct {
	spec ACPProviderSpec
	conf protocol.ProviderUserConf
}

func NewACPProvider(spec ACPProviderSpec, conf protocol.ProviderUserConf) *ACPProvider {
	if spec.Source == "" {
		spec.Source = "builtin"
	}
	return &ACPProvider{spec: spec, conf: conf}
}

func (p *ACPProvider) ID() string { return p.spec.ID }

func (p *ACPProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

func (p *ACPProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(p.conf.BinaryPath, p.spec.Command)
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
	}
	models := p.spec.Models
	if len(models) == 0 {
		models = []protocol.AgentModelDefinition{
			{Provider: p.spec.ID, ID: "default", Label: "Default", IsDefault: true, IsSelectable: true},
		}
	}
	return protocol.ProviderSnapshotEntry{
		Provider:      p.spec.ID,
		Label:         p.spec.Label,
		Description:   p.spec.Description,
		DocsURL:       p.spec.DocsURL,
		Source:        p.spec.Source,
		Status:        status,
		Enabled:       true,
		BinaryPath:    bin,
		FetchedAt:     nowISO(),
		DefaultModeID: "default",
		Modes:         defaultModes(),
		Models:        models,
	}
}

func (p *ACPProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, ok := lookupBinary(p.conf.BinaryPath, p.spec.Command)
	if !ok {
		return TurnResult{}, fmt.Errorf("%s CLI (%s) not found on PATH", p.spec.Label, p.spec.Command)
	}
	args := append([]string(nil), p.spec.Args...)
	args = append(args, req.Prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	if len(p.spec.Env) > 0 {
		env := os.Environ()
		for k, v := range p.spec.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}

	var result TurnResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err == nil {
			if txt, ok := ev["text"].(string); ok && txt != "" {
				sink.OnAssistantDelta(txt)
				result.LastText += txt
				continue
			}
			if delta, ok := ev["delta"].(string); ok && delta != "" {
				sink.OnAssistantDelta(delta)
				result.LastText += delta
				continue
			}
		}
		if strings.TrimSpace(line) != "" {
			sink.OnAssistantDelta(line + "\n")
			result.LastText += line + "\n"
		}
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, errors.New(msg)
	}
	return result, nil
}

func (p *ACPProvider) ListSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
