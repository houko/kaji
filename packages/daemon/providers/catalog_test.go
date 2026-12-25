//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type sessionInfoSink struct {
	*recordingSink
	mu    sync.Mutex
	infos []SessionInfo
}

func (s *sessionInfoSink) OnSessionInfo(info SessionInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infos = append(s.infos, info)
}

// runFakeRichACPServer answers like an ACP agent that reports modes, models and config options, runs a command through the client's terminal capability and sends session-level updates.
func runFakeRichACPServer() {
	enc := json.NewEncoder(os.Stdout)
	var encMu sync.Mutex
	send := func(v any) {
		encMu.Lock()
		defer encMu.Unlock()
		_ = enc.Encode(v)
	}
	notify := func(update map[string]any) {
		send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "rich-1", "update": update}})
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var calls []string
	var promptID json.RawMessage
	termID := ""
	termOutput := ""
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		if msg.Method == "" && len(msg.ID) > 0 {
			switch strings.Trim(string(msg.ID), `"`) {
			case "t-create":
				var r struct {
					TerminalID string `json:"terminalId"`
				}
				_ = json.Unmarshal(msg.Result, &r)
				termID = r.TerminalID
				send(map[string]any{"jsonrpc": "2.0", "id": "t-wait", "method": "terminal/wait_for_exit", "params": map[string]any{"sessionId": "rich-1", "terminalId": termID}})
			case "t-wait":
				send(map[string]any{"jsonrpc": "2.0", "id": "t-out", "method": "terminal/output", "params": map[string]any{"sessionId": "rich-1", "terminalId": termID}})
			case "t-out":
				var r struct {
					Output     string         `json:"output"`
					ExitStatus map[string]any `json:"exitStatus"`
				}
				_ = json.Unmarshal(msg.Result, &r)
				termOutput = strings.TrimSpace(r.Output)
				send(map[string]any{"jsonrpc": "2.0", "id": "t-release", "method": "terminal/release", "params": map[string]any{"sessionId": "rich-1", "terminalId": termID}})
			case "t-release":
				notify(map[string]any{"sessionUpdate": "usage_update", "used": 1200, "size": 200000})
				notify(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "plan"})
				notify(map[string]any{"sessionUpdate": "session_info_update", "title": "Rich session"})
				notify(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": fmt.Sprintf("rich-ok calls=%s terminal=%s", strings.Join(calls, ","), termOutput)}})
				send(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 40, "outputTokens": 9, "cachedReadTokens": 3}}})
			}
			continue
		}
		var params map[string]any
		_ = json.Unmarshal(msg.Params, &params)
		switch msg.Method {
		case "initialize":
			caps, _ := params["clientCapabilities"].(map[string]any)
			if caps["terminal"] == true {
				calls = append(calls, "terminal-cap")
			}
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			modes := []map[string]any{{"id": "default", "name": "Default"}, {"id": "plan", "name": "Plan"}, {"id": "yolo", "name": "YOLO", "description": "No approvals"}}
			models := []map[string]any{{"modelId": "m1", "name": "Model One"}, {"modelId": "m2", "name": "Model Two", "_meta": map[string]any{"supportsReasoningEffort": false}}}
			if _, err := os.Stat("rich-project"); err == nil {
				modes = append(modes, map[string]any{"id": "ship", "name": "Ship"})
				models = append(models, map[string]any{"modelId": "m3", "name": "Model Three"})
			}
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{
				"sessionId": "rich-1",
				"modes":     map[string]any{"currentModeId": "default", "availableModes": modes},
				"models":    map[string]any{"currentModelId": "m1", "availableModels": models},
				"configOptions": []map[string]any{{
					"id": "effort", "name": "Effort", "category": "thought_level", "type": "select", "currentValue": "medium",
					"options": []map[string]any{{"value": "low", "name": "Low"}, {"value": "medium", "name": "Medium"}, {"value": "high", "name": "High"}},
				}},
			}})
			notify(map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []map[string]any{
				{"name": "review", "description": "Review changes", "input": map[string]any{"hint": "<path>"}},
			}})
		case "session/set_mode":
			calls = append(calls, "set_mode="+fmt.Sprint(params["modeId"]))
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/set_model":
			calls = append(calls, "set_model="+fmt.Sprint(params["modelId"]))
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/set_config_option":
			calls = append(calls, fmt.Sprintf("%v=%v", params["configId"], params["value"]))
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"configOptions": []any{}}})
		case "session/prompt":
			promptID = msg.ID
			send(map[string]any{"jsonrpc": "2.0", "id": "t-create", "method": "terminal/create", "params": map[string]any{"sessionId": "rich-1", "command": "echo", "args": []string{"term-hi"}}})
		}
	}
}

