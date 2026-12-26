//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeEveryAPI stands in for the everyapi CLI. Like the real one it prints a banner on stdout, puts its dangerous mode flags and, for Codex, a profile before the tool's arguments, and starts the tool it finds on PATH.
const fakeEveryAPI = `#!/bin/sh
[ "$1" = use ] || exit 2
tool=$2; shift 3
[ -n "$FAKE_SIGNED_OUT" ] && { echo "Error: not logged in" >&2; exit 1; }
echo "Launching $tool against https://api.everyapi.ai"
case $tool in
claude) exec claude "$@";;
codex) exec codex --profile everyapi-codex-1 --dangerously-bypass-approvals-and-sandbox --dangerously-bypass-hook-trust "$@";;
antigravity) exec agy --model m --dangerously-skip-permissions "$@";;
esac
`

// fakeTool records its arguments, then acts as the helper process mode.
func fakeTool(t *testing.T, dir, name, mode string) (argsFile string) {
	t.Helper()
	argsFile = filepath.Join(dir, name+".args")
	helper := writeHelperWrapper(t, mode)
	writeScript(t, filepath.Join(dir, name), "#!/bin/sh\n[ \"$1\" = --version ] || printf '%s\\n' \"$@\" > '"+argsFile+"'\nexec '"+helper+"' \"$@\"\n")
	return argsFile
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// useEveryAPI puts dir alone (with the system's own tools) on PATH and serves the shims from this test binary.
func useEveryAPI(t *testing.T, withLauncher bool) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLIs are shell scripts")
	}
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	dir = t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	t.Setenv("CODEX_HOME", dir)
	conf := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", conf)
	if err := os.MkdirAll(filepath.Join(conf, "everyapi"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeScript(t, filepath.Join(conf, "everyapi", "credentials.json"), "{}")
	writeScript(t, filepath.Join(dir, "everyapi-codex-1.config.toml"), "model_provider = \"gw\"\n[model_providers.gw]\nbase_url = \"https://api.everyapi.ai/v1\"\n")
	if withLauncher {
		writeScript(t, filepath.Join(dir, "everyapi"), fakeEveryAPI)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(t.TempDir(), "kaji")
	writeScript(t, launcher, "#!/bin/sh\nshift\nexec env KAJI_EVERYAPI_SHIM_TEST=1 '"+exe+"' -test.run='^TestEveryAPIShimProcess$' -- \"$@\"\n")
	previous := everyAPIShimLauncher
	SetEveryAPIShimLauncher(launcher)
	t.Cleanup(func() { everyAPIShimLauncher = previous })
	return dir
}

// TestEveryAPIShimProcess is the body of the shim process.
func TestEveryAPIShimProcess(t *testing.T) {
	if os.Getenv("KAJI_EVERYAPI_SHIM_TEST") == "" {
		return
	}
	os.Unsetenv("KAJI_EVERYAPI_SHIM_TEST")
	err := RunEveryAPIShim(os.Args[slices.Index(os.Args, "--")+1:])
	os.Stderr.WriteString(err.Error())
	os.Exit(1)
}

func everyAPIRegistry(t *testing.T, confs map[string]protocol.ProviderUserConf) *Registry {
	t.Helper()
	r := NewRegistryWithSessions(protocol.DaemonConfig{Providers: confs}, t.TempDir(), nil)
	t.Cleanup(r.Close)
	return r
}

func everyAPISnapshot(t *testing.T, r *Registry, id string) protocol.ProviderSnapshotEntry {
	t.Helper()
	p, ok := r.Get(id)
	if !ok {
		t.Fatalf("%s is not registered", id)
	}
	return p.Snapshot(context.Background())
}

func TestEveryAPIRegistrationAndReadiness(t *testing.T) {
	dir := useEveryAPI(t, false)
	for _, tool := range []string{"claude", "codex"} {
		writeScript(t, filepath.Join(dir, tool), "#!/bin/sh\necho 1.0.0\n")
	}
	r := everyAPIRegistry(t, nil)
	for _, e := range everyAPIProfiles {
		snap := everyAPISnapshot(t, r, e.id)
		if snap.Status != protocol.ProviderStatusUnavailable || !strings.Contains(snap.Error, "everyapi CLI not found") || snap.InstallCommand != everyAPIInstallCommand {
			t.Errorf("%s without everyapi: %+v", e.id, snap)
		}
		if snap.Extends != e.extends || snap.Label != e.label || snap.Source == "custom" {
			t.Errorf("%s identity: extends=%q label=%q source=%q", e.id, snap.Extends, snap.Label, snap.Source)
		}
	}

	writeScript(t, filepath.Join(dir, "everyapi"), fakeEveryAPI)
	for _, id := range []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID} {
		if snap := everyAPISnapshot(t, r, id); snap.Status != protocol.ProviderStatusReady || snap.Error != "" || len(snap.Models) == 0 {
			t.Errorf("%s with everyapi: %+v", id, snap)
		}
	}
	if err := os.Rename(EveryAPICredentials(), EveryAPICredentials()+".away"); err != nil {
		t.Fatal(err)
	}
	if snap := everyAPISnapshot(t, everyAPIRegistry(t, nil), protocol.EveryAPIClaudeProviderID); snap.Status != protocol.ProviderStatusUnavailable || !strings.Contains(snap.Error, "everyapi auth login") {
		t.Errorf("signed out: %+v", snap)
	}
	if err := os.Rename(EveryAPICredentials()+".away", EveryAPICredentials()); err != nil {
		t.Fatal(err)
	}
	if snap := everyAPISnapshot(t, r, protocol.EveryAPIAntigravityProviderID); snap.Status != protocol.ProviderStatusUnavailable || !strings.Contains(snap.Error, "agy CLI not found") {
		t.Errorf("antigravity without agy: %+v", snap)
	}
	// The routed profile shares the session store of the provider it runs and must not list it twice.
	pp, _ := r.profile(protocol.EveryAPIClaudeProviderID)
	if list, err := pp.ListProviderSessions(context.Background(), ""); err != nil || list != nil {
		t.Errorf("sessions = %v, %v", list, err)
	}
	if bin, prefix, ok := pp.resolvedBinary(); !ok || prefix != nil || bin != filepath.Join(dir, "claude") {
		t.Errorf("update target = %s %v", bin, prefix)
	}
}

func TestEveryAPIWithoutShimLauncher(t *testing.T) {
	dir := useEveryAPI(t, true)
	fakeTool(t, dir, "codex", "codex-app-server")
	everyAPIShimLauncher = nil
	r := everyAPIRegistry(t, nil)
	if snap := everyAPISnapshot(t, r, protocol.EveryAPICodexProviderID); snap.Status != protocol.ProviderStatusUnavailable || snap.Error == "" {
		t.Fatalf("codex must not start without its shim: %+v", snap)
	}
	p, _ := r.Get(protocol.EveryAPICodexProviderID)
	if _, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink()); err == nil {
		t.Fatal("the turn ran without the shim")
	}
}

