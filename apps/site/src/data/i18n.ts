export type Locale = "en" | "zh-Hans" | "ja";

export const LOCALES: { code: Locale; label: string; nativeLabel: string; fullNativeLabel: string }[] = [
  { code: "en", label: "English", nativeLabel: "EN", fullNativeLabel: "English" },
  { code: "zh-Hans", label: "Simplified Chinese", nativeLabel: "中文", fullNativeLabel: "简体中文" },
  { code: "ja", label: "Japanese", nativeLabel: "日本語", fullNativeLabel: "日本語" },
];

export interface Messages {
  nav: {
    overview: string;
    providers: string;
    cli: string;
    download: string;
    github: string;
    themeToggle: string;
  };
  hero: {
    eyebrow: string;
    titleLine1: string;
    titleLine2: string;
    subtitle: string;
    downloadFor: string;
    allPlatforms: string;
    exploreProviders: string;
    quickStartLabel: string;
    specs: {
      platforms: string;
      providers: string;
      crypto: string;
      runtime: string;
    };
  };
  workbench: {
    windowTitle: string;
    hostLocal: string;
    hostRemote: string;
    needsYou: string;
    workingNow: string;
    ready: string;
    approve: string;
    deny: string;
    approvedNotice: string;
    deniedNotice: string;
    tabChat: string;
    tabDiff: string;
    tabTerminal: string;
    checkpointTag: string;
    explorerFiles: string;
    explorerChanges: string;
    replyPlaceholder: string;
    sendHint: string;
  };
  pillars: {
    eyebrow: string;
    title: string;
    items: {
      tag: string;
      title: string;
      description: string;
      metric: string;
    }[];
  };
  providerStrip: {
    eyebrow: string;
    title: string;
    viewMatrix: string;
  };
  architecture: {
    eyebrow: string;
    title: string;
    subtitle: string;
    layers: {
      path: string;
      role: string;
      summary: string;
    }[];
  };
  cta: {
    title: string;
    subtitle: string;
    downloadBtn: string;
    cliBtn: string;
  };
  providersPage: {
    title: string;
    subtitle: string;
    searchPlaceholder: string;
    filterAll: string;
    filterNative: string;
    filterAcp: string;
    filterBuiltin: string;
    countLabel: string;
    colProvider: string;
    colTransport: string;
    colPermissions: string;
    colMcp: string;
    colForkRewind: string;
    colSchedules: string;
    colNotes: string;
    supported: string;
    partial: string;
    noMatches: string;
  };
  cliPage: {
    title: string;
    subtitle: string;
    searchPlaceholder: string;
    allGroups: string;
    dockerTitle: string;
    dockerSubtitle: string;
    colCommand: string;
    colGroup: string;
    colDescription: string;
    colExample: string;
    commandCount: string;
  };
  downloadPage: {
    title: string;
    subtitle: string;
    latestRelease: string;
    sourceFallback: string;
    recommendedBadge: string;
    downloadAction: string;
    viewReleases: string;
    dockerSectionTitle: string;
    sourceSectionTitle: string;
  };
  common: {
    copied: string;
    copy: string;
  };
  footer: {
    tagline: string;
    stackNote: string;
  };
}