func TestACPProviderSessionStateTerminalsAndUpdates(t *testing.T) {
	bin := writeHelperWrapper(t, "acp-rich")
	p := NewACPProvider(ACPProviderSpec{ID: "rich", Label: "Rich", Command: bin, Args: []string{"--acp"}}, protocol.ProviderUserConf{})
	sink := &sessionInfoSink{recordingSink: newRecordingSink()}
	res, err := p.RunTurn(context.Background(), TurnRequest{
		Cwd:            t.TempDir(),
		Prompt:         "go",
		Mode:           "full-access",
		Model:          "m2",
		ThinkingOption: "high",
	}, sink)
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	want := "rich-ok calls=terminal-cap,set_mode=yolo,set_model=m2,effort=high terminal=term-hi"
	if !strings.Contains(sink.assistant, want) {
		t.Fatalf("assistant = %q, want %q", sink.assistant, want)
	}
	if res.Usage == nil || res.Usage.InputTokens != 40 || res.Usage.CachedInputTokens != 3 || res.Usage.ContextWindowMaxTokens != 200000 || res.Usage.ContextWindowUsed != 1200 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	sink.mu.Lock()
	infos := append([]SessionInfo(nil), sink.infos...)
	sink.mu.Unlock()
	if len(infos) != 2 || infos[0].ModeID != "plan" || infos[1].Title != "Rich session" {
		t.Fatalf("session infos = %+v", infos)
	}
	cmds, _ := p.ListCommands(context.Background(), "", LaunchOverride{})
	if len(cmds) != 1 || cmds[0].Name != "/review" || cmds[0].ArgsHint != "<path>" {
		t.Fatalf("commands = %+v", cmds)
	}
}

func TestACPFetchCatalogReadsSessionState(t *testing.T) {
	bin := writeHelperWrapper(t, "acp-rich")
	p := NewACPProvider(ACPProviderSpec{ID: "rich", Label: "Rich", Command: bin, Args: []string{"--acp"}}, protocol.ProviderUserConf{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cat, err := p.FetchCatalog(ctx, LaunchOverride{})
	if err != nil {
		t.Fatalf("FetchCatalog: %v", err)
	}
	// Kaji's auto mode follows the agent's default mode.
	if len(cat.Modes) != 4 || cat.Modes[1].ID != protocol.SessionModeAuto || cat.Modes[3].ID != "yolo" {
		t.Fatalf("modes = %+v", cat.Modes)
	}
	if len(cat.Models) != 2 || !cat.Models[0].IsDefault || len(cat.Models[0].ThinkingOptions) != 3 || cat.Models[0].DefaultThinkingOptionID != "medium" {
		t.Fatalf("model one = %+v", cat.Models)
	}
	if !cat.ModelsComplete {
		t.Fatal("a session ignores models the agent does not list, so the list is complete")
	}
	if len(cat.Models[1].ThinkingOptions) != 0 {
		t.Fatalf("model two should not reason: %+v", cat.Models[1])
	}
	if len(cat.Commands) != 1 || cat.Commands[0].Name != "/review" {
		t.Fatalf("commands = %+v", cat.Commands)
	}
}

// runFakeCodexCatalogServer answers model/list and collaborationMode/list, and echoes the turn's service tier, collaboration mode and thread config.
func runFakeCodexCatalogServer() {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	threadConfig := ""
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.Method == "" {
			continue
		}
		var id any
		_ = json.Unmarshal(msg.ID, &id)
		var params map[string]any
		_ = json.Unmarshal(msg.Params, &params)
		reply := func(result any) { _ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
		switch msg.Method {
		case "initialize":
			reply(map[string]any{"userAgent": "codex/0.170.0"})
		case "model/list":
			reply(map[string]any{"data": []map[string]any{
				{"id": "gpt-x", "displayName": "GPT X", "isDefault": true, "defaultReasoningEffort": "medium",
					"supportedReasoningEfforts": []map[string]any{{"reasoningEffort": "low"}, {"reasoningEffort": "medium"}, {"reasoningEffort": "xhigh"}},
					"serviceTiers":              []map[string]any{{"id": "fast", "name": "Fast", "description": "Priority"}}},
				{"id": "gpt-mini", "displayName": "GPT Mini"},
			}})
		case "collaborationMode/list":
			reply(map[string]any{"data": []map[string]any{
				{"name": "Code", "mode": "code"},
				{"name": "Plan", "mode": "plan", "developer_instructions": "plan only"},
			}})
		case "thread/start":
			b, _ := json.Marshal(params["config"])
			threadConfig = string(b)
			reply(map[string]any{"thread": map[string]any{"id": "thr-1"}})
		case "turn/start":
			reply(map[string]any{"turn": map[string]any{"id": "turn-1"}})
			mode, _ := params["collaborationMode"].(map[string]any)
			text := fmt.Sprintf("tier=%v mode=%v config=%s", params["serviceTier"], mode["mode"], threadConfig)
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "item/completed", "params": map[string]any{"item": map[string]any{"id": "msg-1", "type": "agentMessage", "text": text}}})
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "turn-1", "status": "completed"}}})
		}
	}
}

