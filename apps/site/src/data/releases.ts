import { z } from "zod";

export type PlatformId = "macos" | "windows" | "linux" | "ios" | "android" | "web" | "docker";

const ReleaseAssetSchema = z.object({
  name: z.string(),
  browser_download_url: z.string().url(),
  size: z.number(),
});

export const GitHubReleaseSchema = z.object({
  tag_name: z.string(),
  name: z.string().nullable().optional(),
  html_url: z.string().url(),
  published_at: z.string().nullable().optional(),
  assets: z.array(ReleaseAssetSchema).default([]),
});

export type GitHubRelease = z.infer<typeof GitHubReleaseSchema>;

export interface PlatformCard {
  id: PlatformId;
  name: string;
  arch: string;
  format: string;
  assetPattern: RegExp;
  fallbackHref: string;
  installHint: string;
}

export const GITHUB_REPO = "yldm-ai/kaji";
export const RELEASES_URL = `https://github.com/${GITHUB_REPO}/releases`;

export const PLATFORM_CARDS: PlatformCard[] = [
  {
    id: "macos",
    name: "macOS",
    arch: "Apple Silicon (arm64)",
    format: ".dmg · Native App + kaji-cli",
    assetPattern: /macos.*arm64.*\.dmg$/i,
    fallbackHref: RELEASES_URL,
    installHint: "go tool nsgo build -target macos_arm64 apps/kaji",
  },
  {
    id: "windows",
    name: "Windows",
    arch: "x64",
    format: "Setup .exe · Native App + kaji-cli",
    assetPattern: /windows.*x64.*\.exe$/i,
    fallbackHref: RELEASES_URL,
    installHint: "go tool nsgo build -target windows_x64 apps/kaji",
  },
  {
    id: "linux",
    name: "Linux",
    arch: "x64",
    format: "AppImage / .deb · GTK 4",
    assetPattern: /linux.*x64.*\.(AppImage|deb)$/i,
    fallbackHref: RELEASES_URL,
    installHint: "go tool nsgo build -target linux_x64 apps/kaji",
  },
  {
    id: "ios",
    name: "iOS",
    arch: "iPhone & iPad",
    format: "Native NSGo App · Share Sheet + QR Pair",
    assetPattern: /ios.*\.ipa$/i,
    fallbackHref: RELEASES_URL,
    installHint: "go tool nsgo build -target ios apps/kaji",
  },
  {
    id: "android",
    name: "Android",
    arch: "arm64",
    format: ".apk · Adaptive Icon + Push Approvals",
    assetPattern: /android.*\.apk$/i,
    fallbackHref: RELEASES_URL,
    installHint: "go tool nsgo build -target android_arm64 apps/kaji",
  },
  {
    id: "web",
    name: "Web (Wasm)",
    arch: "Browser",
    format: "WebAssembly · IndexedDB storage",
    assetPattern: /web\.zip$/i,
    fallbackHref: RELEASES_URL,
    installHint: "go tool nsgo dev -target web apps/kaji",
  },
];

export function detectPlatform(userAgent: string): PlatformId {
  const ua = userAgent.toLowerCase();
  if (ua.includes("iphone") || ua.includes("ipad")) return "ios";
  if (ua.includes("android")) return "android";
  if (ua.includes("win")) return "windows";
  if (ua.includes("mac")) return "macos";
  if (ua.includes("linux")) return "linux";
  return "macos";
}

export function matchAssetUrl(release: GitHubRelease | null | undefined, pattern: RegExp, fallback: string): string {
  const asset = release?.assets.find((item) => pattern.test(item.name));
  return asset ? asset.browser_download_url : fallback;
}

export async function fetchLatestRelease(): Promise<GitHubRelease | null> {
  try {
    const response = await fetch(`https://api.github.com/repos/${GITHUB_REPO}/releases/latest`, {
      headers: { Accept: "application/vnd.github+json" },
    });
    if (!response.ok) return null;
    const raw: unknown = await response.json();
    const parsed = GitHubReleaseSchema.safeParse(raw);
    return parsed.success ? parsed.data : null;
  } catch {
    return null;
  }
}