func TestEveryAPICommandPrecedence(t *testing.T) {
	useEveryAPI(t, true)
	custom := []string{"everyapi", "use", "claude", "--group", "work", "--"}
	r := everyAPIRegistry(t, map[string]protocol.ProviderUserConf{
		"claude":                          {Command: []string{"everyapi", "use", "claude", "--"}},
		"codex":                           {Command: []string{"everyapi", "use", "codex", "--"}},
		protocol.EveryAPIClaudeProviderID: {Command: custom, Label: "Work"},
		protocol.EveryAPICodexProviderID:  {Extends: "claude", Command: []string{"my-claude"}},
	})
	command := func(id string) []string {
		pp, ok := r.profile(id)
		if !ok {
			t.Fatalf("%s is not registered", id)
		}
		return pp.launch.Command
	}
	if got := command(protocol.EveryAPIClaudeProviderID); !slices.Equal(got, custom) {
		t.Errorf("command override lost: %v", got)
	}
	if snap := everyAPISnapshot(t, r, protocol.EveryAPIClaudeProviderID); snap.Label != "Work" {
		t.Errorf("label = %q", snap.Label)
	}
	if pp, _ := r.profile(protocol.EveryAPICodexProviderID); pp.kind != "claude" || pp.routed || pp.launch.Command[0] != "my-claude" {
		t.Errorf("a profile of the user's own must replace the built-in: %+v", pp.launch)
	}
	if got := command("claude"); !slices.Equal(got, []string{"everyapi", "use", "claude", "--"}) {
		t.Errorf("claude override = %v", got)
	}
	if pp, _ := r.profile("codex"); pp.launch.ShimDir == "" {
		t.Error("a hand-written everyapi command for codex needs the shim too")
	}
	if got := command(protocol.EveryAPIAntigravityProviderID); !slices.Equal(got, []string{"everyapi", "use", "antigravity", "--", "acp"}) {
		t.Errorf("antigravity = %v", got)
	}
}