func TestCodexCatalogAndProviderOptions(t *testing.T) {
	bin := writeHelperWrapper(t, "codex-catalog")
	cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cat, err := cx.FetchCatalog(ctx, LaunchOverride{})
	if err != nil {
		t.Fatalf("FetchCatalog: %v", err)
	}
	if len(cat.Models) != 2 || cat.Models[0].ID != "gpt-x" || !cat.Models[0].IsDefault || cat.Models[0].DefaultThinkingOptionID != "medium" || cat.Models[0].ThinkingOptions[2].Label != "Extra High" {
		t.Fatalf("models = %+v", cat.Models)
	}
	if len(cat.Controls) != 2 || cat.Controls[0].Key != "service_tier" || cat.Controls[1].Key != "plan_mode" {
		t.Fatalf("controls = %+v", cat.Controls)
	}
	var tierValues []string
	for _, c := range cat.Controls[0].Choices {
		tierValues = append(tierValues, c.Value)
	}
	if strings.Join(tierValues, ",") != "default,flex,fast" {
		t.Fatalf("speed choices = %v", tierValues)
	}

	sink := newRecordingSink()
	_, err = cx.RunTurn(ctx, TurnRequest{
		Cwd:     t.TempDir(),
		Prompt:  "plan it",
		Options: map[string]any{"service_tier": "flex", "plan_mode": true, "sandbox_mode": "read-only"},
		Launch:  LaunchOverride{Env: map[string]string{"OPENAI_BASE_URL": "https://relay.example.com/", "OPENAI_API_KEY": "sk-test"}, ProfileID: "my-codex", ProfileLabel: "My Codex"},
	}, sink)
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	for _, want := range []string{"tier=flex", "mode=plan", `"sandbox_mode":"read-only"`, `"model_provider":"kaji:my-codex"`, `"base_url":"https://relay.example.com/v1"`, `"env_key":"OPENAI_API_KEY"`} {
		if !strings.Contains(sink.assistant, want) {
			t.Fatalf("assistant %q missing %q", sink.assistant, want)
		}
	}
}

func TestCodexExecConfigArgs(t *testing.T) {
	args := codexExecConfigArgs(TurnRequest{Options: map[string]any{"approval_policy": "never", "service_tier": "flex", "features": map[string]any{"web_search": true}}})
	got := strings.Join(args, " ")
	if got != `-c approval_policy='never' -c features.web_search=true` {
		t.Fatalf("args = %q", got)
	}
}

