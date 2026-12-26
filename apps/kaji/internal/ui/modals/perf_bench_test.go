package modals

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func TestPaletteFilterMatchesBaseFilterCommands(t *testing.T) {
	items := []base.CommandItem{
		{ID: "1", Label: "Auth", Keywords: []string{"login", "session"}},
		{ID: "2", Label: "Auth Fix", Keywords: []string{"bug", "oauth"}},
		{ID: "3", Label: "Feature Auth Workspace", Keywords: []string{"feat/auth-fix"}},
		{ID: "4", Label: "Session Manager", Keywords: []string{"auth", "token", "fix"}},
		{ID: "5", Label: "Über Auth Café", Keywords: []string{"Straße", "日本語"}},
		{ID: "6", Label: "a b c d e f g h i j k l", Keywords: []string{"long"}},
		{ID: "7", Label: "Archive Workspace", Keywords: []string{"old", "cleanup"}},
	}
	pf := &paletteFilter{}
	queries := []string{
		"",
		"   ",
		"a",
		"au",
		"aut",
		"auth",
		"auth ",
		"auth  ",
		"auth f",
		"auth fi",
		"auth fix",
		"auth fix ",
		"auth fi",
		"auth f",
		"auth",
		"AUTH FIX",
		"fix",
		"FIX AUTH",
		"über",
		"café",
		"straße",
		"日本語",
		"a b c d e f g h i j k l",
		"nonexistent",
		"nonexistent extra",
		"session",
		"session ",
		"session token",
	}
	idsOf := func(list []base.CommandItem) []string {
		out := make([]string, len(list))
		for i, it := range list {
			out[i] = it.ID
		}
		return out
	}
	for _, q := range queries {
		got := idsOf(pf.Filter(items, q))
		want := idsOf(base.FilterCommands(items, q))
		if !slices.Equal(got, want) {
			t.Fatalf("query %q: got %v, want %v", q, got, want)
		}
	}
	// Replace items slice and verify rebuild works cleanly.
	items2 := []base.CommandItem{
		{ID: "x1", Label: "Deploy Auth", Keywords: []string{"prod"}},
		{ID: "x2", Label: "Auth", Keywords: []string{}},
	}
	if got, want := idsOf(pf.Filter(items2, "auth")), idsOf(base.FilterCommands(items2, "auth")); !slices.Equal(got, want) {
		t.Fatalf("after slice swap: got %v, want %v", got, want)
	}
	// Exercise single-char, punctuation, digit, and non-ASCII char masks.
	for _, q := range []string{"x", "z", "d", "4", "/", "-", "ü", "日", "auth!", "deploy prod"} {
		got := idsOf(pf.Filter(items, q))
		want := idsOf(base.FilterCommands(items, q))
		if !slices.Equal(got, want) {
			t.Fatalf("mask query %q: got %v, want %v", q, got, want)
		}
	}
}

