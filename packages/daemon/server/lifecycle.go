//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// LifecycleAction is what a client asked the daemon process to do.
type LifecycleAction string

const (
	LifecycleRestart  LifecycleAction = "restart"
	LifecycleShutdown LifecycleAction = "shutdown"
)

// LifecycleIntent is delivered to Options.OnLifecycle after the daemon has acknowledged the request and closed itself. The host then either exits (shutdown) or starts a replacement daemon (restart).
type LifecycleIntent struct {
	Action        LifecycleAction
	Reason        string
	KeepTerminals bool
}

const (
	logTailDefaultLines = 100
	logTailMaxLines     = 2000
	logTailMaxBytes     = 512 * 1024
	diagLogTailLines    = 80
	diagLogTailBytes    = 64 * 1024
	diagToolTimeout     = 3 * time.Second
	diagToolOutputLimit = 512
	// lifecycleFlushDelay lets the acknowledgement reach the requesting client before its socket closes.
	lifecycleFlushDelay = 150 * time.Millisecond
)

// handleLifecycleSessionRPC serves restart, shutdown, diagnostics, proxy-test, log-tail, busy, prepare-restart and keep-awake RPCs.
func (d *Daemon) handleLifecycleSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgRestartServerReq:
		var req protocol.RestartServerRequest
		_ = json.Unmarshal(sm.Data, &req)
		if d.opts.OnLifecycle == nil {
			d.sendSessionReply(client, protocol.MsgRestartServerResp, sm.RequestID, nil, errors.New("this daemon's host cannot restart it"))
			return true
		}
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "client_request"
		}
		d.sendSessionReply(client, protocol.MsgRestartServerResp, sm.RequestID, d.lifecycleAck("restart_requested", reason), nil)
		d.beginLifecycle(LifecycleIntent{Action: LifecycleRestart, Reason: reason, KeepTerminals: !req.KillTerminals})
		return true

	case protocol.MsgShutdownServerReq:
		var req protocol.ShutdownServerRequest
		_ = json.Unmarshal(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgShutdownServerResp, sm.RequestID, d.lifecycleAck("shutdown_requested", ""), nil)
		d.beginLifecycle(LifecycleIntent{Action: LifecycleShutdown, Reason: "client_request", KeepTerminals: req.KeepTerminals})
		return true

	case protocol.MsgDiagnosticsReq:
		d.sendSessionReply(client, protocol.MsgDiagnosticsResp, sm.RequestID, protocol.DiagnosticsResponse{Diagnostic: d.collectDiagnostics(ctx)}, nil)
		return true

	case protocol.MsgProxyTestReq:
		res, err := d.testProxy(ctx)
		d.sendSessionReply(client, protocol.MsgProxyTestResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDaemonLogsReq:
		var req protocol.DaemonLogsRequest
		_ = json.Unmarshal(sm.Data, &req)
		n := req.Lines
		if n <= 0 {
			n = logTailDefaultLines
		}
		if n > logTailMaxLines {
			n = logTailMaxLines
		}
		path := d.cfgMgr.LogPath()
		lines, err := config.TailFile(path, n, logTailMaxBytes)
		d.sendSessionReply(client, protocol.MsgDaemonLogsResp, sm.RequestID, protocol.DaemonLogsResponse{Path: path, Lines: redactLines(lines)}, err)
		return true
	}
	if d.handleUpdateGateRPC(client, sm) || d.handleClusterRPC(client, sm) {
		return true
	}
	return d.handleKeepAwakeRPC(client, sm)
}

func (d *Daemon) lifecycleAck(status, reason string) protocol.LifecycleAck {
	return protocol.LifecycleAck{Status: status, PID: os.Getpid(), StartedAt: d.startedAt, Reason: reason}
}

// beginLifecycle closes the daemon after the acknowledgement is flushed and then hands the intent to the host.
// Only the first request is acted on: a second restart arriving before the daemon closes would otherwise make the host start two replacements.
func (d *Daemon) beginLifecycle(intent LifecycleIntent) {
	d.lifecycleOnce.Do(func() {
		d.logger().Info("daemon lifecycle requested", "action", string(intent.Action), "reason", intent.Reason, "keepTerminals", intent.KeepTerminals)
		go func() {
			time.Sleep(lifecycleFlushDelay)
			d.Shutdown(intent.KeepTerminals)
			if d.opts.OnLifecycle != nil {
				d.opts.OnLifecycle(intent)
			}
		}()
	})
}

// Shutdown closes the daemon. Terminals are killed unless keepTerminals is set; kept terminals live on in their detached PTY workers for the next daemon on this home.
func (d *Daemon) Shutdown(keepTerminals bool) {
	if !keepTerminals && d.terminals != nil {
		d.terminals.CloseAll()
	}
	d.Close()
}

