import { useQuery } from "@tanstack/react-query";
import { z } from "zod";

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
  linux: `curl -fL --create-dirs -o ~/.local/bin/kaji-cli ${LATEST_FILES}/kaji-cli-linux-amd64 && chmod +x ~/.local/bin/kaji-cli && ~/.local/bin/kaji-cli daemon service install`,
  windows: `irm ${LATEST_FILES}/install.ps1 | iex`,
} as const;

/** The command line tool has the same file name in every release, so GitHub's "latest" address works without the API. */
export const CLI_FILES: { platform: Platform; name: string; url: string }[] = [
  { platform: "macos", name: "macOS (Apple silicon)", url: `${LATEST_FILES}/kaji-cli-darwin-arm64` },
  { platform: "linux", name: "Linux (x86-64)", url: `${LATEST_FILES}/kaji-cli-linux-amd64` },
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

export const ReleaseSchema = z.object({
  tag_name: z.string(),
  published_at: z.string().nullable(),
  assets: z.array(z.object({ name: z.string(), browser_download_url: z.url(), size: z.number() })),
});
export type Release = z.infer<typeof ReleaseSchema>;
export type ReleaseFile = Release["assets"][number];

export function findFile(
  release: Release | undefined,
  platform: Platform,
  format?: PackageFormat,
): ReleaseFile | undefined {
  const wanted = PACKAGES[platform].find((item) => !format || item.format === format);
  return release?.assets.find((asset) => wanted?.file.test(asset.name));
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

async function fetchLatestRelease(signal: AbortSignal): Promise<Release> {
  const response = await fetch(`https://api.github.com/repos/${GITHUB_REPO}/releases/latest`, {
    signal,
    headers: { Accept: "application/vnd.github+json" },
  });
  if (!response.ok) throw new Error(`GitHub answered ${response.status}`);
  return ReleaseSchema.parse(await response.json());
}

export function useLatestRelease() {
  return useQuery({
    queryKey: ["latest-release"],
    queryFn: ({ signal }) => fetchLatestRelease(signal),
    staleTime: 5 * 60_000,
  });
}
