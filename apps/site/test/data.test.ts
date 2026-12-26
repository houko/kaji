import { readFileSync } from "node:fs";
import { describe, expect, it } from "vite-plus/test";
import { BUILT_IN_AGENTS, PLUGIN_AGENTS, PRESET_AGENTS } from "../src/data/agents";
import { CLI_GROUPS } from "../src/data/cli";
import {
  CLI_FILES,
  detectPlatform,
  findFile,
  INSTALL_COMMANDS,
  installerVersion,
  ReleaseSchema,
  type Platform,
} from "../src/data/releases";
import { buildPageHead, SITE_URL } from "../src/data/seo";
import { LOCALES, localizedPath, MESSAGES, PAGES, preferredPrefix } from "../src/i18n";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");

function leaves(value: unknown, path = ""): [string, string][] {
  if (typeof value === "string") return [[path, value]];
  return Object.entries(value as object).flatMap(([key, child]) => leaves(child, `${path}.${key}`));
}

const placeholders = (text: string) => [...text.matchAll(/\{\w+\}/g)].map((match) => match[0]).sort();

describe("translations", () => {
  const english = leaves(MESSAGES.en);

  it.each(LOCALES.filter(({ code }) => code !== "en"))(
    "$code has every text and placeholder of the English one",
    ({ code }) => {
      const translated = new Map(leaves(MESSAGES[code]));
      expect([...translated.keys()].sort()).toEqual(english.map(([path]) => path).sort());
      for (const [path, text] of english) {
        expect(placeholders(translated.get(path)!), path).toEqual(placeholders(text));
        expect(translated.get(path), path).not.toBe("");
      }
    },
  );
});

describe("languages in addresses", () => {
  it("prefers the saved language, then the browser's first known one", () => {
    expect(preferredPrefix("ja", ["zh-CN"])).toBe("ja");
    expect(preferredPrefix("en", ["zh-CN"])).toBeUndefined();
    expect(preferredPrefix(null, ["fr-FR", "zh-TW", "en"])).toBe("zh");
    expect(preferredPrefix(null, ["en-GB", "ja"])).toBeUndefined();
    expect(preferredPrefix("dark", [])).toBeUndefined();
  });

  it("lists every page of every language in the sitemap", () => {
    const entries = [...read("../public/sitemap.xml").matchAll(/<url>([\s\S]*?)<\/url>/g)].map(([, body = ""]) => ({
      loc: /<loc>(.*?)<\/loc>/.exec(body)?.[1],
      links: [...body.matchAll(/hreflang="(.*?)" href="(.*?)"/g)].map((match) => [match[1], match[2]]),
    }));
    const expected = PAGES.flatMap((page) =>
      LOCALES.map(({ prefix }) => ({
        loc: SITE_URL + localizedPath(page, prefix),
        links: LOCALES.map((item) => [item.code, SITE_URL + localizedPath(page, item.prefix)]),
      })),
    );
    expect(entries).toEqual(expected);
  });
});

describe("page metadata", () => {
  it("gives each language its own address and points to the others", () => {
    const { meta, links } = buildPageHead("/agents", "ja");
    expect(links).toContainEqual({ rel: "canonical", href: `${SITE_URL}/ja/agents` });
    expect(links).toContainEqual({ rel: "alternate", hrefLang: "zh-Hans", href: `${SITE_URL}/zh/agents` });
    expect(links).toContainEqual({ rel: "alternate", hrefLang: "x-default", href: `${SITE_URL}/agents` });
    expect(meta).toContainEqual({ title: MESSAGES.ja.seo.agents.title });
    expect(meta).toContainEqual({ property: "og:locale", content: "ja_JP" });
  });
});

describe("agents", () => {
  it("offers exactly the presets of the daemon's catalogue", () => {
    const catalogue = [
      ...read("../../../packages/daemon/providers/acp_catalog.go").matchAll(/^\s*\{ID: "([^"]+)", Title:/gm),
    ].map((match) => match[1]!);
    expect(catalogue.length).toBeGreaterThan(30);
    const elsewhere = new Set([...BUILT_IN_AGENTS, ...PLUGIN_AGENTS].map((agent) => agent.id));
    expect(PRESET_AGENTS.map((agent) => agent.id).sort()).toEqual(catalogue.filter((id) => !elsewhere.has(id)).sort());
  });
});

