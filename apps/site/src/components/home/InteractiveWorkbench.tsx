import { useState } from "react";
import { BrandMark } from "../brand/BrandMarks";
import { useSite } from "../layout/SiteContext";

type WorkspaceId = "ws-auth" | "ws-relay" | "ws-ci";
type PaneTab = "chat" | "diff" | "terminal";
type PermissionDecision = "pending" | "approved" | "denied";

interface DemoWorkspace {
  id: WorkspaceId;
  name: string;
  branch: string;
  host: "local" | "remote";
  provider: string;
  providerLabel: string;
  status: "needs_you" | "running" | "ready";
  diffAdded: number;
  diffRemoved: number;
  prompt: string;
  toolCommand: string;
  responseSummary: string;
  diffFile: string;
  diffLines: { kind: "ctx" | "add" | "del"; line: string }[];
  terminalLines: string[];
}

const DEMO_WORKSPACES: DemoWorkspace[] = [
  {
    id: "ws-auth",
    name: "kaji · monorepo",
    branch: "refactor/monorepo",
    host: "local",
    provider: "claudecode",
    providerLabel: "Claude Code",
    status: "needs_you",
    diffAdded: 84,
    diffRemoved: 19,
    prompt: "Split packages/protocol and verify go tool nsgo check apps/kaji",
    toolCommand: "go tool nsgo check apps/kaji && go test ./packages/...",
    responseSummary:
      "Moved protocol, relay, client, and daemon into go.work modules. Ready to run cross-target NSGo vet and full workspace tests.",
    diffFile: "apps/kaji/nsgo.yaml",
    diffLines: [
      { kind: "ctx", line: "  url_schemes: [kaji, paseo]" },
      { kind: "ctx", line: "  commands:" },
      { kind: "ctx", line: "    - name: kaji-cli" },
      { kind: "del", line: "-     package: ./cmd/kaji" },
      { kind: "add", line: "+     package: github.com/yldm/kaji/apps/cli" },
    ],
    terminalLines: [
      "$ go test ./packages/protocol/... ./packages/relay/... ./packages/client/...",
      "ok   github.com/yldm/kaji/packages/protocol   0.258s",
      "ok   github.com/yldm/kaji/packages/relay      0.173s",
      "ok   github.com/yldm/kaji/packages/client     2.932s",
      "$ go tool nsgo check apps/kaji",
      "✓ checked catalogs (547ms)",
      "✓ vetted (6 targets)",
    ],
  },
  {
    id: "ws-relay",
    name: "relay · noise-v2",
    branch: "feat/relay-presence",
    host: "remote",
    provider: "codex",
    providerLabel: "OpenAI Codex",
    status: "running",
    diffAdded: 142,
    diffRemoved: 38,
    prompt: "Harden Noise_NK_25519 session isolation per remote client connection",
    toolCommand: "go test -race ./packages/relay/...",
    responseSummary:
      "Isolated outbound relay v2 sessions by client keypair and verified reconnect backoff under packet drops.",
    diffFile: "packages/relay/session.go",
    diffLines: [
      { kind: "ctx", line: "  func (s *Session) Handshake(ctx context.Context) error {" },
      { kind: "del", line: "-   cs := noise.NewCipherSuite(noise.DH25519, noise.CipherAESGCM, noise.HashSHA256)" },
      { kind: "add", line: "+   cs := noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)" },
      { kind: "add", line: "+   s.pinRemoteStatic(s.peerStaticKey)" },
      { kind: "ctx", line: "    return s.completeNK(ctx, cs)" },
    ],
    terminalLines: [
      "$ ssh -W 127.0.0.1:6767 build-box",
      "[hub] pinned serverId=srv_84e2a9 (Noise_NK_25519)",
      "$ go test -race ./packages/relay/...",
      "ok   github.com/yldm/kaji/packages/relay      0.412s",
    ],
  },
  {
    id: "ws-ci",
    name: "triage · nightly",
    branch: "sched/ci-triage",
    host: "remote",
    provider: "geminicli",
    providerLabel: "Gemini CLI",
    status: "ready",
    diffAdded: 27,
    diffRemoved: 6,
    prompt: "Cron 09:00 UTC · Review failed integration jobs and draft fix PR",
    toolCommand: "kaji workspace ship ws_ci --draft",
    responseSummary:
      "Identified stale fixture timeout in daemon/schedule and prepared a minimal patch with regression coverage.",
    diffFile: "packages/daemon/schedule/runner_test.go",
    diffLines: [
      { kind: "ctx", line: "  func TestCronWakeDrift(t *testing.T) {" },
      { kind: "del", line: "-   waitForTick(t, 50*time.Millisecond)" },
      { kind: "add", line: "+   waitForTick(t, 250*time.Millisecond)" },
      { kind: "ctx", line: "  }" },
    ],
    terminalLines: [
      "$ kaji schedule run-once sched_nightly",
      "agent ag_41f8 started (provider=gemini, worktree=ws_ci)",
      "turn #2 finished · checkpoint refs/kaji/checkpoints/gemini/t-02",
    ],
  },
];

