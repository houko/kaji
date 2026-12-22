import type { Messages } from "../i18n";

/** How a built-in agent rewinds: in its own session, or by starting a new one with the kept history. */
export type Rewind = "native" | "reseeded";

export interface BuiltInAgent {
  id: string;
  name: string;
  mark: string;
  /** Kaji sees every permission request, or only those the agent chooses to raise. */
  approvals: "full" | "limited";
  kajiTools: boolean;
  steer: boolean;
  importSessions: boolean;
  rewind: Rewind;
  note?: keyof Messages["agents"]["notes"];
}

// Checked against packages/daemon/providers. Update both together.
export const BUILT_IN_AGENTS: BuiltInAgent[] = [
  {
    id: "claude",
    name: "Claude Code",
    mark: "claudecode",
    approvals: "full",
    kajiTools: true,
    steer: false,
    importSessions: true,
    rewind: "native",
  },
  {
    id: "codex",
    name: "Codex",
    mark: "codex",
    approvals: "full",
    kajiTools: true,
    steer: true,
    importSessions: true,
    rewind: "native",
  },
  {
    id: "opencode",
    name: "OpenCode",
    mark: "opencode",
    approvals: "full",
    kajiTools: true,
    steer: false,
    importSessions: true,
    rewind: "reseeded",
    note: "opencode",
  },
  {
    id: "cursor",
    name: "Cursor Agent",
    mark: "cursor",
    approvals: "full",
    kajiTools: true,
    steer: false,
    importSessions: false,
    rewind: "reseeded",
  },
  {
    id: "gemini",
    name: "Gemini CLI",
    mark: "geminicli",
    approvals: "full",
    kajiTools: true,
    steer: false,
    importSessions: false,
    rewind: "reseeded",
  },
  {
    id: "kimi",
    name: "Kimi CLI",
    mark: "kimi",
    approvals: "full",
    kajiTools: true,
    steer: false,
    importSessions: false,
    rewind: "reseeded",
  },
  {
    id: "omp",
    name: "Oh My Pi",
    mark: "omp",
    approvals: "limited",
    kajiTools: true,
    steer: false,
    importSessions: true,
    rewind: "reseeded",
  },
  {
    id: "pi",
    name: "Pi",
    mark: "pi",
    approvals: "limited",
    kajiTools: false,
    steer: false,
    importSessions: true,
    rewind: "reseeded",
  },
];

export interface OptionalAgent {
  id: string;
  name: string;
  mark?: string;
}

/** Plugins that ship with Kaji and are switched on in Settings. */
export const PLUGIN_AGENTS: OptionalAgent[] = [
  { id: "antigravity", name: "Antigravity", mark: "antigravity" },
  { id: "goose", name: "Goose", mark: "goose" },
  { id: "hermes", name: "Hermes", mark: "hermes" },
  { id: "muse", name: "Muse Code" },
  { id: "fx", name: "FX" },
  { id: "hoplite", name: "Hoplite" },
];

/** Entries of the Agent Client Protocol catalogue in packages/daemon/providers/acp_catalog.go that are neither built in nor a plugin. */
export const PRESET_AGENTS: OptionalAgent[] = [
  { id: "agoragentic-acp", name: "Agoragentic" },
  { id: "amp-acp", name: "Amp", mark: "amp" },
  { id: "auggie", name: "Auggie CLI" },
  { id: "autohand", name: "Autohand Code" },
  { id: "cline", name: "Cline", mark: "cline" },
  { id: "codebuddy-code", name: "Codebuddy Code", mark: "codebuddy" },
  { id: "codewhale", name: "CodeWhale" },
  { id: "cortex-code", name: "Cortex Code", mark: "snowflake" },
  { id: "corust-agent", name: "Corust Agent" },
  { id: "crow-cli", name: "crow-cli" },
  { id: "deepagents", name: "DeepAgents", mark: "langchain" },
  { id: "devin", name: "Devin CLI", mark: "devin" },
  { id: "dimcode", name: "DimCode" },
  { id: "dirac", name: "Dirac" },
  { id: "factory-droid", name: "Factory Droid" },
  { id: "fast-agent", name: "fast-agent" },
  { id: "gjc", name: "Gajae Code" },
  { id: "glm-acp-agent", name: "GLM Agent", mark: "zai" },
  { id: "grok", name: "Grok", mark: "grok" },
  { id: "junie", name: "Junie", mark: "junie" },
  { id: "kilo", name: "Kilo", mark: "kilo" },
  { id: "kiro", name: "Kiro CLI", mark: "kiro" },
  { id: "minimax-code", name: "MiniMax Code", mark: "minimax" },
  { id: "minion-code", name: "Minion Code" },
  { id: "mistral-vibe", name: "Mistral Vibe", mark: "mistral" },
  { id: "nova", name: "Nova" },
  { id: "poolside", name: "Poolside", mark: "poolside" },
  { id: "qoder", name: "Qoder CLI", mark: "qoder" },
  { id: "qwen-code", name: "Qwen Code", mark: "qwen" },
  { id: "sigit", name: "siGit Code" },
  { id: "stakpak", name: "Stakpak" },
  { id: "traecli", name: "TRAE CLI", mark: "trae" },
  { id: "vtcode", name: "VT Code" },
];