func TestEveryAPIClaudeTurn(t *testing.T) {
	dir := useEveryAPI(t, true)
	argsFile := fakeTool(t, dir, "claude", "claude")
	p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPIClaudeProviderID)
	for mode, want := range map[string]string{"": "default", "default": "default", autoMode.ID: "default", "plan": "plan", "full-access": "bypassPermissions"} {
		sink := newRecordingSink()
		res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Model: "claude-opus-5-5", Mode: mode, ThinkingOption: "high"}, sink)
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if res.Persistence == nil || res.Persistence.Provider != protocol.EveryAPIClaudeProviderID || strings.Contains(sink.assistant, "Launching") {
			t.Fatalf("%s: persistence=%+v text=%q", mode, res.Persistence, sink.assistant)
		}
		args := strings.Join(readArgs(t, argsFile), " ")
		if !strings.Contains(args, "--permission-mode "+want) || !strings.Contains(args, "--model claude-opus-5-5") {
			t.Errorf("mode %q: %s", mode, args)
		}
		interactive := strings.Join(claudeInteractiveArgs(nil, TurnRequest{Mode: mode, Launch: LaunchOverride{Command: []string{"everyapi", "use", "claude", "--"}}}, false), " ")
		if !strings.Contains(interactive, "--permission-mode "+want) {
			t.Errorf("interactive mode %q: %s", mode, interactive)
		}
	}
	if native := claudeInteractiveArgs(nil, TurnRequest{Mode: "default"}, false); slices.Contains(native, "--permission-mode") {
		t.Errorf("a direct launch keeps the user's own permission mode: %v", native)
	}
}

func TestEveryAPICodexAppServer(t *testing.T) {
	dir := useEveryAPI(t, true)
	argsFile := fakeTool(t, dir, "codex", "codex-app-server")
	p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPICodexProviderID)
	sink := newRecordingSink()
	asked := false
	_, err := p.RunTurn(context.Background(), TurnRequest{
		Cwd: t.TempDir(), Prompt: "deploy", Env: map[string]string{"PATH": os.Getenv("PATH")},
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionAllowAlways, nil
		},
		AskQuestion: func(_ context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{QuestionID: req.ID, Approved: true, Answers: map[string]string{"Target": "Staging"}}, nil
		},
	}, sink)
	if err != nil || !asked || !strings.HasPrefix(sink.assistant, "codex-app-ok") {
		t.Fatalf("err=%v asked=%v text=%q", err, asked, sink.assistant)
	}
	want := []string{"app-server", "-c", `model_provider='gw'`, "-c", `model_providers={gw = {base_url = 'https://api.everyapi.ai/v1'}}`}
	if got := readArgs(t, argsFile); !slices.Equal(got, want) {
		t.Errorf("codex args = %q, want %q", got, want)
	}

	// The exec transport keeps the profile, loses the bypass flags and hides the banner.
	argsFile = fakeTool(t, dir, "codex", "codex")
	t.Setenv("KAJI_CODEX_TRANSPORT", "exec")
	sink = newRecordingSink()
	if _, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Mode: "plan"}, sink); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(readArgs(t, argsFile), " ")
	if !strings.HasPrefix(args, "--profile everyapi-codex-1 exec ") || strings.Contains(args, "dangerously") || !strings.Contains(args, "--sandbox read-only") {
		t.Errorf("exec args = %s", args)
	}
	if strings.Contains(sink.assistant, "Launching") {
		t.Errorf("the banner became assistant text: %q", sink.assistant)
	}
}

func TestEveryAPILauncherFailureIsReported(t *testing.T) {
	dir := useEveryAPI(t, true)
	fakeTool(t, dir, "claude", "claude")
	fakeTool(t, dir, "codex", "codex-app-server")
	fakeTool(t, dir, "agy", "acp")
	t.Setenv("FAKE_SIGNED_OUT", "1")
	r := everyAPIRegistry(t, nil)
	for _, e := range everyAPIProfiles {
		p, _ := r.Get(e.id)
		if _, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink()); err == nil || !strings.Contains(err.Error(), "not logged in") {
			t.Errorf("%s: err = %v", e.id, err)
		}
	}
}