export const MESSAGES: Record<Locale, Messages> = {
  en: {
    nav: {
      overview: "Overview",
      providers: "Providers",
      cli: "CLI & Daemon",
      download: "Download",
      github: "GitHub",
      themeToggle: "Toggle color theme",
    },
    hero: {
      eyebrow: "Native Go + NSGo Workspace",
      titleLine1: "Steer every coding agent",
      titleLine2: "from one native helm.",
      subtitle:
        "Run, inspect, and orchestrate Claude Code, Codex, Gemini CLI, OpenCode, Cursor, Kimi, and custom ACP agents across macOS, Windows, Linux, iOS, Android, Web, and CLI—backed by a pure-Go daemon and Noise E2EE relay.",
      downloadFor: "Download for",
      allPlatforms: "All platforms",
      exploreProviders: "Provider matrix",
      quickStartLabel: "Run standalone daemon + demo agent",
      specs: {
        platforms: "6 native targets + CLI",
        providers: "25+ agents & ACP presets",
        crypto: "Noise_NK_25519 E2EE",
        runtime: "Pure Go · Zero Electron",
      },
    },
    workbench: {
      windowTitle: "Kaji — kaji (main)",
      hostLocal: "macbook-pro · local",
      hostRemote: "build-box · ssh -W",
      needsYou: "Needs You",
      workingNow: "Working Now",
      ready: "Ready",
      approve: "Approve",
      deny: "Deny",
      approvedNotice: "Permission granted · resuming turn #4",
      deniedNotice: "Permission denied · agent awaiting follow-up",
      tabChat: "Agent Chat",
      tabDiff: "Turn Diff",
      tabTerminal: "Terminal",
      checkpointTag: "refs/kaji/checkpoints/claude/t-04",
      explorerFiles: "Explorer",
      explorerChanges: "3 changed",
      replyPlaceholder: "Steer agent, @file, or /review…",
      sendHint: "⌘K Command Center",
    },
    pillars: {
      eyebrow: "Built for real multi-agent workflows",
      title: "One control plane from local worktrees to remote servers",
      items: [
        {
          tag: "NSGo Native",
          title: "True native UI across desktop, mobile & web",
          description:
            "Responsive desktop (>=600pt) and compact phone shells built in Go with NSGo. Embedded libghostty-vt terminals, streaming Markdown/Mermaid/Math, and in-app WebView tabs.",
          metric: "macOS · Win · Linux · iOS · Android · Wasm",
        },
        {
          tag: "Multi-Host & E2EE",
          title: "Local daemon, SSH hosts & encrypted relay",
          description:
            "Auto-starts an embedded SQLite daemon on desktop, bridges remote machines via ssh -W or outbound relay v2 with Noise_NK_25519 encryption and kaji://pair QR onboarding.",
          metric: "Noise_NK_25519 + NaCl fallback",
        },
        {
          tag: "Git Checkpoints",
          title: "Per-turn diff scopes and inline review loops",
          description:
            "Every agent turn pins start/end git checkpoints (untracked files included). Inspect Working Tree, Staged, Branch, or single-turn diffs and send inline review notes straight back to the agent.",
          metric: "refs/kaji/checkpoints/<agent>/<turn>",
        },
        {
          tag: "MCP & Automation",
          title: "Built-in orchestration, schedules & webhooks",
          description:
            "Injects a per-agent /mcp/agents server for subagent delegation, browser tools, terminals, and scripts. Automate recurring work with cron schedules, heartbeats, and HMAC webhooks.",
          metric: "/mcp/agents + /hooks/schedules/*",
        },
      ],
    },
    providerStrip: {
      eyebrow: "Agent Ecosystem",
      title: "Bring the coding agents you already pay for",
      viewMatrix: "Full capability matrix →",
    },
    architecture: {
      eyebrow: "Monorepo Architecture",
      title: "Clean Go workspace boundaries from wire protocol to native UI",
      subtitle:
        "Every layer compiles as an independent Go module in go.work—embed the client SDK, deploy the standalone daemon in Docker, or ship the full native app.",
      layers: [
        {
          path: "apps/kaji",
          role: "NSGo Native App",
          summary: "Desktop, iOS, Android, and WebAssembly shell with bundled kaji-cli command.",
        },
        {
          path: "apps/cli",
          role: "Docker-style CLI",
          summary: "kaji run, ls, attach, daemon run, schedule, forward, and optional -tags webui.",
        },
        {
          path: "packages/daemon",
          role: "Self-Hosted Daemon",
          summary: "SQLite store, PTY terminals, git worktrees, MCP server, scheduler, and provider runtimes.",
        },
        {
          path: "packages/client",
          role: "Go SDK & Driver",
          summary: "Typed WebSocket client and TerminalConn adapting binary PTY frames to io.ReadWriteCloser.",
        },
        {
          path: "packages/protocol",
          role: "Wire Protocol",
          summary: "Paseo-compatible JSON envelopes, binary terminal/file frames, and shared diff ranking.",
        },
        {
          path: "packages/relay & sshtunnel",
          role: "Encrypted Transport",
          summary: "Noise_NK_25519 relay crypto, kaji://pair QR offers, and ssh -W host tunneling.",
        },
      ],
    },
    cta: {
      title: "Take the helm of your coding agents.",
      subtitle: "Run locally on your workstation or deploy the pure-Go daemon + Web UI on any server with Docker.",
      downloadBtn: "Download Kaji",
      cliBtn: "Explore CLI Reference",
    },
    providersPage: {
      title: "Providers & Capabilities",
      subtitle:
        "Filter and sort built-in runtimes, official providers, and Agent Client Protocol (ACP) presets supported out of the box.",
      searchPlaceholder: "Search providers, transports, or models…",
      filterAll: "All",
      filterNative: "Native Runtime",
      filterAcp: "ACP Preset",
      filterBuiltin: "Built-in",
      countLabel: "providers",
      colProvider: "Provider",
      colTransport: "Transport",
      colPermissions: "Permissions",
      colMcp: "MCP Tools",
      colForkRewind: "Fork / Rewind",
      colSchedules: "Schedules",
      colNotes: "Highlights",
      supported: "Full",
      partial: "Standard",
      noMatches: "No providers match the current filter.",
    },
    cliPage: {
      title: "CLI & Daemon Reference",
      subtitle:
        "Docker-style CLI for scripting agents, supervising remote hosts, managing schedules, and self-hosting the daemon.",
      searchPlaceholder: "Filter commands (e.g. run, daemon, schedule, forward)…",
      allGroups: "All groups",
      dockerTitle: "Self-Host with Docker",
      dockerSubtitle: "Single container ships the pure-Go daemon with the NSGo WebAssembly UI embedded on port 6767.",
      colCommand: "Command",
      colGroup: "Group",
      colDescription: "Purpose",
      colExample: "Example",
      commandCount: "commands",
    },
    downloadPage: {
      title: "Download Kaji",
      subtitle:
        "Native desktop and mobile packages, WebAssembly client, Docker daemon image, or build directly from the Go workspace.",
      latestRelease: "Latest GitHub Release",
      sourceFallback: "Pre-release · v0.1.0 (Source & Docker ready)",
      recommendedBadge: "Detected OS",
      downloadAction: "Get package",
      viewReleases: "All GitHub Releases",
      dockerSectionTitle: "Docker Daemon + Web UI",
      sourceSectionTitle: "Build from Source (Go 1.27+)",
    },
    common: {
      copied: "Copied",
      copy: "Copy",
    },
    footer: {
      tagline: "Cross-platform native refactor of Paseo in Go + NSGo.",
      stackNote: "Site built with TanStack Start, Router, Query, Table, Virtual, Tailwind CSS v4 & Vite+.",
    },
  },
  "zh-Hans": {
    nav: {
      overview: "概览",
      providers: "Agent 生态",
      cli: "CLI 与 Daemon",
      download: "下载",
      github: "GitHub",
      themeToggle: "切换明暗主题",
    },
    hero: {
      eyebrow: "Go + NSGo 原生跨平台工作台",
      titleLine1: "在一个原生舵盘上",
      titleLine2: "统筹所有编程 Agent。",
      subtitle:
        "在 macOS、Windows、Linux、iOS、Android、Web 与 CLI 上统一运行、审查和编排 Claude Code、Codex、Gemini CLI、OpenCode、Cursor、Kimi 及任意 ACP Agent，底层由纯 Go Daemon 与 Noise 端到端加密中继驱动。",
      downloadFor: "下载",
      allPlatforms: "全部平台",
      exploreProviders: "查看支持矩阵",
      quickStartLabel: "快速启动独立 Daemon 与 Demo Agent",
      specs: {
        platforms: "6 端原生应用 + CLI",
        providers: "25+ Agent 与 ACP 预设",
        crypto: "Noise_NK_25519 端到端加密",
        runtime: "纯 Go 构建 · 零 Electron",
      },
    },
    workbench: {
      windowTitle: "Kaji — kaji (main)",
      hostLocal: "macbook-pro · 本地",
      hostRemote: "build-box · ssh -W",
      needsYou: "待处理",
      workingNow: "运行中",
      ready: "就绪",
      approve: "允许",
      deny: "拒绝",
      approvedNotice: "已授权执行 · 继续第 4 轮 Turn",
      deniedNotice: "已拒绝该操作 · 等待进一步指令",
      tabChat: "Agent 对话",
      tabDiff: "单轮 Diff",
      tabTerminal: "终端",
      checkpointTag: "refs/kaji/checkpoints/claude/t-04",
      explorerFiles: "文件树",
      explorerChanges: "3 处变更",
      replyPlaceholder: "引导 Agent、@文件 或 /review…",
      sendHint: "⌘K 命令中心",
    },
    pillars: {
      eyebrow: "为真实多 Agent 工程而设计",
      title: "从本机 Worktree 到远端服务器的统一控制面",
      items: [
        {
          tag: "NSGo 原生渲染",
          title: "覆盖桌面、移动与 Web 的原生界面",
          description:
            "基于 Go + NSGo 构建响应式桌面（>=600pt）与紧凑移动端布局，内嵌 libghostty-vt 终端、流式 Markdown/Mermaid/公式渲染与应用内 WebView。",
          metric: "macOS · Win · Linux · iOS · Android · Wasm",
        },
        {
          tag: "多主机与 E2EE",
          title: "本地内嵌 Daemon、SSH 主机与加密中继",
          description:
            "桌面端自动拉起 SQLite 本地 Daemon，支持通过 ssh -W 或 Noise_NK_25519 加密中继连接远端服务器，手机扫码 kaji://pair 秒级配对。",
          metric: "Noise_NK_25519 + NaCl 兼容",
        },
        {
          tag: "Git 检查点",
          title: "按轮次锚定 Diff 与行内 Review 闭环",
          description:
            "每轮 Agent 对话自动记录起止 Git 检查点（含未追踪文件），支持工作区/暂存区/分支/单轮 Diff 切换，并可将行内批注直接发回当前 Agent。",
          metric: "refs/kaji/checkpoints/<agent>/<turn>",
        },
        {
          tag: "MCP 与自动化",
          title: "内置子 Agent 编排、定时任务与 Webhook",
          description:
            "为每个启动的 Agent 注入带独立令牌的 /mcp/agents 服务，支持子 Agent 委派、浏览器自动化、Cron 定时任务、Heartbeat 与签名 Webhook 触发。",
          metric: "/mcp/agents + /hooks/schedules/*",
        },
      ],
    },
    providerStrip: {
      eyebrow: "Agent 生态兼容",
      title: "直接接入你已在使用的主流编程 Agent",
      viewMatrix: "查看完整能力矩阵 →",
    },
    architecture: {
      eyebrow: "Monorepo 架构",
      title: "从线协议到原生界面的清晰 Go Workspace 分层",
      subtitle:
        "每一层均为 go.work 下的独立 Go Module——既可单独引入 Client SDK，也可用 Docker 部署独立 Daemon，或打包全平台原生客户端。",
      layers: [
        {
          path: "apps/kaji",
          role: "NSGo 原生应用",
          summary: "桌面、iOS、Android 与 WebAssembly 客户端，自动随桌面包内置 kaji-cli。",
        },
        {
          path: "apps/cli",
          role: "Docker 风格 CLI",
          summary: "支持 kaji run、ls、attach、daemon run、schedule、forward 与 -tags webui 嵌入。",
        },
        {
          path: "packages/daemon",
          role: "自托管 Daemon",
          summary: "SQLite 存储、真实 PTY 终端、Git Worktree、MCP 编排服务、调度器与运行时。",
        },
        {
          path: "packages/client",
          role: "Go SDK 驱动",
          summary: "类型安全的 WebSocket 客户端及将二进制 PTY 帧适配为 io.ReadWriteCloser 的 TerminalConn。",
        },
        {
          path: "packages/protocol",
          role: "线协议与模型",
          summary: "兼容 Paseo 的 JSON 信封、二进制终端/文件传输帧以及共享 Diff 排序。",
        },
        {
          path: "packages/relay & sshtunnel",
          role: "加密传输层",
          summary: "Noise_NK_25519 中继加密、kaji://pair 二维码配对与 ssh -W 隧道引导。",
        },
      ],
    },
    cta: {
      title: "掌舵你的所有编程 Agent。",
      subtitle: "在本机直接启动原生应用，或通过 Docker 在任意服务器一键部署纯 Go Daemon + Web UI。",
      downloadBtn: "获取 Kaji",
      cliBtn: "浏览 CLI 手册",
    },
    providersPage: {
      title: "Provider 与能力矩阵",
      subtitle: "检索、排序并对比 Kaji 开箱即用的原生运行时、官方集成与 ACP 预设。",
      searchPlaceholder: "搜索 Provider、传输协议或特性…",
      filterAll: "全部",
      filterNative: "原生运行时",
      filterAcp: "ACP 预设",
      filterBuiltin: "内置",
      countLabel: "个 Provider",
      colProvider: "Provider",
      colTransport: "协议",
      colPermissions: "权限审批",
      colMcp: "MCP 工具",
      colForkRewind: "分叉 / 回溯",
      colSchedules: "定时调度",
      colNotes: "说明",
      supported: "完整支持",
      partial: "标准支持",
      noMatches: "没有匹配的 Provider。",
    },
    cliPage: {
      title: "CLI 与 Daemon 参考手册",
      subtitle: "Docker 风格的命令行接口，用于脚本化驱动 Agent、管理远端主机与自托管 Daemon。",
      searchPlaceholder: "搜索命令（如 run、daemon、schedule、forward）…",
      allGroups: "全部分组",
      dockerTitle: "使用 Docker 自托管",
      dockerSubtitle: "单个容器内含纯 Go Daemon 与内嵌 NSGo WebAssembly 界面，默认监听 6767 端口。",
      colCommand: "命令",
      colGroup: "分类",
      colDescription: "用途",
      colExample: "示例",
      commandCount: "条命令",
    },
    downloadPage: {
      title: "下载 Kaji",
      subtitle: "提供全平台原生安装包、WebAssembly 版本、Docker 镜像，或直接从 Go Workspace 源码构建。",
      latestRelease: "最新 GitHub Release",
      sourceFallback: "预发布阶段 · v0.1.0（支持源码与 Docker 构建）",
      recommendedBadge: "当前系统",
      downloadAction: "获取安装包",
      viewReleases: "查看全部 Releases",
      dockerSectionTitle: "Docker Daemon + Web UI",
      sourceSectionTitle: "从源码构建（Go 1.27+）",
    },
    common: {
      copied: "已复制",
      copy: "复制",
    },
    footer: {
      tagline: "基于 Go + NSGo 的 Paseo 原生跨平台重构。",
      stackNote: "官网由 TanStack Start、Router、Query、Table、Virtual、Tailwind CSS v4 与 Vite+ 构建。",
    },
  },
  ja: {
    nav: {
      overview: "概要",
      providers: "プロバイダー",
      cli: "CLI / Daemon",
      download: "ダウンロード",
      github: "GitHub",
      themeToggle: "テーマ切替",
    },
    hero: {
      eyebrow: "Go + NSGo ネイティブ開発ワークスペース",
      titleLine1: "すべてのコーディングエージェントを、",
      titleLine2: "ひとつのネイティブな舵（Kaji）で。",
      subtitle:
        "Claude Code、Codex、Gemini CLI、OpenCode、Cursor、Kimi やカスタム ACP エージェントを macOS・Windows・Linux・iOS・Android・Web・CLI から一元制御。純 Go デーモンと Noise E2EE リレーを搭載。",
      downloadFor: "ダウンロード：",
      allPlatforms: "全プラットフォーム",
      exploreProviders: "対応プロバイダー一覧",
      quickStartLabel: "スタンドアロン Daemon + Demo エージェントを起動",
      specs: {
        platforms: "6 ネイティブ環境 + CLI",
        providers: "25+ エージェント & ACP",
        crypto: "Noise_NK_25519 E2EE",
        runtime: "純 Go · Electron 不使用",
      },
    },
    workbench: {
      windowTitle: "Kaji — kaji (main)",
      hostLocal: "macbook-pro · ローカル",
      hostRemote: "build-box · ssh -W",
      needsYou: "要確認",
      workingNow: "実行中",
      ready: "待機",
      approve: "許可",
      deny: "拒否",
      approvedNotice: "権限を許可しました · Turn #4 を再開",
      deniedNotice: "操作を拒否しました · 指示待ち",
      tabChat: "チャット",
      tabDiff: "ターン Diff",
      tabTerminal: "ターミナル",
      checkpointTag: "refs/kaji/checkpoints/claude/t-04",
      explorerFiles: "エクスプローラー",
      explorerChanges: "3 件の変更",
      replyPlaceholder: "指示、@file、または /review…",
      sendHint: "⌘K コマンドセンター",
    },
    pillars: {
      eyebrow: "実戦的なマルチエージェント運用",
      title: "ローカル Worktree からリモートサーバーまで一貫した制御面",
      items: [
        {
          tag: "NSGo ネイティブ",
          title: "デスクトップ・モバイル・Web を単一コードベースで",
          description:
            "Go + NSGo による高速ネイティブ描画。libghostty-vt ターミナル、ストリーミング Markdown/Mermaid/数式、アプリ内 WebView タブを統合。",
          metric: "macOS · Win · Linux · iOS · Android · Wasm",
        },
        {
          tag: "マルチホスト & E2EE",
          title: "ローカル Daemon・SSH・暗号化リレー",
          description:
            "デスクトップでは SQLite Daemon を自動起動。ssh -W や Noise_NK_25519 暗号化リレー、kaji://pair QR ペアリングでどこからでも安全に接続。",
          metric: "Noise_NK_25519 + NaCl 互換",
        },
        {
          tag: "Git チェックポイント",
          title: "ターン単位の Diff とインラインレビュー循環",
          description:
            "エージェントのターン毎に未追跡ファイルを含む Git チェックポイントを自動記録。インライン指摘をそのままエージェントへ送信可能。",
          metric: "refs/kaji/checkpoints/<agent>/<turn>",
        },
        {
          tag: "MCP & 自動化",
          title: "組み込み MCP オーケストレーションとスケジュール",
          description:
            "エージェント毎にトークン付き /mcp/agents を自動注入。サブエージェント委譲、ブラウザツール、Cron・Heartbeat・HMAC Webhook 起動に対応。",
          metric: "/mcp/agents + /hooks/schedules/*",
        },
      ],
    },
    providerStrip: {
      eyebrow: "エコシステム",
      title: "普段使っているコーディングエージェントをそのまま接続",
      viewMatrix: "対応機能マトリクスを見る →",
    },
    architecture: {
      eyebrow: "モノレポ構成",
      title: "ワイヤープロトコルからネイティブ UI まで分離された Go Workspace",
      subtitle: "すべての層が go.work 配下の独立モジュールとして構成され、SDK の組み込みや Docker 単体運用が容易です。",
      layers: [
        {
          path: "apps/kaji",
          role: "NSGo ネイティブアプリ",
          summary: "デスクトップ・iOS・Android・WebAssembly UI と同梱の kaji-cli。",
        },
        {
          path: "apps/cli",
          role: "Docker 風 CLI",
          summary: "kaji run / ls / attach / daemon run / schedule / forward、-tags webui 対応。",
        },
        {
          path: "packages/daemon",
          role: "セルフホスト Daemon",
          summary: "SQLite ストア、PTY ターミナル、Worktree、MCP サーバー、スケジューラー。",
        },
        {
          path: "packages/client",
          role: "Go SDK & ドライバー",
          summary: "型付き WebSocket クライアントおよびバイナリ PTY を扱う TerminalConn。",
        },
        {
          path: "packages/protocol",
          role: "ワイヤープロトコル",
          summary: "Paseo 互換 JSON エンベロープ、バイナリフレーム、共通 Diff ランキング。",
        },
        {
          path: "packages/relay & sshtunnel",
          role: "暗号化トランスポート",
          summary: "Noise_NK_25519 リレー暗号、QR ペアリング、ssh -W トンネル。",
        },
      ],
    },
    cta: {
      title: "すべてのエージェントの舵を取る。",
      subtitle: "ローカルでネイティブ起動、または Docker で純 Go Daemon + Web UI を即座にセルフホスト。",
      downloadBtn: "Kaji を入手",
      cliBtn: "CLI リファレンスを見る",
    },
    providersPage: {
      title: "プロバイダー対応表",
      subtitle: "ネイティブランタイム、公式連携、ACP プリセットを検索・並び替えで比較できます。",
      searchPlaceholder: "プロバイダー名やプロトコルで検索…",
      filterAll: "すべて",
      filterNative: "ネイティブ",
      filterAcp: "ACP プリセット",
      filterBuiltin: "組み込み",
      countLabel: "件のプロバイダー",
      colProvider: "プロバイダー",
      colTransport: "方式",
      colPermissions: "権限承認",
      colMcp: "MCP ツール",
      colForkRewind: "Fork / Rewind",
      colSchedules: "スケジュール",
      colNotes: "特徴",
      supported: "完全対応",
      partial: "標準",
      noMatches: "一致するプロバイダーがありません。",
    },
    cliPage: {
      title: "CLI & Daemon リファレンス",
      subtitle: "エージェントの自動化、リモートホスト管理、デーモン運用のための Docker 風 CLI。",
      searchPlaceholder: "コマンドを検索（run, daemon, schedule, forward など）…",
      allGroups: "すべて",
      dockerTitle: "Docker でセルフホスト",
      dockerSubtitle: "単一コンテナに純 Go デーモンと NSGo WebAssembly UI（ポート 6767）を同梱。",
      colCommand: "コマンド",
      colGroup: "分類",
      colDescription: "概要",
      colExample: "使用例",
      commandCount: "件のコマンド",
    },
    downloadPage: {
      title: "Kaji をダウンロード",
      subtitle: "ネイティブパッケージ、WebAssembly、Docker イメージ、または Go Workspace から直接ビルド。",
      latestRelease: "最新の GitHub リリース",
      sourceFallback: "プレリリース · v0.1.0（ソースビルド & Docker 対応）",
      recommendedBadge: "検出された OS",
      downloadAction: "入手する",
      viewReleases: "すべてのリリースを見る",
      dockerSectionTitle: "Docker Daemon + Web UI",
      sourceSectionTitle: "ソースからビルド（Go 1.27+）",
    },
    common: {
      copied: "コピー済",
      copy: "コピー",
    },
    footer: {
      tagline: "Go + NSGo による Paseo のクロスプラットフォーム・ネイティブリファクタ。",
      stackNote: "TanStack Start・Router・Query・Table・Virtual・Tailwind CSS v4・Vite+ で構築。",
    },
  },
};