func TestPaneIconAndLabelParity(t *testing.T) {
	var cx *core.Scope
	nsgotest.Start(t, func(sc *core.Scope) core.Node {
		cx = sc
		return core.Group{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	allPanes := append(slices.Clone(shellkit.WorkspacePanes),
		state.PaneRepository, state.PaneDeploy, state.PaneCanvas, state.PaneSideChat, state.PaneSessionChat, state.PaneKind("unknown"))
	for _, k := range allPanes {
		iconFn, labelFn := shellkit.PaneMeta(cx, k)
		gotIcon, gotLabel := shellkit.PaneIconAndLabel(cx, k)
		if gotLabel != labelFn() || gotIcon != iconFn() {
			t.Errorf("PaneIconAndLabel(%q) mismatch: got (%v, %q), want (%v, %q)", k, gotIcon, gotLabel, iconFn(), labelFn())
		}
	}
}

func TestFoldHelpersMatchToLower(t *testing.T) {
	cases := []struct{ s, sub string }{
		{"Claude Sonnet 4", "sonnet"},
		{"Claude Sonnet 4", "sonnet 4"},
		{"Claude Sonnet 4", "claude"},
		{"Claude Sonnet 4", "claude sonnet 4"},
		{"Claude Sonnet 4", "gpt"},
		{"Provider 12 Model Sonnet 12", "sonnet 12"},
		{"Provider 12 Model Sonnet 13", "sonnet 12"},
		{"@[`{", "a"},
		{"@[`{", "z"},
		{"1234567890-abc/DEF_xyz", "abc/def"},
		{"Kelvin", "k"},
		{"Über Café", "café"},
		{"日本語テスト", "テスト"},
		{"", ""},
		{"abc", ""},
		{"", "a"},
	}
	for _, tc := range cases {
		low := strings.ToLower(tc.s)
		if got, want := formdata.ContainsFoldLower(tc.s, tc.sub), strings.Contains(low, tc.sub); got != want {
			t.Errorf("containsFoldLower(%q, %q) = %v, want %v", tc.s, tc.sub, got, want)
		}
		if formdata.IsASCII(tc.sub) {
			if got, want := containsFoldASCII(tc.s, tc.sub), strings.Contains(low, tc.sub); got != want {
				t.Errorf("containsFoldASCII(%q, %q) = %v, want %v", tc.s, tc.sub, got, want)
			}
		}
		if got, want := formdata.HasPrefixFoldLower(tc.s, tc.sub), strings.HasPrefix(low, tc.sub); got != want {
			t.Errorf("hasPrefixFoldLower(%q, %q) = %v, want %v", tc.s, tc.sub, got, want)
		}
		if got, want := formdata.EqualFoldLower(tc.s, tc.sub), low == tc.sub; got != want {
			t.Errorf("equalFoldLower(%q, %q) = %v, want %v", tc.s, tc.sub, got, want)
		}
	}
	// Verify SWAR isASCII across all 8-byte alignment offsets.
	for n := 0; n <= 24; n++ {
		pure := strings.Repeat("a", n)
		if !formdata.IsASCII(pure) {
			t.Fatalf("isASCII(%q) = false, want true", pure)
		}
		for pos := 0; pos < n; pos++ {
			b := []byte(pure)
			b[pos] = 0x80
			if formdata.IsASCII(string(b)) {
				t.Fatalf("isASCII with non-ASCII at %d/%d = true, want false", pos, n)
			}
		}
	}
	// Verify toLowerFast parity.
	for _, s := range []string{"", "abc 123", "Abc", "ABC", "über", "auth fix"} {
		if got, want := formdata.ToLowerFast(s), strings.ToLower(s); got != want {
			t.Errorf("toLowerFast(%q) = %q, want %q", s, got, want)
		}
	}
}

func benchPaletteSetup(b *testing.B, nActiveWS, nArchivedWS, nAgents int) (*nsgotest.App, *state.AppState, *core.Scope) {
	b.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	_ = l.Close()

	var app *state.AppState
	var scope *core.Scope
	ui := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		scope = cx
		return core.Group{}
	}, nsgotest.Idiom(core.IdiomDesktop))

	now := time.Now()
	providers := []protocol.ProviderSnapshotEntry{
		{Provider: "claude", Label: "Claude", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "gemini", Label: "Gemini", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "opencode", Label: "OpenCode", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "custom-claude", Label: "Custom Claude", Extends: "claude", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "custom-codex", Label: "Custom Codex", Extends: "codex", Enabled: true, Status: protocol.ProviderStatusReady},
	}
	labels := make([]protocol.WorkspaceLabel, 20)
	for i := range labels {
		name := fmt.Sprintf("Label-%d", i)
		if i == 0 {
			name = "Bug"
		} else if i == 1 {
			name = "Urgent"
		}
		labels[i] = protocol.WorkspaceLabel{ID: fmt.Sprintf("lbl-%d", i), Name: name}
	}
	projects := make([]protocol.Project, 10)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("proj-%d", i), Name: fmt.Sprintf("Project-%d", i)}
	}
	workspaces := make([]protocol.Workspace, 0, nActiveWS+nArchivedWS)
	for i := range nActiveWS {
		lids := []string{labels[i%len(labels)].ID}
		if i%5 == 0 {
			lids = append(lids, "lbl-0", "lbl-1")
		}
		workspaces = append(workspaces, protocol.Workspace{
			ID:        fmt.Sprintf("ws-%d", i),
			ProjectID: projects[i%len(projects)].ID,
			Title:     fmt.Sprintf("Feature workspace auth fix %d", i),
			Branch:    fmt.Sprintf("feat/auth-fix-%d", i),
			LabelIDs:  lids,
		})
	}
	for i := range nArchivedWS {
		workspaces = append(workspaces, protocol.Workspace{
			ID:        fmt.Sprintf("ws-arch-%d", i),
			ProjectID: projects[i%len(projects)].ID,
			Title:     fmt.Sprintf("Archived workspace legacy %d", i),
			Branch:    fmt.Sprintf("old/legacy-%d", i),
			Archived:  true,
		})
	}
	sessions := make([]protocol.SessionSnapshot, nAgents)
	for i := range nAgents {
		wsID := workspaces[i%len(workspaces)].ID
		prov := providers[i%len(providers)].Provider
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("session-%d", i),
			WorkspaceID: wsID,
			Title:       fmt.Sprintf("Investigate auth regression %d", i),
			Provider:    prov,
			Status:      protocol.SessionStatusIdle,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Minute),
		}
	}

	ui.Post(func() {
		app.Providers.Set(providers)
		app.Labels.Set(labels)
		app.Projects.Set(projects)
		app.Workspaces.Set(workspaces)
		app.Sessions.Set(sessions)
		app.SelectedWorkspaceID.Set("ws-0")
		app.ActiveNav.Set(state.NavWorkspace)
		app.SelectedSessionID.Set("session-0")
		app.ComposerDraft.Set("draft prompt")
	})
	ui.Settle()
	return ui, app, scope
}