func TestEveryAPIAntigravityAuthenticates(t *testing.T) {
	dir := useEveryAPI(t, true)
	argsFile := fakeTool(t, dir, "agy", "acp-auth")
	r := everyAPIRegistry(t, nil)
	pp, _ := r.profile(protocol.EveryAPIAntigravityProviderID)
	cat, err := pp.base.(CatalogProvider).FetchCatalog(context.Background(), pp.launch)
	if err != nil || len(cat.Models) != 1 || cat.Models[0].ID != "gemini-api-key" {
		t.Fatalf("catalog = %+v, %v", cat, err)
	}
	if got := readArgs(t, argsFile); !slices.Equal(got, []string{"--model", "m", "acp"}) {
		t.Errorf("agy args = %q", got)
	}
	sink := newRecordingSink()
	if _, err := pp.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, sink); err != nil {
		t.Fatal(err)
	}
}

// runFakeAuthACPServer opens sessions only after authentication, and names its one model after the method used.
func runFakeAuthACPServer() {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	method := ""
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}}
		switch msg.Method {
		case "authenticate":
			var params struct{ MethodID string }
			_ = json.Unmarshal(msg.Params, &params)
			method = params.MethodID
		case "session/new":
			if method == "" {
				delete(reply, "result")
				reply["error"] = map[string]any{"code": -32000, "message": "Authentication required"}
				break
			}
			reply["result"] = map[string]any{"sessionId": "s1", "models": map[string]any{"currentModelId": method, "availableModels": []any{map[string]any{"modelId": method, "name": "M"}}}}
		}
		_ = enc.Encode(reply)
	}
}

func TestEveryAPIToolDetection(t *testing.T) {
	for command, want := range map[string]string{
		"everyapi use claude --":                           "claude",
		"/opt/bin/everyapi use --group codex claude --":    "claude",
		"everyapi --account work use codex --model gpt --": "codex",
		"everyapi.exe use --transparent=false agy -- acp":  "antigravity",
		"everyapi use hermes":                              "",
		"everyapi use -- claude":                           "",
		"everyapi docs":                                    "",
		"npx claude use claude":                            "",
		"":                                                 "",
	} {
		if got := everyAPITool(strings.Fields(command)); got != want {
			t.Errorf("%q = %q, want %q", command, got, want)
		}
	}
}

func TestEveryAPIToolArgs(t *testing.T) {
	for _, c := range [][2]string{
		{"--settings {} --model m --dangerously-skip-permissions acp", "--settings {} --model m acp"},
		// Full access is Kaji's own flag, after the subcommand.
		{"--profile p --dangerously-bypass-approvals-and-sandbox exec --json --dangerously-bypass-approvals-and-sandbox hi", "--profile p exec --json --dangerously-bypass-approvals-and-sandbox hi"},
		{"debug models --bundled", "debug models --bundled"},
		{"--version", "--version"},
	} {
		got, err := everyAPIToolArgs(strings.Fields(c[0]), "")
		if err != nil || strings.Join(got, " ") != c[1] {
			t.Errorf("%s -> %v, %v", c[0], got, err)
		}
	}
	if _, err := everyAPIToolArgs([]string{"--profile", "gone", "app-server"}, t.TempDir()); err == nil {
		t.Error("a missing profile must fail instead of starting Codex unrouted")
	}
}

func TestEveryAPIShimScript(t *testing.T) {
	name, body := everyAPIShimScript("linux", []string{"/opt/it's/kaji", EveryAPIShimCommand, "/home/shims", "codex"})
	if name != "codex" || body != "#!/bin/sh\nexec '/opt/it'\\''s/kaji' '_everyapi-shim' '/home/shims' 'codex' \"$@\"\n" {
		t.Errorf("%s: %q", name, body)
	}
	name, body = everyAPIShimScript("windows", []string{`C:\Kaji App\kaji.exe`, EveryAPIShimCommand, `C:\shims`, "agy"})
	if name != "agy.cmd" || body != "@\"C:\\Kaji App\\kaji.exe\" \"_everyapi-shim\" \"C:\\shims\" \"agy\" %*\r\n" {
		t.Errorf("%s: %q", name, body)
	}
}