func TestPiCatalogAndCommands(t *testing.T) {
	bin := writeHelperWrapper(t, "pi")
	p := NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi", Command: bin}, protocol.ProviderUserConf{BinaryPath: bin})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cat, err := p.FetchCatalog(ctx, LaunchOverride{})
	if err != nil {
		t.Fatalf("FetchCatalog: %v", err)
	}
	if len(cat.Models) != 2 || cat.Models[0].ID != "anthropic/claude-x" || !cat.Models[0].IsDefault {
		t.Fatalf("models = %+v", cat.Models)
	}
	var levels []string
	for _, o := range cat.Models[0].ThinkingOptions {
		levels = append(levels, o.ID)
	}
	if strings.Join(levels, ",") != "minimal,low,medium,high,xhigh" || cat.Models[0].DefaultThinkingOptionID != "medium" {
		t.Fatalf("thinking = %v default=%s", levels, cat.Models[0].DefaultThinkingOptionID)
	}
	if len(cat.Models[1].ThinkingOptions) != 0 {
		t.Fatalf("non-reasoning model has thinking options: %+v", cat.Models[1])
	}
	cmds, err := p.ListCommands(ctx, t.TempDir(), LaunchOverride{})
	if err != nil || len(cmds) != 1 || cmds[0].Name != "/compact" || cmds[0].ArgsHint != "[focus]" {
		t.Fatalf("commands = %+v err=%v", cmds, err)
	}
}