export function InteractiveWorkbench() {
  const { t } = useSite();
  const [selectedId, setSelectedId] = useState<WorkspaceId>("ws-auth");
  const [activeTab, setActiveTab] = useState<PaneTab>("chat");
  const [decision, setDecision] = useState<PermissionDecision>("pending");

  const activeWs = DEMO_WORKSPACES.find((w) => w.id === selectedId) ?? DEMO_WORKSPACES[0]!;

  function statusDotColor(ws: DemoWorkspace): string {
    if (ws.id === "ws-auth" && decision !== "pending") {
      return decision === "approved" ? "bg-[var(--color-dot-success)]" : "bg-[var(--color-dot-danger)]";
    }
    if (ws.status === "needs_you") return "bg-[var(--color-dot-warning)]";
    if (ws.status === "running") return "bg-[var(--color-dot-running)]";
    return "bg-[var(--color-dot-success)]";
  }

  return (
    <div className="overflow-hidden rounded-xl border border-[var(--border-strong)] bg-[var(--surface-panel)] shadow-2xl shadow-black/25">
      {/* macOS-inspired native titlebar */}
      <div className="flex items-center justify-between border-b border-[var(--border-subtle)] bg-[var(--surface-sidebar)] px-3.5 py-2.5">
        <div className="flex items-center gap-2">
          <span className="h-2.5 w-2.5 rounded-full bg-[#ff5f57]/85" />
          <span className="h-2.5 w-2.5 rounded-full bg-[#febc2e]/85" />
          <span className="h-2.5 w-2.5 rounded-full bg-[#28c840]/85" />
          <span className="ml-2 font-mono text-[11px] text-[var(--ink-secondary)]">{t.workbench.windowTitle}</span>
        </div>
        <div className="flex items-center gap-2">
          <span className="hidden rounded border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-2 py-0.5 font-mono text-[10px] text-[var(--ink-muted)] sm:inline">
            {t.workbench.sendHint}
          </span>
        </div>
      </div>

      {/* Responsive 3-column Kaji desktop shell */}
      <div className="grid min-h-[390px] grid-cols-1 md:grid-cols-[220px_1fr]">
        {/* Left Sidebar */}
        <aside className="flex flex-col border-b border-[var(--border-subtle)] bg-[var(--surface-sidebar)] p-2.5 md:border-r md:border-b-0">
          <div className="mb-2 flex items-center justify-between px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--ink-muted)]">
            <span>{t.workbench.hostLocal}</span>
            <span className="h-1.5 w-1.5 rounded-full bg-[var(--color-dot-success)]" />
          </div>

          <div className="flex flex-col gap-1">
            {DEMO_WORKSPACES.map((ws, idx) => {
              const isSelected = ws.id === activeWs.id;
              const showRemoteHeader = idx === 1;
              return (
                <div key={ws.id}>
                  {showRemoteHeader ? (
                    <div className="mt-3 mb-1.5 flex items-center justify-between px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--ink-muted)]">
                      <span>{t.workbench.hostRemote}</span>
                      <span className="h-1.5 w-1.5 rounded-full bg-[var(--color-dot-running)]" />
                    </div>
                  ) : null}
                  <button
                    type="button"
                    onClick={() => setSelectedId(ws.id)}
                    className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-2 text-left transition-colors ${
                      isSelected
                        ? "bg-[var(--accent-soft)] text-[var(--ink-primary)]"
                        : "text-[var(--ink-secondary)] hover:bg-[var(--surface-panel)]"
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <span className={`h-2 w-2 shrink-0 rounded-full ${statusDotColor(ws)}`} />
                      <div className="min-w-0">
                        <div className="truncate text-xs font-medium">{ws.name}</div>
                        <div className="truncate font-mono text-[10px] text-[var(--ink-muted)]">{ws.branch}</div>
                      </div>
                    </div>
                    <span className="shrink-0 font-mono text-[10px] tabular-nums text-[var(--ink-muted)]">
                      <span className="text-[var(--color-dot-success)]">+{ws.diffAdded}</span>{" "}
                      <span className="text-[var(--color-dot-danger)]">-{ws.diffRemoved}</span>
                    </span>
                  </button>
                </div>
              );
            })}
          </div>

          <div className="mt-auto hidden pt-4 md:block">
            <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-2.5 py-2 font-mono text-[10px] text-[var(--ink-muted)]">
              <div className="flex items-center justify-between">
                <span>{t.workbench.explorerFiles}</span>
                <span className="text-[var(--color-dot-running)]">{t.workbench.explorerChanges}</span>
              </div>
              <div className="mt-1.5 space-y-1 text-[var(--ink-secondary)]">
                <div className="truncate">M apps/kaji/nsgo.yaml</div>
                <div className="truncate">M packages/relay/session.go</div>
                <div className="truncate">A go.work</div>
              </div>
            </div>
          </div>
        </aside>

        {/* Main Workspace Pane */}
        <div className="flex flex-col bg-[var(--surface-panel)]">
          {/* Workspace Header + Tabs */}
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--border-subtle)] px-4 py-2.5">
            <div className="flex items-center gap-2.5">
              <BrandMark id={activeWs.provider} className="h-4 w-4" />
              <span className="text-xs font-semibold text-[var(--ink-primary)]">{activeWs.providerLabel}</span>
              <span className="rounded bg-[var(--surface-code)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--ink-muted)]">
                {activeWs.branch}
              </span>
            </div>

            <div className="flex items-center gap-1 rounded-md border border-[var(--border-subtle)] bg-[var(--surface-code)] p-0.5">
              {(
                [
                  { id: "chat", label: t.workbench.tabChat },
                  { id: "diff", label: t.workbench.tabDiff },
                  { id: "terminal", label: t.workbench.tabTerminal },
                ] as const
              ).map((tab) => (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => setActiveTab(tab.id)}
                  className={`cursor-pointer rounded px-2.5 py-1 text-[11px] font-medium transition-colors ${
                    activeTab === tab.id
                      ? "bg-[var(--surface-panel)] text-[var(--ink-primary)] shadow-xs"
                      : "text-[var(--ink-muted)] hover:text-[var(--ink-primary)]"
                  }`}
                >
                  {tab.label}
                </button>
              ))}
            </div>
          </div>

          {/* Pane Body */}
          <div className="flex flex-1 flex-col justify-between p-4">
            {activeTab === "chat" ? (
              <div className="space-y-3.5 text-left">
                <div className="rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-code)] px-3.5 py-2.5 text-xs text-[var(--ink-primary)]">
                  {activeWs.prompt}
                </div>

                <div className="space-y-2.5 pl-1">
                  <p className="text-xs leading-relaxed text-[var(--ink-secondary)]">{activeWs.responseSummary}</p>

                  {/* Interactive Permission Prompt Card */}
                  <div className="rounded-lg border border-[var(--border-strong)] bg-[var(--surface-code)] p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span
                          className={`h-2 w-2 rounded-full ${
                            activeWs.id === "ws-auth" && decision === "pending"
                              ? "bg-[var(--color-dot-warning)]"
                              : "bg-[var(--color-dot-success)]"
                          }`}
                        />
                        <span className="font-mono text-[11px] font-semibold text-[var(--ink-primary)]">
                          shell.exec
                        </span>
                      </div>
                      <span className="font-mono text-[10px] text-[var(--ink-muted)]">{t.workbench.checkpointTag}</span>
                    </div>
                    <pre className="mt-2 overflow-x-auto rounded bg-[var(--surface-panel)] px-2.5 py-1.5 font-mono text-[11px] text-[var(--ink-primary)]">
                      {activeWs.toolCommand}
                    </pre>

                    {activeWs.id === "ws-auth" ? (
                      <div className="mt-2.5 flex items-center justify-between gap-2">
                        {decision === "pending" ? (
                          <div className="flex items-center gap-2">
                            <button
                              type="button"
                              onClick={() => setDecision("approved")}
                              className="cursor-pointer rounded-md bg-[var(--accent-primary)] px-3 py-1 text-xs font-medium text-white transition-opacity hover:opacity-90"
                            >
                              {t.workbench.approve}
                            </button>
                            <button
                              type="button"
                              onClick={() => setDecision("denied")}
                              className="cursor-pointer rounded-md border border-[var(--border-strong)] bg-[var(--surface-panel)] px-3 py-1 text-xs font-medium text-[var(--ink-secondary)] transition-colors hover:text-[var(--ink-primary)]"
                            >
                              {t.workbench.deny}
                            </button>
                          </div>
                        ) : (
                          <div className="flex items-center gap-3">
                            <span
                              className={`font-mono text-[11px] ${
                                decision === "approved"
                                  ? "text-[var(--color-dot-success)]"
                                  : "text-[var(--color-dot-danger)]"
                              }`}
                            >
                              {decision === "approved" ? t.workbench.approvedNotice : t.workbench.deniedNotice}
                            </span>
                            <button
                              type="button"
                              onClick={() => setDecision("pending")}
                              className="cursor-pointer font-mono text-[10px] text-[var(--ink-muted)] underline hover:text-[var(--ink-primary)]"
                            >
                              reset
                            </button>
                          </div>
                        )}
                      </div>
                    ) : null}
                  </div>
                </div>
              </div>
            ) : null}

            {activeTab === "diff" ? (
              <div className="space-y-2 text-left">
                <div className="flex items-center justify-between rounded-md border border-[var(--border-subtle)] bg-[var(--surface-code)] px-3 py-1.5 font-mono text-[11px]">
                  <span className="text-[var(--ink-primary)]">{activeWs.diffFile}</span>
                  <span className="text-[var(--ink-muted)]">{t.workbench.checkpointTag}</span>
                </div>
                <div className="overflow-x-auto rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-code)] p-3 font-mono text-xs leading-relaxed">
                  {activeWs.diffLines.map((row, index) => (
                    <div
                      key={index}
                      className={`whitespace-pre px-2 py-0.5 ${
                        row.kind === "add"
                          ? "bg-[var(--color-dot-success)]/12 text-[var(--color-dot-success)]"
                          : row.kind === "del"
                            ? "bg-[var(--color-dot-danger)]/12 text-[var(--color-dot-danger)]"
                            : "text-[var(--ink-secondary)]"
                      }`}
                    >
                      {row.line}
                    </div>
                  ))}
                </div>
              </div>
            ) : null}

            {activeTab === "terminal" ? (
              <div className="overflow-x-auto rounded-lg border border-[var(--border-subtle)] bg-[#0b0e14] p-3.5 text-left font-mono text-xs leading-relaxed text-[#d7e0ef]">
                <div className="mb-2 flex items-center justify-between border-b border-[#232834] pb-1.5 text-[10px] text-[#6f7c92]">
                  <span>libghostty-vt · binary ws-pty</span>
                  <span>80×24</span>
                </div>
                {activeWs.terminalLines.map((line, index) => (
                  <div
                    key={index}
                    className={
                      line.startsWith("✓") || line.startsWith("ok")
                        ? "text-[#35c264]"
                        : line.startsWith("$")
                          ? "text-[#8ab4ff]"
                          : "text-[#c4d0e4]"
                    }
                  >
                    {line}
                  </div>
                ))}
              </div>
            ) : null}

            {/* Composer Footer */}
            <div className="mt-4 flex items-center justify-between rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-code)] px-3 py-2 font-mono text-[11px] text-[var(--ink-muted)]">
              <span>{t.workbench.replyPlaceholder}</span>
              <span className="rounded border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-1.5 py-0.5 text-[10px]">
                ↵
              </span>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