// StartedAt is when this daemon instance started.
func (d *Daemon) StartedAt() time.Time { return d.startedAt }

// collectDiagnostics builds a redacted plain-text report in the sections Paseo's diagnostics.request returns.
func (d *Daemon) collectDiagnostics(ctx context.Context) string {
	cfg := d.cfgMgr.Config()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	exe, _ := os.Executable()

	sections := []string{
		formatDiagSection("Kaji diagnostics", [][2]string{
			{"Collected at", time.Now().UTC().Format(time.RFC3339)},
			{"Server ID", d.cfgMgr.ServerID()},
			{"Daemon version", Version},
		}),
		formatDiagSection("Daemon process", [][2]string{
			{"PID", fmt.Sprint(os.Getpid())},
			{"Go", runtime.Version()},
			{"Executable", exe},
			{"PATH", os.Getenv("PATH")},
			{"Shell", diagShell()},
			{"Uptime", formatDiagDuration(time.Since(d.startedAt))},
			{"Kaji home", d.cfgMgr.HomeDir()},
			{"Desktop managed", fmt.Sprint(d.opts.DesktopManaged)},
			{"Service managed", fmt.Sprint(d.opts.ServiceManaged)},
			{"Heap in use", formatDiagBytes(mem.HeapInuse)},
			{"System memory", formatDiagBytes(mem.Sys)},
			{"Goroutines", fmt.Sprint(runtime.NumGoroutine())},
		}),
		formatDiagSection("Runtime config", [][2]string{
			{"Listen", diagListenKind(d.listenAddr)},
			{"Proxy", proxyHost(cfg.Proxy)},
			{"Password protected", fmt.Sprint(cfg.PasswordHash != "")},
			{"Default provider", cfg.DefaultProvider},
		}),
		formatDiagSection("System", [][2]string{
			{"Platform", runtime.GOOS + " " + runtime.GOARCH},
			{"CPU cores", fmt.Sprint(runtime.NumCPU())},
		}),
		d.diagDiskSection(),
		d.diagSessionSection(),
		d.diagKeepAwakeSection(),
		d.diagWorkspaceSection(),
		d.diagProviderSection(ctx),
		d.diagClientSection(),
		formatDiagSection("Tools", [][2]string{
			{"git", diagTool(ctx, "git", "-c", "core.fsmonitor=false", "--version")},
			{"gh", diagTool(ctx, "gh", "--version")},
		}),
		d.diagLogTailSection(),
	}
	return redactDiagnostic(strings.Join(sections, "\n\n"), d.listenAddr)
}

func (d *Daemon) diagDiskSection() string {
	free, total, err := resources.DiskUsage(d.cfgMgr.HomeDir())
	if err != nil {
		return formatDiagSection("Disk", [][2]string{{"Error", err.Error()}})
	}
	return formatDiagSection("Disk", [][2]string{
		{"Path", d.cfgMgr.HomeDir()},
		{"Free", formatDiagBytes(free) + " / " + formatDiagBytes(total)},
	})
}

func (d *Daemon) diagSessionSection() string {
	sessions := d.sessions.List("", true)
	byProvider := map[string]int{}
	byStatus := map[string]int{}
	pending := 0
	for _, a := range sessions {
		byProvider[a.Provider]++
		byStatus[string(a.Status)]++
		pending += len(a.PendingPermissions)
	}
	return formatDiagSection("Sessions", [][2]string{
		{"Total", fmt.Sprint(len(sessions))},
		{"By provider", formatDiagCounts(byProvider)},
		{"By status", formatDiagCounts(byStatus)},
		{"Pending permissions", fmt.Sprint(pending)},
	})
}

func (d *Daemon) diagWorkspaceSection() string {
	projects, perr := d.store.ListProjects()
	all, werr := d.store.ListWorkspaces(true)
	if err := errors.Join(perr, werr); err != nil {
		return formatDiagSection("Workspaces", [][2]string{{"Error", err.Error()}})
	}
	active := 0
	for _, w := range all {
		if !w.Archived {
			active++
		}
	}
	return formatDiagSection("Workspaces", [][2]string{
		{"Projects", fmt.Sprint(len(projects))},
		{"Workspaces", fmt.Sprintf("%d active / %d total", active, len(all))},
		{"Terminals", fmt.Sprint(len(d.terminals.List("")))},
	})
}

func (d *Daemon) diagProviderSection(ctx context.Context) string {
	list := d.providers.Snapshots(ctx)
	ready := 0
	var unavailable []string
	for _, p := range list {
		if p.Status == protocol.ProviderStatusReady {
			ready++
			continue
		}
		label := p.Provider + " (" + string(p.Status)
		if p.Error != "" {
			label += ": " + p.Error
		}
		unavailable = append(unavailable, label+")")
	}
	sort.Strings(unavailable)
	rest := strings.Join(unavailable, ", ")
	if rest == "" {
		rest = "none"
	}
	return formatDiagSection("Providers", [][2]string{
		{"Total", fmt.Sprint(len(list))},
		{"Available", fmt.Sprint(ready)},
		{"Unavailable", rest},
	})
}