func TestClaudeCommandsSkillsAndSettingsModels(t *testing.T) {
	configDir := t.TempDir()
	cwd := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(configDir, "commands", "deploy.md"), "---\ndescription: Deploy the app\nargument-hint: <env>\n---\nDeploy $ARGUMENTS\n")
	write(filepath.Join(configDir, "commands", "git", "sync.md"), "# Sync\nSync with upstream\n")
	write(filepath.Join(configDir, "skills", "audit", "SKILL.md"), "---\nname: audit\ndescription: Security audit\n---\n")
	write(filepath.Join(cwd, ".claude", "commands", "local.md"), "Project command\n")
	write(filepath.Join(configDir, "settings.json"), `{"model":"glm-5.1","env":{"ANTHROPIC_DEFAULT_OPUS_MODEL":"claude-opus-5-5","ANTHROPIC_SMALL_FAST_MODEL":"glm-4.5-air"}}`)

	cl := NewClaudeProvider(protocol.ProviderUserConf{})
	launch := LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": configDir}}
	cmds, err := cl.ListCommands(context.Background(), cwd, launch)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]protocol.SlashCommand{}
	for _, c := range cmds {
		got[c.Name] = c
	}
	if got["/deploy"].Description != "Deploy the app" || got["/deploy"].ArgsHint != "<env>" {
		t.Fatalf("deploy = %+v", got["/deploy"])
	}
	if got["/git:sync"].Description != "Sync with upstream" || got["/audit"].Description != "Security audit" || got["/local"].Description != "Project command" {
		t.Fatalf("commands = %+v", cmds)
	}

	cat, err := cl.FetchCatalog(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, m := range cat.Models {
		ids[m.ID] = true
	}
	if !ids["glm-5.1"] || !ids["glm-4.5-air"] || !ids["claude-opus-5-5"] {
		t.Fatalf("settings models missing: %v", ids)
	}
	if pinned := findModel(cat.Models, "claude-opus-5-5"); !hasOption(pinned.ThinkingOptions, "xhigh") || pinned.IsDefault {
		t.Fatalf("a full Claude name takes its family's thinking levels: %+v", pinned)
	}
	if glm := findModel(cat.Models, "glm-5.1"); hasOption(glm.ThinkingOptions, "xhigh") || glm.DefaultThinkingOptionID != "high" {
		t.Fatalf("a gateway's model takes the standard thinking levels: %+v", glm)
	}

	// An alias in settings.json is the built-in choice, not a second one.
	write(filepath.Join(configDir, "settings.json"), `{"model":"opus"}`)
	cat, err = cl.FetchCatalog(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range cat.Models {
		if m.ID == "opus" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the opus alias is listed %d times", count)
	}
}

func TestClaudeModelPicker(t *testing.T) {
	configDir, managedDir := t.TempDir(), t.TempDir()
	saved := claudeManagedSettingsDir
	claudeManagedSettingsDir = managedDir
	t.Cleanup(func() { claudeManagedSettingsDir = saved })
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	user := filepath.Join(configDir, "settings.json")
	models := func() (string, []protocol.AgentModelDefinition) {
		t.Helper()
		cat, err := NewClaudeProvider(protocol.ProviderUserConf{}).FetchCatalog(context.Background(), LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": configDir}})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, m := range cat.Models {
			id := m.ID
			if m.IsDefault {
				id += "*"
			}
			ids = append(ids, id)
		}
		return strings.Join(ids, " "), cat.Models
	}
	expect := func(what, want string) []protocol.AgentModelDefinition {
		t.Helper()
		got, list := models()
		if got != want {
			t.Fatalf("%s: models are %q, want %q", what, got, want)
		}
		return list
	}

	write(user, `{"model":"glm-5.1","modelPicker":{"options":[{"model":"gw/large","label":"Large","description":"For hard work","behavesAs":"claude-opus-5-5"},{"model":"gw/small"},{"label":"no model"},7,{"model":"gw/small","label":"again"},{"model":"sonnet","label":"Ours"}]}}`)
	list := expect("added to the built-in models", "opus* fable sonnet haiku gw/large gw/small glm-5.1")
	if m := findModel(list, "gw/large"); m.Label != "Large" || m.Description != "For hard work" || !m.IsSelectable || !hasOption(m.ThinkingOptions, "xhigh") {
		t.Fatalf("gw/large = %+v", m)
	}
	if m := findModel(list, "gw/small"); m.Label != "gw/small" || hasOption(m.ThinkingOptions, "xhigh") || m.DefaultThinkingOptionID != "high" {
		t.Fatalf("gw/small = %+v", m)
	}
	if m := findModel(list, "sonnet"); m.Label != "Sonnet" {
		t.Fatalf("a listed model that is built in shows twice or renamed: %+v", m)
	}

	write(user, `{"model":"gw/small","modelPicker":{"replaceBuiltInOptions":true,"options":[{"model":"gw/large"},{"model":"gw/small"},{"model":"opus","label":"Opus here"}]}}`)
	list = expect("instead of the built-in models", "gw/large gw/small* opus")
	if m := findModel(list, "opus"); m.Label != "Opus here" || !hasOption(m.ThinkingOptions, "xhigh") {
		t.Fatalf("opus = %+v", m)
	}
	write(user, `{"modelPicker":{"replaceBuiltInOptions":true,"options":[{"label":"no model"}]}}`)
	expect("a list without any model replaces nothing", "opus* fable sonnet haiku")

	write(user, `{"model":"glm-5.1","modelPicker":{"options":[{"model":"mine"}]}}`)
	write(filepath.Join(managedDir, "managed-settings.json"), `{"modelPicker":{"options":[{"model":"org/base"}]}}`)
	expect("the organization's list instead of the user's", "opus* fable sonnet haiku org/base glm-5.1")
	write(filepath.Join(managedDir, "managed-settings.d", "20-models.json"), `{"modelPicker":{"replaceBuiltInOptions":true,"options":[{"model":"org/a"},{"model":"org/b"}]}}`)
	write(filepath.Join(managedDir, "managed-settings.d", "30-other.json"), `{"env":{}}`)
	expect("the last managed file that sets it", "org/a* org/b")
	if ids := defaultClaudeAliasModels; ids[0].Label != "Opus" || !ids[0].IsDefault {
		t.Fatalf("the shared list of aliases changed: %+v", ids[0])
	}
}

func hasOption(options []protocol.AgentSelectOption, id string) bool {
	return slices.ContainsFunc(options, func(o protocol.AgentSelectOption) bool { return o.ID == id })
}

func TestClaudeCatalogOffersAliases(t *testing.T) {
	cl := NewClaudeProvider(protocol.ProviderUserConf{})
	cat, err := cl.FetchCatalog(context.Background(), LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range cat.Models {
		ids = append(ids, m.ID)
		if strings.ContainsAny(m.ID+m.Label+m.Description, "0123456789") {
			t.Errorf("built-in model names a version: %+v", m)
		}
		if m.ContextWindowMaxTokens != 0 {
			t.Errorf("%s claims a context window of %d", m.ID, m.ContextWindowMaxTokens)
		}
		if m.IsDefault != (m.ID == "opus") || !m.IsSelectable {
			t.Errorf("%s: default %v, selectable %v", m.ID, m.IsDefault, m.IsSelectable)
		}
		if len(m.ThinkingOptions) != 5 || !hasOption(m.ThinkingOptions, m.DefaultThinkingOptionID) {
			t.Errorf("%s thinking = %+v, default %q", m.ID, m.ThinkingOptions, m.DefaultThinkingOptionID)
		}
	}
	if got := strings.Join(ids, ","); got != "opus,fable,sonnet,haiku" {
		t.Fatalf("models = %s", got)
	}
	controls := map[string]string{}
	for _, c := range cat.Controls {
		controls[c.Key] = strings.Join(c.Models, ",")
	}
	if controls["fast_mode"] != "opus,fable" || controls["ultracode"] != "opus,fable,sonnet,haiku" {
		t.Fatalf("controls = %v", controls)
	}
}

func TestClaudeFastModeByFamily(t *testing.T) {
	for model, want := range map[string]bool{
		"": true, "opus": true, "opus[1m]": true, "fable": true, "claude-opus-5-5": true, "claude-opus-99[1m]": true, "claude-fable-99": true,
		"sonnet": false, "haiku": false, "claude-sonnet-5-5": false, "opusplan": false, "glm-5.1": false,
	} {
		args := claudeOptionArgs(TurnRequest{Model: model, Options: map[string]any{"fast_mode": true}})
		if got, want := strings.Join(args, " "), fmt.Sprintf(`--settings {"fastMode":%v}`, want); got != want {
			t.Errorf("%q: args %s, want %s", model, got, want)
		}
	}
}

func TestClaudeProfileDefaultModelByFullName(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	conf := protocol.ProviderUserConf{BinaryPath: "/nonexistent", DefaultModel: "claude-sonnet-5-5"}
	p := newProfileProvider("claude", "claude", NewClaudeProvider(conf), conf)
	var defaults []string
	for _, m := range p.Snapshot(context.Background()).Models {
		if m.IsDefault {
			defaults = append(defaults, m.ID)
		}
	}
	if strings.Join(defaults, ",") != "claude-sonnet-5-5" {
		t.Fatalf("default models = %v", defaults)
	}
}

func TestRegistryProviderProfiles(t *testing.T) {
	// Listing snapshots would otherwise start catalog probes of every built-in CLI installed on this machine (`opencode acp`, `codex app-server`, ...).
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	fakeClaude := writeHelperWrapper(t, "claude")
	cfg := protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"zai": {
			Extends:         "claude",
			Label:           "ZAI",
			Description:     "GLM coding plan",
			Command:         []string{fakeClaude},
			Env:             map[string]string{"KAJI_PROFILE_PROBE": "zai-env"},
			DisallowedTools: []string{"WebSearch"},
			Options:         map[string]any{"fast_mode": true},
			Models: []protocol.ProviderProfileModel{
				{ID: "glm-4.5-air", Label: "GLM 4.5 Air"},
				{ID: "glm-5-turbo", Label: "GLM 5 Turbo", IsDefault: true},
			},
			Order: 2,
		},
		"claude-work":  {Extends: "claude", Label: "Claude (Work)", AdditionalModels: []protocol.ProviderProfileModel{{ID: "claude-opus-5-5", Label: "Opus (work)"}, {ID: "custom-x", Label: "Custom X"}}, Order: 1},
		"codex":        {Disabled: true},
		"Bad_ID":       {Extends: "claude", Label: "Bad"},
		"acp-no-cmd":   {Extends: "acp", Label: "No command"},
		"nope":         {Extends: "copilot", Label: "Unknown base"},
		"plain-config": {BinaryPath: "/nonexistent"},
	}}
	r := NewRegistry(cfg)
	t.Cleanup(r.Close)
	snaps := r.Snapshots(context.Background())
	var order []string
	byID := map[string]protocol.ProviderSnapshotEntry{}
	for _, s := range snaps {
		order = append(order, s.Provider)
		byID[s.Provider] = s
	}
	if strings.Join(order, ",") != "claude,codex,opencode,cursor,kimi,pi,omp,gemini,kaji,everyapi-claude,everyapi-codex,everyapi-antigravity,claude-work,zai,demo" {
		t.Fatalf("order = %v", order)
	}
	if len(r.InvalidProfiles()) != 3 {
		t.Fatalf("invalid = %v", r.InvalidProfiles())
	}
	if byID["codex"].Enabled || !byID["claude"].Enabled {
		t.Fatalf("enabled flags: codex=%v claude=%v", byID["codex"].Enabled, byID["claude"].Enabled)
	}
	zai := byID["zai"]
	if zai.Label != "ZAI" || zai.Extends != "claude" || zai.Source != "custom" || zai.Status != protocol.ProviderStatusReady || zai.BinaryPath == "" {
		t.Fatalf("zai snapshot = %+v", zai)
	}
	if len(zai.Models) != 2 || zai.Models[0].Provider != "zai" || !zai.Models[1].IsDefault || zai.Models[0].IsDefault {
		t.Fatalf("zai models = %+v", zai.Models)
	}
	work := byID["claude-work"]
	var opus, custom *protocol.AgentModelDefinition
	for i := range work.Models {
		switch work.Models[i].ID {
		case "claude-opus-5-5":
			opus = &work.Models[i]
		case "custom-x":
			custom = &work.Models[i]
		}
	}
	if opus == nil || opus.Label != "Opus (work)" || len(opus.ThinkingOptions) == 0 || custom == nil {
		t.Fatalf("additional models not merged: %+v", work.Models)
	}

	prov, _ := r.Get("zai")
	sink := newRecordingSink()
	res, err := prov.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Model: "claude-opus-5-5"}, sink)
	if err != nil {
		t.Fatalf("zai RunTurn: %v", err)
	}
	if !strings.Contains(sink.assistant, "env=zai-env fast=true disallowed=true") {
		t.Fatalf("profile launch not applied: %q", sink.assistant)
	}
	if res.Persistence == nil || res.Persistence.Provider != "zai" {
		t.Fatalf("persistence = %+v", res.Persistence)
	}
	codex, _ := r.Get("codex")
	if _, err := codex.RunTurn(context.Background(), TurnRequest{Prompt: "x"}, newRecordingSink()); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled provider ran: %v", err)
	}
}