func BenchmarkCommandCenterWorkspaceItems600(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		sink = core.Untracked(cx, func() []base.CommandItem {
			return workspaceItems(cx, app)
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkCommandCenterSessionItems600(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		sink = core.Untracked(cx, func() []base.CommandItem {
			return sessionItems(cx, app)
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkCommandCenterActionItems(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		sink = core.Untracked(cx, func() []base.CommandItem {
			return actionItems(cx, app)
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkCommandCenterComposerItems(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		sink = core.Untracked(cx, func() []base.CommandItem {
			return composerCommandItems(cx, app)
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkCommandCenterFilteredWorkspaces(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	q := parsePaletteQuery("label:bug label:urgent auth")
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		sink = core.Untracked(cx, func() []base.CommandItem {
			return filteredWorkspaceItems(cx, app, q)
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkPaletteFilterBase1200(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	items := core.Untracked(cx, func() []base.CommandItem { return commandItems(cx, app, nil) })
	queries := []string{"a", "au", "aut", "auth", "auth ", "auth f", "auth fi", "auth fix"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		for _, q := range queries {
			sink = base.FilterCommands(items, q)
		}
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkPaletteFilterCached1200(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	items := core.Untracked(cx, func() []base.CommandItem { return commandItems(cx, app, nil) })
	queries := []string{"a", "au", "aut", "auth", "auth ", "auth f", "auth fi", "auth fix"}
	pf := &paletteFilter{}
	// Warm index as when palette is already open.
	_ = pf.Filter(items, "a")
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		for _, q := range queries {
			sink = pf.Filter(items, q)
		}
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkCommandCenterAllItems1200(b *testing.B) {
	_, app, cx := benchPaletteSetup(b, 400, 200, 600)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []base.CommandItem
	for range b.N {
		sink = core.Untracked(cx, func() []base.CommandItem {
			return commandItems(cx, app, nil)
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkCommandCenterKeystrokes1200(b *testing.B) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	_ = l.Close()

	var app *state.AppState
	ui := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		return commandCenter(cx, app, func(string) bool { return true })
	}, nsgotest.Idiom(core.IdiomDesktop))

	now := time.Now()
	workspaces := make([]protocol.Workspace, 0, 600)
	for i := range 400 {
		workspaces = append(workspaces, protocol.Workspace{
			ID:     fmt.Sprintf("ws-%d", i),
			Title:  fmt.Sprintf("Feature workspace auth fix %d", i),
			Branch: fmt.Sprintf("feat/auth-fix-%d", i),
		})
	}
	for i := range 200 {
		workspaces = append(workspaces, protocol.Workspace{
			ID:       fmt.Sprintf("ws-arch-%d", i),
			Title:    fmt.Sprintf("Archived workspace legacy %d", i),
			Branch:   fmt.Sprintf("old/legacy-%d", i),
			Archived: true,
		})
	}
	sessions := make([]protocol.SessionSnapshot, 600)
	for i := range 600 {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("session-%d", i),
			WorkspaceID: workspaces[i%len(workspaces)].ID,
			Title:       fmt.Sprintf("Investigate auth regression %d", i),
			Provider:    "claude",
			Status:      protocol.SessionStatusIdle,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Minute),
		}
	}
	ui.Post(func() {
		app.Workspaces.Set(workspaces)
		app.Sessions.Set(sessions)
		app.SelectedWorkspaceID.Set("ws-0")
		app.ActiveNav.Set(state.NavWorkspace)
		app.SelectedSessionID.Set("session-0")
		app.CommandOpen.Set(true)
	})
	ui.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ui.Type("id:command-center-palette >> role:textbox", "auth fix")
		ui.Clear("id:command-center-palette >> role:textbox")
	}
}

func BenchmarkModelBrowserEntries500(b *testing.B) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	_ = l.Close()
	var app2 *state.AppState
	var cx2 *core.Scope
	ui := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		app2 = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		cx2 = cx
		return core.Group{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	provs := make([]protocol.ProviderSnapshotEntry, 20)
	for i := range provs {
		models := make([]protocol.AgentModelDefinition, 25)
		for j := range models {
			models[j] = protocol.AgentModelDefinition{
				ID:    fmt.Sprintf("model-%d-%d", i, j),
				Label: fmt.Sprintf("Provider %d Model Sonnet %d", i, j),
			}
		}
		provs[i] = protocol.ProviderSnapshotEntry{
			Provider: fmt.Sprintf("prov-%d", i),
			Label:    fmt.Sprintf("Provider %d", i),
			Enabled:  true,
			Models:   models,
		}
	}
	ui.Post(func() { app2.Providers.Set(provs) })
	ui.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	var sink []formdata.ModelBrowserEntry
	for range b.N {
		sink = core.Untracked(cx2, func() []formdata.ModelBrowserEntry {
			return formdata.ModelBrowserEntries(app2, "sonnet 12")
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkImportableSessions1000(b *testing.B) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	_ = l.Close()
	var app *state.AppState
	var cx *core.Scope
	ui := nsgotest.Start(b, func(sc *core.Scope) core.Node {
		app = state.NewAppState(sc, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		cx = sc
		return core.Group{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	sessions := make([]protocol.ProviderSessionSummary, 1000)
	for i := range sessions {
		sessions[i] = protocol.ProviderSessionSummary{
			Provider:          "claude",
			ProviderSessionID: "sess-" + strconv.Itoa(i),
			Title:             fmt.Sprintf("Refactor authentication middleware %d", i),
			Cwd:               fmt.Sprintf("/Users/dev/workspace/project-%d", i%20),
		}
	}
	ui.Post(func() { app.ProviderSessions.Set(sessions) })
	ui.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	var sink []protocol.ProviderSessionSummary
	for range b.N {
		sink = core.Untracked(cx, func() []protocol.ProviderSessionSummary {
			return importableSessions(app, "auth")
		})
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkChatSearchSuggestions(b *testing.B) {
	providers := []string{"claude", "codex", "gemini", "opencode", "pi"}
	labels := make([]string, 200)
	for i := range labels {
		labels[i] = fmt.Sprintf("team-label-%d", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []formdata.ChatSearchSuggestion
	for range b.N {
		sink = formdata.ChatSearchSuggestions("fix bug label:team-label-1", providers, labels)
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkHighlightedLine(b *testing.B) {
	_, _, cx := benchPaletteSetup(b, 1, 0, 1)
	m := protocol.FileContentMatch{
		Path:   "apps/kaji/internal/ui/modals/command_center.go",
		Line:   42,
		Text:   "    func commandCenter(cx *core.Scope, app *state.AppState, run func(id string) bool) core.Node {",
		Ranges: [][2]int{{9, 22}, {43, 51}, {66, 72}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []core.Span
	for range b.N {
		sink = formdata.HighlightedLine(cx, m)
	}
	if len(sink) == 0 {
		b.Fatal("unexpected empty")
	}
}

// BenchmarkAddSSHHostPicker200 measures reactive updates of the SSH alias picker with 200 ~/.ssh/config hosts as the target field changes.
func BenchmarkAddSSHHostPicker200(b *testing.B) {
	hosts := make([]sshtunnel.ConfigHost, 200)
	for i := range hosts {
		hosts[i] = sshtunnel.ConfigHost{
			Alias:    fmt.Sprintf("dev-box-%03d", i),
			HostName: fmt.Sprintf("10.0.%d.%d", i/50, i%50+1),
			User:     "ops",
			Port:     2222,
		}
	}
	var target *core.Signal[string]
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.SSHSetup.ConfigHosts.Set(sshtunnel.ConfigHosts{Hosts: hosts})
		target = core.NewSignal(cx, "")
		sshPort := core.NewSignal(cx, "")
		return sshAliasPicker(cx, s, target, sshPort)
	}, nsgotest.Size(520, 480), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		v := fmt.Sprintf("dev-box-%03d", i%len(hosts))
		app.Post(func() { target.Set(v) })
		app.Settle()
	}
}
