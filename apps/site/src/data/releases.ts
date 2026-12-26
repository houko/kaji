import { useEffect, useSyncExternalStore } from "react";

export const GITHUB_REPO = "yldm-ai/kaji";
export const GITHUB_URL = `https://github.com/${GITHUB_REPO}`;
export const RELEASES_URL = `${GITHUB_URL}/releases`;
export const LATEST_RELEASE_URL = `${RELEASES_URL}/latest`;
const LATEST_FILES = `${LATEST_RELEASE_URL}/download`;

export type Platform = "macos" | "windows" | "linux";
export type PackageFormat = "dmg" | "exe" | "x64" | "arm64";

export const INSTALL_COMMANDS = {
  macos: `curl -fsSL ${LATEST_FILES}/install.sh | sh`,
  // Kaji has no desktop app on Linux, only the background service.
  linux: `curl -fL --create-dirs -o ~/.local/bin/kaji-cli ${LATEST_FILES}/kaji-cli-linux-$(uname -m | sed "s/x86_64/amd64/;s/aarch64/arm64/") && chmod +x ~/.local/bin/kaji-cli && ~/.local/bin/kaji-cli daemon service install`,
  windows: `irm ${LATEST_FILES}/install.ps1 | iex`,
} as const;

/** The command line tool has the same file name in every release, so GitHub's "latest" address works without the API. */
export const CLI_FILES: { platform: Platform; name: string; url: string }[] = [
  { platform: "macos", name: "macOS (Apple silicon)", url: `${LATEST_FILES}/kaji-cli-darwin-arm64` },
  { platform: "macos", name: "macOS (Intel)", url: `${LATEST_FILES}/kaji-cli-darwin-amd64` },
  { platform: "linux", name: "Linux (x86-64)", url: `${LATEST_FILES}/kaji-cli-linux-amd64` },
  { platform: "linux", name: "Linux (ARM64)", url: `${LATEST_FILES}/kaji-cli-linux-arm64` },
  { platform: "windows", name: "Windows (x86-64)", url: `${LATEST_FILES}/kaji-cli-windows-amd64.exe` },
];

export const PACKAGES: Record<Platform, { format: PackageFormat; file: RegExp }[]> = {
  macos: [{ format: "dmg", file: /-macos-arm64\.dmg$/ }],
  windows: [{ format: "exe", file: /-windows-x64-setup\.exe$/ }],
  linux: [
    { format: "x64", file: /^kaji-cli-linux-amd64$/ },
    { format: "arm64", file: /^kaji-cli-linux-arm64$/ },
  ],
};

export interface ReleaseFile {
  name: string;
  browser_download_url: string;
  size: number;
}

export interface Release {
  tag_name: string;
  published_at: string | null;
  assets: ReleaseFile[];
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function parseReleaseFile(value: unknown): ReleaseFile {
  if (!isRecord(value)) throw new TypeError("Invalid release asset");
  const { name, browser_download_url, size } = value;
  if (typeof name !== "string") throw new TypeError("Invalid asset name");
  if (typeof browser_download_url !== "string") throw new TypeError("Invalid asset URL");
  // Validates well-formed absolute URL, matching z.url().
  new URL(browser_download_url);
  if (typeof size !== "number" || !Number.isFinite(size)) throw new TypeError("Invalid asset size");
  return { name, browser_download_url, size };
}

export const ReleaseSchema = {
  parse(value: unknown): Release {
    if (!isRecord(value)) throw new TypeError("Invalid release payload");
    const { tag_name, published_at, assets } = value;
    if (typeof tag_name !== "string") throw new TypeError("Invalid release tag_name");
    if (published_at !== null && typeof published_at !== "string") {
      throw new TypeError("Invalid release published_at");
    }
    if (!Array.isArray(assets)) throw new TypeError("Invalid release assets");
    return {
      tag_name,
      published_at,
      assets: assets.map(parseReleaseFile),
    };
  },
};

export function findFile(
  release: Release | undefined,
  platform: Platform,
  format?: PackageFormat,
): ReleaseFile | undefined {
  const wanted = PACKAGES[platform].find((item) => !format || item.format === format);
  return release?.assets.find((asset) => wanted?.file.test(asset.name));
}

/** The version in the name of an installer. A release that builds only the commands carries the installers of an earlier one. */
export function installerVersion(file: ReleaseFile): string | undefined {
  return /^kaji-(\d+(?:\.\d+)+)-/.exec(file.name)?.[1];
}

/** The desktop platform of a browser, or undefined on phones and tablets, which Kaji has no release for. */
export function detectPlatform(userAgent: string, touchPoints = 0): Platform | undefined {
  if (/iphone|ipad|ipod|android/i.test(userAgent)) return undefined;
  // iPadOS reports itself as a Mac, but no Mac has a touch screen.
  if (/macintosh/i.test(userAgent)) return touchPoints > 1 ? undefined : "macos";
  if (/windows/i.test(userAgent)) return "windows";
  if (/linux|x11/i.test(userAgent)) return "linux";
  return undefined;
}

const RELEASE_STALE_MS = 5 * 60_000;

interface ReleaseState {
  readonly data: Release | undefined;
  readonly isError: boolean;
}

const EMPTY_RELEASE_STATE: ReleaseState = { data: undefined, isError: false };

let releaseState: ReleaseState = EMPTY_RELEASE_STATE;
let releaseFetchedAt = 0;
let releaseInFlight: Promise<void> | undefined;
const releaseListeners = new Set<() => void>();

function notifyReleaseListeners() {
  for (const listener of releaseListeners) listener();
}

function subscribeRelease(listener: () => void) {
  releaseListeners.add(listener);
  return () => {
    releaseListeners.delete(listener);
  };
}

function getReleaseSnapshot(): ReleaseState {
  return releaseState;
}

function getServerReleaseSnapshot(): ReleaseState {
  return EMPTY_RELEASE_STATE;
}

async function fetchLatestReleaseOnce(): Promise<Release> {
  const response = await fetch(`https://api.github.com/repos/${GITHUB_REPO}/releases/latest`, {
    headers: { Accept: "application/vnd.github+json" },
  });
  if (!response.ok) throw new Error(`GitHub answered ${response.status}`);
  return ReleaseSchema.parse(await response.json());
}

function ensureLatestRelease() {
  if (releaseInFlight) return;
  if (releaseState.data && Date.now() - releaseFetchedAt < RELEASE_STALE_MS) return;

  releaseInFlight = (async () => {
    try {
      let data: Release;
      try {
        data = await fetchLatestReleaseOnce();
      } catch {
        data = await fetchLatestReleaseOnce();
      }
      releaseFetchedAt = Date.now();
      releaseState = { data, isError: false };
    } catch {
      releaseState = { data: releaseState.data, isError: true };
    } finally {
      releaseInFlight = undefined;
      notifyReleaseListeners();
    }
  })();
}

export function useLatestRelease(enabled = true): ReleaseState {
  const state = useSyncExternalStore(subscribeRelease, getReleaseSnapshot, getServerReleaseSnapshot);
  useEffect(() => {
    if (enabled) ensureLatestRelease();
  }, [enabled]);
  return state;
}