describe("command line reference", () => {
  it("describes each command once, with an example of it", () => {
    const commands = CLI_GROUPS.flatMap((group) => group.commands);
    expect(commands.map((item) => item.id).sort()).toEqual(Object.keys(MESSAGES.en.cli.commands).sort());
    for (const { command, example } of commands) expect(example.startsWith(command)).toBe(true);
  });
});

describe("downloads", () => {
  const names = [
    "kaji-cli-linux-amd64",
    "kaji-cli-linux-arm64",
    "kaji-0.1.0.1-macos-arm64.dmg.sha256",
    "kaji-0.1.0.1-macos-arm64.dmg",
    "kaji-0.1.0.1-windows-x64-setup.exe.sha256",
    "kaji-0.1.0.1-windows-x64-setup.exe",
  ];
  const release = ReleaseSchema.parse({
    tag_name: "v0.1.0.1",
    published_at: "2026-12-22T09:46:32Z",
    assets: names.map((name) => ({ name, size: 1, browser_download_url: `https://example.com/${name}` })),
  });

  it.each<[Platform, Parameters<typeof findFile>[2], string]>([
    ["macos", "dmg", "kaji-0.1.0.1-macos-arm64.dmg"],
    ["windows", "exe", "kaji-0.1.0.1-windows-x64-setup.exe"],
    ["linux", "x64", "kaji-cli-linux-amd64"],
    ["linux", "arm64", "kaji-cli-linux-arm64"],
  ])("finds the %s %s package, not its checksum", (platform, format, name) => {
    expect(findFile(release, platform, format)?.name).toBe(name);
    expect(findFile(undefined, platform, format)).toBeUndefined();
  });

  it("reads the version of an installer that an earlier release built", () => {
    const [dmg, command] = ["kaji-0.1.1.24-macos-arm64.dmg", "kaji-cli-linux-amd64"].map((name) => ({
      name,
      size: 1,
      browser_download_url: `https://example.com/${name}`,
    }));
    expect(installerVersion(dmg!)).toBe("0.1.1.24");
    expect(installerVersion(command!)).toBeUndefined();
  });

  it("offers the command line tool for every system a release builds it for", () => {
    expect(CLI_FILES.map((file) => file.url.split("/").at(-1))).toEqual([
      "kaji-cli-darwin-arm64",
      "kaji-cli-darwin-amd64",
      "kaji-cli-linux-amd64",
      "kaji-cli-linux-arm64",
      "kaji-cli-windows-amd64.exe",
    ]);
  });

  it("uses addresses that follow the latest release", () => {
    for (const url of [...CLI_FILES.map((file) => file.url), ...Object.values(INSTALL_COMMANDS)]) {
      expect(url).toContain("/releases/latest/download/");
    }
  });

  it("rejects malformed release payloads", () => {
    expect(() => ReleaseSchema.parse(null)).toThrow();
    expect(() => ReleaseSchema.parse({ tag_name: 123, published_at: null, assets: [] })).toThrow();
    expect(() =>
      ReleaseSchema.parse({
        tag_name: "v1.0.0.0",
        published_at: null,
        assets: [{ name: "a", browser_download_url: "not-a-url", size: 1 }],
      }),
    ).toThrow();
    expect(() =>
      ReleaseSchema.parse({
        tag_name: "v1.0.0.0",
        published_at: null,
        assets: [{ name: "a", browser_download_url: "https://example.com/a", size: Number.NaN }],
      }),
    ).toThrow();
  });

  it("offers a download only on systems that have one", () => {
    const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)";
    expect(detectPlatform(mac)).toBe("macos");
    expect(detectPlatform(mac, 5)).toBeUndefined();
    expect(detectPlatform("Mozilla/5.0 (Windows NT 10.0; Win64; x64)")).toBe("windows");
    expect(detectPlatform("Mozilla/5.0 (X11; Linux x86_64)")).toBe("linux");
    expect(detectPlatform("Mozilla/5.0 (Linux; Android 15; Pixel 9)")).toBeUndefined();
    expect(detectPlatform("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)")).toBeUndefined();
  });
});