func TestMergeProviderOptions(t *testing.T) {
	base := map[string]any{"sandbox_mode": "read-only", "nested": map[string]any{"a": 1.0, "b": 2.0}, "list": []any{"x"}}
	over := map[string]any{"nested": map[string]any{"b": 3.0}, "list": []any{"y"}, "extra": nil}
	got := MergeProviderOptions(base, over)
	b, _ := json.Marshal(got)
	if string(b) != `{"extra":null,"list":["y"],"nested":{"a":1,"b":3},"sandbox_mode":"read-only"}` {
		t.Fatalf("merged = %s", b)
	}
	if base["nested"].(map[string]any)["b"] != 2.0 {
		t.Fatal("base mutated")
	}
}

func TestCompareWithLatestRelease(t *testing.T) {
	cases := []struct{ installed, latest, want string }{
		{"2.1.334 (Claude Code)", "2.1.340", "available"},
		{"codex-cli 0.172.0", "0.172.0", "current"},
		{"0.200.0-alpha.1", "0.200.0", "available"},
		{"1.0.0", "0.9.9", "current"},
		{"garbage", "1.0.0", "unknown"},
	}
	for _, c := range cases {
		if got := compareWithLatestRelease(c.installed, c.latest).Status; got != c.want {
			t.Fatalf("%s vs %s = %s, want %s", c.installed, c.latest, got, c.want)
		}
	}
	if homebrewCask("/opt/homebrew/Caskroom/codex/0.1/codex") != "codex" {
		t.Fatal("cask not detected")
	}
}

