import { describe, expect, it } from "vite-plus/test";
import { CLI_COMMANDS, CLI_GROUPS } from "../src/data/cli";
import { LOCALES, MESSAGES } from "../src/data/i18n";
import { PROVIDERS } from "../src/data/providers";
import { detectPlatform, GitHubReleaseSchema, matchAssetUrl, PLATFORM_CARDS, RELEASES_URL } from "../src/data/releases";
import { buildPageHead, buildStructuredData, canonicalUrl, PAGE_SEO } from "../src/data/seo";

describe("Kaji site data contracts", () => {
  it("keeps provider ids unique and includes core built-in runtimes", () => {
    const ids = PROVIDERS.map((p) => p.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids).toContain("claude");
    expect(ids).toContain("codex");
    expect(ids).toContain("gemini");
    expect(ids).toContain("demo");
  });

  it("assigns every CLI command to a declared group", () => {
    const groupSet = new Set(CLI_GROUPS);
    for (const cmd of CLI_COMMANDS) {
      expect(groupSet.has(cmd.group)).toBe(true);
      expect(cmd.command.startsWith("kaji ")).toBe(true);
    }
  });

  it("provides matching pillar and architecture counts across en, zh-Hans, and ja", () => {
    const en = MESSAGES.en;
    for (const { code } of LOCALES) {
      const m = MESSAGES[code];
      expect(m.pillars.items.length).toBe(en.pillars.items.length);
      expect(m.architecture.layers.length).toBe(en.architecture.layers.length);
    }
  });

  it("detects visitor platforms and matches release assets safely", () => {
    expect(detectPlatform("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)")).toBe("macos");
    expect(detectPlatform("Mozilla/5.0 (Windows NT 10.0; Win64; x64)")).toBe("windows");
    expect(detectPlatform("Mozilla/5.0 (X11; Linux x86_64)")).toBe("linux");
    expect(detectPlatform("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)")).toBe("ios");
    expect(detectPlatform("Mozilla/5.0 (Linux; Android 15; Pixel 9)")).toBe("android");

    const parsed = GitHubReleaseSchema.parse({
      tag_name: "v0.2.0",
      html_url: "https://github.com/yldm-ai/kaji/releases/tag/v0.2.0",
      assets: [
        {
          name: "kaji-0.2.0-macos-arm64.dmg",
          browser_download_url: "https://github.com/yldm-ai/kaji/releases/download/v0.2.0/kaji-0.2.0-macos-arm64.dmg",
          size: 1024,
        },
      ],
    });
    const macosCard = PLATFORM_CARDS.find((c) => c.id === "macos")!;
    expect(matchAssetUrl(parsed, macosCard.assetPattern, RELEASES_URL)).toContain("macos-arm64.dmg");
    expect(matchAssetUrl(null, macosCard.assetPattern, RELEASES_URL)).toBe(RELEASES_URL);
  });

  it("builds complete SEO, OG, Twitter, canonical, and JSON-LD metadata for every route", () => {
    const base = "https://kaji.example";
    expect(canonicalUrl("/", base)).toBe("https://kaji.example/");
    expect(canonicalUrl("/providers", base)).toBe("https://kaji.example/providers");

    for (const page of Object.values(PAGE_SEO)) {
      const head = buildPageHead(page, base);
      expect(head.links).toContainEqual({ rel: "canonical", href: canonicalUrl(page.path, base) });
      expect(head.meta.some((m) => m.property === "og:image" && m.content === "https://kaji.example/og.png")).toBe(
        true,
      );
      expect(head.meta.some((m) => m.name === "twitter:card" && m.content === "summary_large_image")).toBe(true);
    }

    const jsonLd = JSON.parse(buildStructuredData(base)) as { "@graph": { "@type": string }[] };
    expect(jsonLd["@graph"].map((node) => node["@type"])).toEqual(["WebSite", "SoftwareApplication"]);
  });
});