func (d *Daemon) diagClientSection() string {
	d.mu.RLock()
	byType := map[string]int{}
	for _, c := range d.clients {
		t := string(c.clientType)
		if t == "" {
			t = "unknown"
		}
		byType[t]++
	}
	total := len(d.clients)
	d.mu.RUnlock()
	return formatDiagSection("Connections", [][2]string{
		{"Active", fmt.Sprint(total)},
		{"By client type", formatDiagCounts(byType)},
	})
}

func (d *Daemon) diagLogTailSection() string {
	path := d.cfgMgr.LogPath()
	lines, err := config.TailFile(path, diagLogTailLines, diagLogTailBytes)
	out := []string{"Daemon log tail", "  Path: " + path}
	switch {
	case err != nil:
		out = append(out, "  Error: "+err.Error())
	case len(lines) == 0:
		out = append(out, "  No log lines found")
	default:
		for _, l := range lines {
			out = append(out, "  "+l)
		}
	}
	return strings.Join(out, "\n")
}

func formatDiagSection(title string, entries [][2]string) string {
	lines := []string{title}
	for _, e := range entries {
		lines = append(lines, "  "+e[0]+": "+e[1])
	}
	return strings.Join(lines, "\n")
}

func formatDiagCounts(m map[string]int) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func formatDiagDuration(dur time.Duration) string {
	s := int(dur.Round(time.Second).Seconds())
	h, m, sec := s/3600, (s%3600)/60, s%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, sec)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, sec)
	default:
		return fmt.Sprintf("%ds", sec)
	}
}

func formatDiagBytes(b uint64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	v := float64(b)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", b)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func diagShell() string {
	if s := os.Getenv("SHELL"); s != "" {
		return "SHELL=" + s
	}
	if s := os.Getenv("ComSpec"); s != "" {
		return "ComSpec=" + s
	}
	return "unset"
}

func diagListenKind(addr string) string {
	if addr == "" {
		return "not configured"
	}
	return "direct TCP"
}

func diagTool(ctx context.Context, name string, args ...string) string {
	tctx, cancel := context.WithTimeout(ctx, diagToolTimeout)
	defer cancel()
	out, err := exec.CommandContext(tctx, name, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > diagToolOutputLimit {
		text = text[:diagToolOutputLimit] + "...(truncated)"
	}
	if err != nil {
		if text == "" {
			text = err.Error()
		}
		return "error: " + text
	}
	if text == "" {
		return "ok"
	}
	// Report only the first line ("git version 2.x", "gh version 2.x").
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	return text
}

var (
	diagLinkRe   = regexp.MustCompile(`(?i)\b(kaji|paseo)://\S+`)
	diagQueryRe  = regexp.MustCompile(`(?i)([?&](?:password|token|secret|key|publicKey|daemonPublicKeyB64)=)[^&\s"']+`)
	diagSecretRe = regexp.MustCompile(`(?i)((?:password|token|secret|authorization|api[_-]?key|daemonPublicKeyB64|relayKey)\s*[:=]\s*)("[^"]+"|'[^']+'|[^\s,}]+)`)
)

// redactDiagnostic hides the listen endpoint, pairing links and credential-looking values, as Paseo's redactDiagnostic does.
func redactDiagnostic(text string, sensitive ...string) string {
	for _, s := range sensitive {
		if strings.TrimSpace(s) != "" {
			text = strings.ReplaceAll(text, s, "[redacted]")
		}
	}
	text = diagLinkRe.ReplaceAllString(text, "$1://[redacted]")
	text = diagQueryRe.ReplaceAllString(text, "${1}[redacted]")
	return diagSecretRe.ReplaceAllString(text, "${1}[redacted]")
}

func redactLines(lines []string) []string {
	for i, l := range lines {
		lines[i] = redactDiagnostic(l)
	}
	return lines
}

// activeSessionCount counts the sessions that are not finished: at work, waiting or failed.
func (d *Daemon) activeSessionCount() int {
	n := 0
	for _, a := range d.sessions.List("", false) {
		if !protocol.SessionStateFinished(protocol.SessionHookState(a)) {
			n++
		}
	}
	return n
}

// runningSessionCount counts sessions mid-turn; SSH host setup will not replace a daemon while any are (Orca managed-server-update-check.ts).
func (d *Daemon) runningSessionCount() int {
	n := 0
	for _, a := range d.sessions.List("", false) {
		if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
			n++
		}
	}
	return n
}