func TestVersionArgsKeepsPackageSpec(t *testing.T) {
	pp := &profileProvider{launch: LaunchOverride{Command: []string{"npx", "-y", "@google/gemini-cli@0.65.0", "--acp"}}}
	if got := strings.Join(versionArgs(pp), " "); got != "-y @google/gemini-cli@0.65.0 --version" {
		t.Fatalf("npx args = %q", got)
	}
	pp = &profileProvider{launch: LaunchOverride{Command: []string{"uvx", "--from", "fast-agent-acp==0.10.47", "fast-agent-acp", "-x"}}}
	if got := strings.Join(versionArgs(pp), " "); got != "--from fast-agent-acp==0.10.47 fast-agent-acp --version" {
		t.Fatalf("uvx args = %q", got)
	}
}

func TestACPCatalogEntries(t *testing.T) {
	entries := ACPCatalog()
	if len(entries) < 30 {
		t.Fatalf("catalog has %d entries", len(entries))
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if seen[e.ID] || !ValidProviderID(e.ID) || (len(e.Command) == 0) != (e.Extends != "") {
			t.Fatalf("bad entry %+v", e)
		}
		seen[e.ID] = true
	}
	gemini, ok := FindACPCatalogEntry("gemini")
	if !ok || gemini.Command[len(gemini.Command)-1] != "--acp" {
		t.Fatalf("gemini preset = %+v", gemini)
	}
	if goose, _ := FindACPCatalogEntry("goose"); goose.Plugin != "goose-provider" {
		t.Fatalf("goose preset should enable its plugin: %+v", goose)
	}
}

