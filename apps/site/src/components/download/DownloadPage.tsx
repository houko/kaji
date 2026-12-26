import {
  CLI_FILES,
  findFile,
  INSTALL_COMMANDS,
  installerVersion,
  LATEST_RELEASE_URL,
  PACKAGES,
  RELEASES_URL,
  useLatestRelease,
  type Platform,
  type Release,
  type ReleaseFile,
} from "../../data/releases";
import { PlatformMark } from "../brand/PlatformMarks";
import { PageHeader } from "../layout/PageHeader";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { Command } from "../ui/Command";
import { usePlatform } from "./usePlatform";

const PLATFORMS: Platform[] = ["macos", "windows", "linux"];

const megabyteFormatters = new Map<string, Intl.NumberFormat>();
const dateFormatters = new Map<string, Intl.DateTimeFormat>();

function megabytes(bytes: number, language: string): string {
  let formatter = megabyteFormatters.get(language);
  if (!formatter) {
    formatter = new Intl.NumberFormat(language, { style: "unit", unit: "megabyte", maximumFractionDigits: 0 });
    megabyteFormatters.set(language, formatter);
  }
  return formatter.format(bytes / 1_000_000);
}

/** The size of a file, after its version when that is not the version of the release. */
function fileDetails(file: ReleaseFile, release: Release | undefined, language: string): string {
  const version = installerVersion(file);
  const size = megabytes(file.size, language);
  return version && version !== release?.tag_name.replace(/^v/, "") ? `${version} · ${size}` : size;
}

function formatReleaseDate(iso: string, language: string): string {
  let formatter = dateFormatters.get(language);
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(language, { dateStyle: "long" });
    dateFormatters.set(language, formatter);
  }
  return formatter.format(new Date(iso));
}

export function DownloadPage() {
  const { t, locale } = useSite();
  const current = usePlatform();
  const { data: release, isError } = useLatestRelease();

  return (
    <>
      <PageHeader title={t.download.title}>
        <p className="min-h-14 text-lg text-moon" aria-live="polite">
          {release ? (
            <>
              <a href={RELEASES_URL} className="font-semibold text-white underline-offset-4 hover:underline">
                {t.download.latest.replace("{version}", release.tag_name.replace(/^v/, ""))}
              </a>
              {release.published_at ? (
                <span className="block">
                  {t.download.released.replace("{date}", formatReleaseDate(release.published_at, locale.code))}
                </span>
              ) : null}
            </>
          ) : isError ? (
            t.download.unavailable
          ) : null}
        </p>
      </PageHeader>

      <section className="bg-linear-to-b from-pale to-white pb-20">
        <ul className="wrap relative -mt-14 grid gap-5 lg:grid-cols-3">
          {PLATFORMS.map((platform) => {
            const text = t.download[platform];
            const mine = platform === current;
            return (
              <li
                key={platform}
                className={`flex flex-col rounded-2xl bg-white p-7 shadow-day ${mine ? "outline-3 outline-azure" : ""}`}
              >
                <div className="flex items-center gap-3">
                  <PlatformMark id={platform} className="size-7" />
                  <h2 className="text-2xl font-semibold">{text.name}</h2>
                  {mine ? (
                    <span className="ml-auto rounded-full bg-ice px-3 py-1 text-sm font-semibold text-royal">
                      {t.download.forYou}
                    </span>
                  ) : null}
                </div>
                <p className="mt-2 mb-7 text-ink-soft">{text.requires}</p>
                <div className="mt-auto grid gap-2.5">
                  {PACKAGES[platform].map(({ format }, index) => {
                    const file = findFile(release, platform, format);
                    return (
                      <a
                        key={format}
                        href={file?.browser_download_url ?? LATEST_RELEASE_URL}
                        className={`${pill(index === 0 ? "royal" : "ghost-day")} w-full`}
                      >
                        {t.download.formats[format]}
                        <span className="text-[0.9375rem] font-normal tabular-nums opacity-80">
                          {file ? fileDetails(file, release, locale.code) : ""}
                        </span>
                      </a>
                    );
                  })}
                </div>
                {"note" in text ? (
                  <p className="mt-4 text-[0.9375rem] leading-relaxed text-ink-soft">{text.note}</p>
                ) : null}
              </li>
            );
          })}
        </ul>
        <p className="wrap mt-8 text-ink-soft">{t.download.updates}</p>
      </section>

      <section className="bg-white pb-24">
        <div className="wrap grid gap-x-16 gap-y-14 lg:grid-cols-2">
          <div className="min-w-0">
            <h2 className="text-2xl font-semibold sm:text-3xl">{t.download.terminal}</h2>
            <h3 className="mt-6 mb-2 font-sans font-semibold">{t.download.macos.name}</h3>
            <Command command={INSTALL_COMMANDS.macos} />
            <h3 className="mt-5 mb-2 font-sans font-semibold">{t.download.terminalLinux}</h3>
            <Command command={INSTALL_COMMANDS.linux} />
            <h3 className="mt-5 mb-2 font-sans font-semibold">{t.download.terminalWindows}</h3>
            <Command command={INSTALL_COMMANDS.windows} />
          </div>
          <div>
            <h2 className="text-2xl font-semibold sm:text-3xl">{t.download.cli}</h2>
            <p className="mt-4 leading-relaxed text-ink-soft">{t.download.cliText}</p>
            <ul className="mt-5 flex flex-wrap gap-2.5">
              {CLI_FILES.map((file) => (
                <li key={file.url}>
                  <a href={file.url} className={pill("ghost-day", "md")}>
                    <PlatformMark id={file.platform} className="size-4" />
                    {file.name}
                  </a>
                </li>
              ))}
            </ul>
            <h2 className="mt-12 text-2xl font-semibold sm:text-3xl">{t.download.phone}</h2>
            <p className="mt-4 leading-relaxed text-ink-soft">{t.download.phoneText}</p>
          </div>
        </div>
      </section>
    </>
  );
}
