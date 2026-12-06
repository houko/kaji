export const SITE_NAME = "Kaji";
export const SITE_URL =
  (typeof import.meta !== "undefined" && import.meta.env?.VITE_SITE_URL) || "https://kaji-site.evan-e2b.workers.dev";

export const OG_IMAGE_PATH = "/og.png";
export const OG_IMAGE_WIDTH = "1200";
export const OG_IMAGE_HEIGHT = "630";
export const OG_IMAGE_ALT = "Kaji — Steer every coding agent from one native helm.";

export interface PageSeoInput {
  path: "/" | "/providers" | "/cli" | "/download";
  title: string;
  description: string;
  keywords?: string;
}

export function canonicalUrl(path: string, baseUrl = SITE_URL): string {
  const normalizedBase = baseUrl.replace(/\/+$/, "");
  if (path === "/" || path === "") return `${normalizedBase}/`;
  return `${normalizedBase}${path.startsWith("/") ? path : `/${path}`}`;
}

export function buildPageHead(input: PageSeoInput, baseUrl = SITE_URL) {
  const url = canonicalUrl(input.path, baseUrl);
  const imageUrl = canonicalUrl(OG_IMAGE_PATH, baseUrl);

  const meta: Record<string, string>[] = [
    { title: input.title },
    { name: "description", content: input.description },
    ...(input.keywords ? [{ name: "keywords", content: input.keywords }] : []),
    { property: "og:type", content: "website" },
    { property: "og:site_name", content: SITE_NAME },
    { property: "og:title", content: input.title },
    { property: "og:description", content: input.description },
    { property: "og:url", content: url },
    { property: "og:image", content: imageUrl },
    { property: "og:image:type", content: "image/png" },
    { property: "og:image:width", content: OG_IMAGE_WIDTH },
    { property: "og:image:height", content: OG_IMAGE_HEIGHT },
    { property: "og:image:alt", content: OG_IMAGE_ALT },
    { property: "og:locale", content: "en_US" },
    { property: "og:locale:alternate", content: "zh_CN" },
    { property: "og:locale:alternate", content: "ja_JP" },
    { name: "twitter:card", content: "summary_large_image" },
    { name: "twitter:title", content: input.title },
    { name: "twitter:description", content: input.description },
    { name: "twitter:image", content: imageUrl },
    { name: "twitter:image:alt", content: OG_IMAGE_ALT },
  ];

  const links = [{ rel: "canonical", href: url }];

  return { meta, links };
}

export function buildStructuredData(baseUrl = SITE_URL): string {
  const rootUrl = canonicalUrl("/", baseUrl);
  const imageUrl = canonicalUrl(OG_IMAGE_PATH, baseUrl);

  return JSON.stringify({
    "@context": "https://schema.org",
    "@graph": [
      {
        "@type": "WebSite",
        name: SITE_NAME,
        url: rootUrl,
        inLanguage: ["en", "zh-Hans", "ja"],
      },
      {
        "@type": "SoftwareApplication",
        name: SITE_NAME,
        applicationCategory: "DeveloperApplication",
        operatingSystem: "macOS, Windows, Linux, iOS, Android, Web",
        description:
          "Run, inspect, and orchestrate Claude Code, Codex, Gemini CLI, OpenCode, Cursor, Kimi, and custom ACP coding agents from one native Go + NSGo interface.",
        url: rootUrl,
        image: imageUrl,
        softwareVersion: "0.1.0",
        offers: {
          "@type": "Offer",
          price: "0",
          priceCurrency: "USD",
        },
        codeRepository: "https://github.com/houko/kaji",
      },
    ],
  });
}

export const PAGE_SEO: Record<PageSeoInput["path"], PageSeoInput> = {
  "/": {
    path: "/",
    title: "Kaji — Steer Every Coding Agent from One Native Helm",
    description:
      "Run, monitor, and orchestrate Claude Code, OpenAI Codex, Gemini CLI, OpenCode, Cursor, Kimi, and custom ACP agents across macOS, Windows, Linux, iOS, Android, Web, and CLI.",
    keywords:
      "Kaji, AI coding agents, Claude Code, Codex, Gemini CLI, OpenCode, Cursor, ACP, NSGo, Go daemon, MCP orchestration, Noise E2EE",
  },
  "/providers": {
    path: "/providers",
    title: "Providers & Capabilities — Kaji",
    description:
      "Compare native runtimes and ACP presets supported by Kaji, including Claude Code, OpenAI Codex, Gemini CLI, OpenCode, Cursor, Kimi, Pi, and built-in Demo agent.",
    keywords: "Kaji providers, ACP agents, Claude Code, Codex, Gemini CLI, OpenCode, Cursor, Kimi, MCP tools",
  },
  "/cli": {
    path: "/cli",
    title: "CLI & Daemon Reference — Kaji",
    description:
      "Docker-style kaji CLI reference for launching agents, streaming logs, managing worktrees, cron schedules, webhooks, port forwarding, and self-hosting the pure-Go daemon.",
    keywords: "kaji CLI, kaji daemon, agent automation, cron schedules, webhooks, Docker self-host",
  },
  "/download": {
    path: "/download",
    title: "Download Kaji — macOS, Windows, Linux, iOS, Android, Web & Docker",
    description:
      "Download Kaji native packages for macOS, Windows, Linux, iOS, Android, WebAssembly, or deploy the self-hosted pure-Go daemon + Web UI with Docker.",
    keywords: "download Kaji, macOS dmg, Windows installer, Linux AppImage, Docker Kaji daemon, NSGo",
  },
};