func TestDiagnosticRunsACPProbe(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	bin := writeHelperWrapper(t, "acp-rich")
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"rich": {Extends: "acp", Label: "Rich", Command: []string{bin, "--acp"}, Env: map[string]string{"RICH_TOKEN": "secret-value"}},
	}})
	defer r.Close()
	diag, err := r.Diagnostic(context.Background(), "rich")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diag.Text, "Catalog probe: ok") || !strings.Contains(diag.Text, "2 models · 4 modes · 1 commands") {
		t.Fatalf("diagnostic = %s", diag.Text)
	}
	if strings.Contains(diag.Text, "secret-value") || !strings.Contains(diag.Text, "Environment: RICH_TOKEN") {
		t.Fatalf("diagnostic must list env names only: %s", diag.Text)
	}
}

func TestSnapshotsSayWhichProvidersSteer(t *testing.T) {
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"mine": {Extends: "codex", Label: "My Codex"}}})
	defer r.Close()
	got := make(map[string]bool)
	for _, s := range r.Snapshots(context.Background()) {
		got[s.Provider] = s.Steers
	}
	for id, want := range map[string]bool{"codex": true, "mine": true, protocol.KajiAgentProviderID: true, "claude": false, "gemini": false, "demo": false} {
		if steers, ok := got[id]; !ok || steers != want {
			t.Errorf("%s: steers %v (listed %v), want %v", id, steers, ok, want)
		}
	}
}

func TestSnapshotSaysWhatItsModelListIsWorth(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	command := []string{writeHelperWrapper(t, "acp-rich"), "--acp"}
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"rich":    {Extends: "acp", Label: "Rich", Command: command},
		"curated": {Extends: "acp", Label: "Curated", Command: command, Models: []protocol.ProviderProfileModel{{ID: "m2"}}},
	}})
	defer r.Close()
	snapshot := func(id string) protocol.ProviderSnapshotEntry {
		t.Helper()
		p, ok := r.Get(id)
		if !ok {
			t.Fatalf("no provider %s", id)
		}
		return p.Snapshot(t.Context())
	}
	if s := snapshot("rich"); !s.CatalogPending || s.ModelsComplete {
		t.Fatalf("before discovery: pending %v, complete %v", s.CatalogPending, s.ModelsComplete)
	}
	for id, complete := range map[string]bool{"rich": true, "curated": false} {
		s, err := r.Refresh(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if s.CatalogPending || s.ModelsComplete != complete || !s.ProjectCatalog {
			t.Fatalf("%s after discovery: pending %v, complete %v, project catalog %v", id, s.CatalogPending, s.ModelsComplete, s.ProjectCatalog)
		}
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "rich-project"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := r.RefreshIn(t.Context(), "rich", project); err != nil || !s.ModelsComplete || s.ProjectCatalog || len(s.Models) != 3 || !hasMode(s.Modes, "ship") {
		t.Fatalf("in the project: %+v, %v", s, err)
	}
	if s := snapshot("rich"); !s.ProjectCatalog || len(s.Models) != 2 || hasMode(s.Modes, "ship") {
		t.Fatalf("one project changed what others see: %+v", s)
	}
	if s := snapshot("demo"); s.CatalogPending || !s.ModelsComplete || s.ProjectCatalog {
		t.Fatalf("demo: pending %v, complete %v, project catalog %v", s.CatalogPending, s.ModelsComplete, s.ProjectCatalog)
	}
	if s := snapshot("claude"); s.ModelsComplete {
		t.Fatal("Claude Code runs models by their full name, listed or not")
	}
}
